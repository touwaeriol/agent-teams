package delivery

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// merge_branch (docs/v2/subagents.md §6): the lead merges a run's branch (or any branch) into the
// thread branch or a collecting branch. Every repository is trial-merged first and nothing moves
// when one conflicts; else the targets are fast-forwarded at once (GitHub CI holds nothing). Each merge is recorded in at_merge_queue under its handle.

// MergeSource is what merge_branch merges.
type MergeSource struct {
	Branch string   // the source branch
	Repos  []string // the repositories to merge (project spelling)
	Into   string   // the target; "" = the thread branch
	Label  string   // who it is for the lead's notes: a run handle, else the branch
}

// mergeRepo is one repository of a merge on its way.
type mergeRepo struct {
	repo  ghops.Repo
	row   string // at_merge_queue id
	head  string // the target before the merge
	trial string // the trial branch ("" = nothing to merge)
	sha   string // the trial head
}

// MergeBranch merges src (runs outside any transaction: GitHub is called).
func (e *Engine) MergeBranch(ctx context.Context, t core.Thread, src MergeSource) (protocol.MergeBranchResult, error) {
	into := cmp.Or(src.Into, t.Branch)
	handle, parts, err := e.startBranchMerge(ctx, t, src, into)
	if err != nil {
		return protocol.MergeBranchResult{}, err
	}
	if res, ok := e.trialAll(ctx, t, src, into, handle, parts); !ok {
		res = e.withMerged(ctx, t, handle, res)
		return res, e.settleRows(ctx, parts, string(res.Status), deref(res.Error))
	}
	return e.promoteAll(ctx, t, src, into, handle, parts)
}

// mergeRetries is how often a merge is trial-merged again on a target that moved meanwhile
// (another merge_branch fast-forwarded it first), as the merge queue did.
const mergeRetries = 3

// notFastForward is a promote stopped at parts[at:] by a target that moved since its trial merge.
type notFastForward struct{ at int }

func (notFastForward) Error() string { return "target moved" }

// retrial trial-merges parts again on their targets' current heads; ok=false is the answer.
func (e *Engine) retrial(ctx context.Context, t core.Thread, src MergeSource, into, handle string, parts []*mergeRepo) (protocol.MergeBranchResult, bool) {
	for _, p := range parts {
		p.trial, p.sha = "", ""
		if res, ok := e.trialOne(ctx, t, src, into, handle, p); !ok {
			e.dropTrials(ctx, parts)
			return res, false
		}
	}
	return protocol.MergeBranchResult{}, true
}

// startBranchMerge allocates mg<n> and records one merging row per repository.
func (e *Engine) startBranchMerge(ctx context.Context, t core.Thread, src MergeSource, into string) (string, []*mergeRepo, error) {
	var handle string
	var parts []*mergeRepo
	err := e.core.InTx(ctx, func(tx *core.Tx) error {
		if _, err := core.LockThread(ctx, tx, t.ID); err != nil { // the thread does not end meanwhile (endBlocker)
			return err
		}
		var err error
		if handle, err = core.NextMergeHandle(ctx, tx, t.ID); err != nil {
			return err
		}
		parts = parts[:0]
		for _, slug := range src.Repos {
			id := core.NewID("mq")
			err := tx.Gorm(ctx).Exec(`INSERT INTO at_merge_queue (id, thread_id, employee, repo, head_branch, handle, target_branch, status)
				VALUES (?, ?, ?, ?, ?, ?, ?, 'merging')`, id, t.ID, src.Label, slug, src.Branch, handle, into).Error
			if err != nil {
				return err
			}
			parts = append(parts, &mergeRepo{repo: ghops.Repo{Slug: slug}, row: id})
		}
		return nil
	})
	return handle, parts, err
}

// trialAll trial-merges src into every repository's target; ok=false is the answer (conflict or
// failure, every trial branch deleted again).
func (e *Engine) trialAll(ctx context.Context, t core.Thread, src MergeSource, into, handle string, parts []*mergeRepo) (protocol.MergeBranchResult, bool) {
	changed := 0
	for _, p := range parts {
		res, ok := e.trialOne(ctx, t, src, into, handle, p)
		if !ok {
			e.dropTrials(ctx, parts)
			return res, false
		}
		if p.trial != "" {
			changed++
		}
	}
	if changed == 0 {
		return mergeFailed("", fmt.Sprintf("%s 没有可合并的提交（分支不存在或已经在 %s 里）", src.Branch, into), ""), false
	}
	return protocol.MergeBranchResult{}, true
}

func (e *Engine) trialOne(ctx context.Context, t core.Thread, src MergeSource, into, handle string, p *mergeRepo) (protocol.MergeBranchResult, bool) {
	repo, err := e.repoIn(ctx, t.ProjectID, p.repo.Slug)
	if err != nil {
		return mergeFailed(p.repo.Slug, "项目没有可用的仓库 "+p.repo.Slug, ""), false
	}
	p.repo = repo
	if _, err := e.gh.RefSHA(ctx, repo, src.Branch); ghops.Status(err) == 404 {
		return protocol.MergeBranchResult{}, true // nothing pushed in this repository
	}
	if p.head, err = e.targetHead(ctx, t, repo, into); err != nil {
		return mergeFailed(repo.Slug, fmt.Sprintf("读取目标分支 %s 失败：%v", into, err), ""), false
	}
	trial := trialBranch(t, handle)
	res, err := e.trialMerge(ctx, repo, trial, p.head, src.Branch, fmt.Sprintf("Merge %s into %s (%s)", src.Branch, into, handle))
	if res.Conflict {
		return e.conflictResult(ctx, src, into, p), false
	}
	if err != nil {
		return mergeFailed(repo.Slug, fmt.Sprintf("试合并 %s 失败：%v", src.Branch, err), ""), false
	}
	if res.SHA == "" { // nothing to merge: already in the target
		_ = e.gh.DeleteRef(ctx, repo, trial)
		return protocol.MergeBranchResult{}, true
	}
	p.trial, p.sha = trial, res.SHA
	return protocol.MergeBranchResult{}, true
}

func trialBranch(t core.Thread, handle string) string { return fmt.Sprintf("mq/%d/%s", t.No, handle) }

// dropTrialsTimeout bounds DropTrials: it runs while the control plane starts.
const dropTrialsTimeout = 30 * time.Second

// DropTrials deletes the trial branches a merge_branch cut off by a restart left behind. Best effort.
func (e *Engine) DropTrials(ctx context.Context, m core.BranchMerge) {
	ctx, cancel := context.WithTimeout(ctx, dropTrialsTimeout)
	defer cancel()
	if err := e.dropTrialsOf(ctx, m); err != nil {
		e.log.Warn("delete trial branches", "thread_id", m.ThreadID, "merge", m.Handle, "err", err)
	}
}

func (e *Engine) dropTrialsOf(ctx context.Context, m core.BranchMerge) error {
	t, err := core.ThreadByID(ctx, e.core.Pool, m.ThreadID)
	if err != nil {
		return err
	}
	rows, err := e.handleRows(ctx, m.ThreadID, m.Handle)
	if err != nil {
		return err
	}
	var failed []error
	for _, r := range rows {
		repo, err := e.repoIn(ctx, t.ProjectID, r.Repo)
		if err == nil {
			err = e.gh.DeleteRef(ctx, repo, trialBranch(t, m.Handle))
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// targetHead reads the target's head: the thread branch is created (or cut again) when missing,
// a collecting branch is cut from the thread branch.
func (e *Engine) targetHead(ctx context.Context, t core.Thread, repo ghops.Repo, into string) (string, error) {
	if err := e.orch.EnsureThreadBranch(ctx, t, repo); err != nil {
		return "", err
	}
	if into == t.Branch {
		return e.threadHead(ctx, t, repo)
	}
	return e.gh.EnsureBranch(ctx, repo, into, t.Branch)
}

// conflictResult names the files both sides changed (where the conflict can be) and what to do.
func (e *Engine) conflictResult(ctx context.Context, src MergeSource, into string, p *mergeRepo) protocol.MergeBranchResult {
	theirs, _, err1 := e.gh.Compare(ctx, p.repo, p.head, src.Branch)
	ours, _, err2 := e.gh.Compare(ctx, p.repo, src.Branch, p.head)
	var files []string
	if err1 == nil && err2 == nil {
		for _, tf := range theirs {
			if slices.ContainsFunc(ours, func(of ghops.CompareFile) bool { return of.Filename == tf.Filename }) {
				files = append(files, tf.Filename)
			}
		}
	}
	hint := fmt.Sprintf("让 %s 把 %s 合并进自己的分支并解决冲突后再调用 merge_branch（message_agent），"+
		"或起一个子代理专门做这次合并。", src.Label, into)
	res := mergeFailed(p.repo.Slug, fmt.Sprintf("%s 和 %s 在 %s 上冲突", src.Branch, into, p.repo.Slug), hint)
	res.Status, res.Files = protocol.MergeBranchResultStatusConflict, files
	return res
}

func mergeFailed(repo, msg, hint string) protocol.MergeBranchResult {
	res := protocol.MergeBranchResult{Status: protocol.MergeBranchResultStatusFailed, Error: &msg}
	if repo != "" {
		res.Repo = &repo
	}
	if hint != "" {
		res.Hint = &hint
	}
	return res
}

func (e *Engine) dropTrials(ctx context.Context, parts []*mergeRepo) {
	for _, p := range parts {
		if p.trial != "" {
			_ = e.gh.DeleteRef(ctx, p.repo, p.trial)
			p.trial = ""
		}
	}
}

// promoteAll fast-forwards every target to its trial head, trial-merging again on a target that
// moved meanwhile.
func (e *Engine) promoteAll(ctx context.Context, t core.Thread, src MergeSource, into, handle string, parts []*mergeRepo) (protocol.MergeBranchResult, error) {
	rest := parts
	heads, err := e.promote(ctx, into, rest)
	for try := 1; try <= mergeRetries; try++ {
		var nf notFastForward
		if !errors.As(err, &nf) {
			break
		}
		rest = rest[nf.at:]
		if res, ok := e.retrial(ctx, t, src, into, handle, rest); !ok {
			res = e.withMerged(ctx, t, handle, res)
			res.Repos = heads
			return res, e.settleRows(ctx, rest, string(res.Status), deref(res.Error))
		}
		more, err2 := e.promote(ctx, into, rest)
		maps.Copy(heads, more)
		err = err2
	}
	if err = e.settleNotFF(ctx, rest, into, err); err != nil {
		res := mergeFailed("", err.Error(), "目标分支在合并过程中变化了，已合并的仓库保留；再调用一次 merge_branch 会只合并剩下的。")
		res.Repos = heads
		return res, nil
	}
	all, err := e.mergeDone(ctx, t, src, handle)
	return protocol.MergeBranchResult{Status: protocol.MergeBranchResultStatusMerged, Repos: all}, err
}

// settleNotFF turns a promote still stopped by a moved target into a failure of the rows left.
func (e *Engine) settleNotFF(ctx context.Context, parts []*mergeRepo, into string, err error) error {
	var nf notFastForward
	if !errors.As(err, &nf) {
		return err
	}
	p := parts[nf.at]
	msg := fmt.Sprintf("快进 %s 的 %s 失败：目标分支一直在变（重试了 %d 次）", p.repo.Slug, into, mergeRetries)
	return errors.Join(errors.New(msg), e.settleRows(ctx, parts[nf.at:], "failed", msg))
}

// promote moves each target to its trial head and records the rows merged; a failure stops (the
// repositories merged so far stay).
func (e *Engine) promote(ctx context.Context, into string, parts []*mergeRepo) (map[string]string, error) {
	heads := map[string]string{}
	for i, p := range parts {
		sha := cmp.Or(p.sha, p.head)
		if p.trial != "" {
			err := e.gh.UpdateRef(ctx, p.repo, into, p.sha, false)
			_ = e.gh.DeleteRef(ctx, p.repo, p.trial)
			if err != nil && ghops.Status(err) == 422 {
				p.trial = ""
				e.dropTrials(ctx, parts[i:])
				return heads, notFastForward{at: i}
			}
			if err != nil {
				e.dropTrials(ctx, parts[i:])
				msg := fmt.Sprintf("快进 %s 的 %s 失败：%v", p.repo.Slug, into, err)
				return heads, errors.Join(errors.New(msg), e.settleRows(ctx, parts[i:], "failed", msg))
			}
		}
		if err := e.mergedRow(ctx, p, sha); err != nil {
			return heads, err
		}
		if sha != "" {
			heads[p.repo.Slug] = sha
		}
	}
	return heads, nil
}

// handleRows reads every row of one merge_branch, in repository order.
func (e *Engine) handleRows(ctx context.Context, threadID, handle string) ([]core.MergeEntry, error) {
	var rows []core.MergeEntry
	err := e.core.Pool.Gorm(ctx).Where("thread_id = ? AND handle = ?", threadID, handle).Order("position").Find(&rows).Error
	return rows, err
}

// mergedHeads: the heads of the repositories of a merge already fast-forwarded.
func mergedHeads(rows []core.MergeEntry) map[string]string {
	heads := map[string]string{}
	for _, r := range rows {
		if r.Status == "merged" && r.HeadSHA != "" {
			heads[r.Repo] = r.HeadSHA
		}
	}
	return heads
}

// mergeDone ends a merge whose repositories are all in: a run's branch goes in every repository
// of it (also those merged before a retrial), and the heads of all of them are the answer.
func (e *Engine) mergeDone(ctx context.Context, t core.Thread, src MergeSource, handle string) (map[string]string, error) {
	rows, err := e.handleRows(ctx, t.ID, handle)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if repo, err := e.repoIn(ctx, t.ProjectID, r.Repo); err == nil && isRunBranch(t, src.Branch) {
			_ = e.gh.DeleteRef(ctx, repo, src.Branch)
		}
	}
	return mergedHeads(rows), nil
}

// mergedSoFar says which repositories of a merge that did not finish are in already.
func (e *Engine) mergedSoFar(ctx context.Context, t core.Thread, handle string) string {
	rows, err := e.handleRows(ctx, t.ID, handle)
	if heads := mergedHeads(rows); err == nil && len(heads) > 0 {
		return "已经合并的仓库保留：" + headsNote(heads) + "；其余仓库没有合并。"
	}
	return "什么都没有合并。"
}

// withMerged leads the hint of a merge that stopped with what of it is in already (the callers
// know that, not the conflict or failure that stopped it).
func (e *Engine) withMerged(ctx context.Context, t core.Thread, handle string, res protocol.MergeBranchResult) protocol.MergeBranchResult {
	hint := e.mergedSoFar(ctx, t, handle) + deref(res.Hint)
	res.Hint = &hint
	return res
}

func (e *Engine) mergedRow(ctx context.Context, p *mergeRepo, sha string) error {
	return e.core.Pool.Gorm(ctx).Table("at_merge_queue").Where("id = ?", p.row).Updates(map[string]any{"status": "merged",
		"head_sha": sha, "base_sha": p.head, "error": "", "updated_at": e.now().UTC()}).Error
}

func rowIDs(parts []*mergeRepo) []string {
	ids := make([]string, len(parts))
	for i, p := range parts {
		ids[i] = p.row
	}
	return ids
}

// settleRows ends rows that did not merge (conflict, failed) with their reason.
func (e *Engine) settleRows(ctx context.Context, parts []*mergeRepo, status, reason string) error {
	return e.core.Pool.Gorm(ctx).Table("at_merge_queue").Where("id IN ? AND status = 'merging'", rowIDs(parts)).
		Updates(map[string]any{"status": status, "error": clip(reason, 500), "updated_at": e.now().UTC()}).Error
}

// isRunBranch: a run's one-off branch (thread/<no>/agent/a<n>), deleted once merged.
func isRunBranch(t core.Thread, branch string) bool {
	return strings.HasPrefix(branch, orchestrator.RunBranch(t.No, ""))
}

func headsNote(heads map[string]string) string {
	items := make([]string, 0, len(heads))
	for repo, sha := range heads {
		items = append(items, repo+" "+sha[:min(len(sha), 7)])
	}
	slices.Sort(items)
	return strings.Join(items, "、")
}
