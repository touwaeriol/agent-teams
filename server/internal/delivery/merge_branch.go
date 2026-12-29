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
	"gorm.io/gorm"
)

// merge_branch (docs/v2/subagents.md §6): the lead merges a run's branch (or any branch) into the
// thread branch or a collecting branch. Every repository is trial-merged first and nothing moves
// when one conflicts. Without a blocking CI gate the targets are fast-forwarded at once; with one
// the trial heads wait for CI (branchMergeTick, on the merge loop's tick) and the lead gets
// "[Merge mgN · merged|ci_failed]". Each merge is recorded in at_merge_queue under its handle.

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
	if res, held, err := e.hold(ctx, t, handle, parts); held {
		return res, err
	}
	return e.promoteAll(ctx, t, src, into, handle, parts)
}

// hold leaves the trial heads to CI when the thread's merges wait for it; held=false is to go on and promote.
func (e *Engine) hold(ctx context.Context, t core.Thread, handle string, parts []*mergeRepo) (res protocol.MergeBranchResult, held bool, err error) {
	if !slices.ContainsFunc(parts, func(p *mergeRepo) bool { return p.trial != "" }) {
		return res, false, nil // the targets hold it all already
	}
	gated, err := e.gated(ctx, t)
	if err != nil {
		e.dropTrials(ctx, parts)
		return res, true, errors.Join(err, e.settleRows(ctx, parts, "failed", err.Error()))
	}
	if gated {
		res, err = e.awaitCI(ctx, t, handle, parts)
	}
	return res, gated, err
}

// gated reports whether the thread's merges wait for CI now: by the flows it has recorded by this moment
// (the trial merge took a while), unless the project turned the gate off.
func (e *Engine) gated(ctx context.Context, t core.Thread) (bool, error) {
	d, err := core.DeliveryOf(ctx, e.core.Pool, t.ProjectID)
	if err != nil || !d.Gates.MergeQueue {
		return false, err
	}
	t, err = core.ThreadByID(ctx, e.core.Pool, t.ID)
	return err == nil && RulesOf(d, t).Blocking(), err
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
	trial := fmt.Sprintf("mq/%d/%s", t.No, handle)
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

// awaitCI leaves the trial heads to CI: the lead gets the outcome as a message.
func (e *Engine) awaitCI(ctx context.Context, t core.Thread, handle string, parts []*mergeRepo) (protocol.MergeBranchResult, error) {
	err := e.core.InTx(ctx, func(tx *core.Tx) error {
		for _, p := range parts {
			fields := map[string]any{"status": "merged", "head_sha": p.head, "base_sha": p.head, "updated_at": e.now().UTC()}
			if p.trial != "" {
				fields = map[string]any{"status": "ci_running", "trial_branch": p.trial, "trial_sha": p.sha, "base_sha": p.head,
					"updated_at": e.now().UTC()}
			}
			if err := tx.Gorm(ctx).Table("at_merge_queue").Where("id = ?", p.row).Updates(fields).Error; err != nil {
				return err
			}
		}
		return tx.EmitThread(ctx, t.ID)
	})
	return protocol.MergeBranchResult{Status: protocol.MergeBranchResultStatusCiRunning, MergeID: &handle}, err
}

// promoteAll fast-forwards every target to its trial head, trial-merging again on a target that
// moved meanwhile.
func (e *Engine) promoteAll(ctx context.Context, t core.Thread, src MergeSource, into, handle string, parts []*mergeRepo) (protocol.MergeBranchResult, error) {
	rest := parts
	heads, err := e.promote(ctx, t, src, into, rest)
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
		if res, held, err := e.hold(ctx, t, handle, rest); held {
			return res, err
		}
		more, err2 := e.promote(ctx, t, src, into, rest)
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
func (e *Engine) promote(ctx context.Context, t core.Thread, src MergeSource, into string, parts []*mergeRepo) (map[string]string, error) {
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
		if err := e.mergedRow(ctx, t, p, into, sha); err != nil {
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

func (e *Engine) mergedRow(ctx context.Context, t core.Thread, p *mergeRepo, into, sha string) error {
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		err := tx.Gorm(ctx).Table("at_merge_queue").Where("id = ?", p.row).Updates(map[string]any{"status": "merged",
			"head_sha": sha, "base_sha": p.head, "error": "", "updated_at": e.now().UTC()}).Error
		if err != nil || into != t.Branch || p.trial == "" {
			return err
		}
		if t, err = core.ThreadByID(ctx, tx, t.ID); err != nil { // its flows may have changed since the merge began
			return err
		}
		return watchInBackground(ctx, tx, t, p.repo.Slug, sha, watchBranch, nil)
	})
}

func rowIDs(parts []*mergeRepo) []string {
	ids := make([]string, len(parts))
	for i, p := range parts {
		ids[i] = p.row
	}
	return ids
}

// settleRows ends rows that did not merge (conflict, failed, ci_failed) with their reason.
func (e *Engine) settleRows(ctx context.Context, parts []*mergeRepo, status, reason string) error {
	return e.core.Pool.Gorm(ctx).Table("at_merge_queue").Where("id IN ? AND status IN ('merging','ci_running')", rowIDs(parts)).
		Updates(map[string]any{"status": status, "error": clip(reason, 500), "updated_at": e.now().UTC()}).Error
}

// isRunBranch: a run's one-off branch (thread/<no>/agent/a<n>), deleted once merged.
func isRunBranch(t core.Thread, branch string) bool {
	return strings.HasPrefix(branch, orchestrator.RunBranch(t.No, ""))
}

// branchMerge is one merge_branch waiting for CI: its rows, all repositories.
type branchMerge struct {
	ThreadID, Handle string
}

// branchMergeTick reads CI of every merge_branch waiting for it.
func (e *Engine) branchMergeTick(ctx context.Context) {
	var waiting []branchMerge
	err := e.core.Pool.Gorm(ctx).Table("at_merge_queue").Select("DISTINCT thread_id, handle").
		Where("handle IS NOT NULL AND status = 'ci_running'").Scan(&waiting).Error
	if err != nil {
		e.log.Warn("merge_branch ci", "err", err)
		return
	}
	for _, m := range waiting {
		if err := e.branchMergeStep(ctx, m); err != nil {
			e.log.Warn("merge_branch ci step", "thread_id", m.ThreadID, "merge", m.Handle, "err", err)
		}
	}
}

// branchMergeStep: all trial heads green → fast-forward them all and tell the lead; one red (or
// out of time) → nothing moves and the lead gets the failed checks.
func (e *Engine) branchMergeStep(ctx context.Context, m branchMerge) error {
	t, err := core.ThreadByID(ctx, e.core.Pool, m.ThreadID)
	if err != nil {
		return ignoreMissing(err)
	}
	var rows []core.MergeEntry
	// Only the rows still waiting: the repositories already fast-forwarded (before a retrial) stay as they are.
	err = e.core.Pool.Gorm(ctx).Where("thread_id = ? AND handle = ? AND status = 'ci_running'", m.ThreadID, m.Handle).
		Order("position").Find(&rows).Error
	if err != nil || len(rows) == 0 {
		return err
	}
	parts := make([]*mergeRepo, 0, len(rows))
	failed := ""
	for _, r := range rows {
		repo, err := e.repoIn(ctx, t.ProjectID, r.Repo)
		if err != nil {
			repo, failed = ghops.Repo{Slug: r.Repo}, "项目没有可用的仓库 "+r.Repo
		}
		parts = append(parts, &mergeRepo{repo: repo, row: r.ID, head: r.BaseSHA, trial: r.TrialBranch, sha: r.TrialSHA})
	}
	src := MergeSource{Branch: rows[0].HeadBranch, Label: rows[0].Employee}
	into := cmp.Or(rows[0].Target, t.Branch)
	if failed == "" {
		var pending bool
		if failed, pending, err = e.branchVerdict(ctx, t, rows, parts); err != nil || pending {
			return err
		}
	}
	if failed != "" {
		e.dropTrials(ctx, parts)
		if err := e.settleRows(ctx, parts, "ci_failed", failed); err != nil {
			return err
		}
		return e.mergeNote(ctx, t, m.Handle, "ci_failed", fmt.Sprintf("[Merge %s · ci_failed] %s 合并进 %s 前 CI 没有通过，%s%s\n"+
			"让 %s 修好后再调用 merge_branch（message_agent）。", m.Handle, src.Branch, into, e.mergedSoFar(ctx, t, m.Handle), failed, src.Label))
	}
	_, err = e.promote(ctx, t, src, into, parts)
	var nf notFastForward
	if errors.As(err, &nf) && rows[nf.at].Attempts < mergeRetries {
		// Another merge moved the target since this trial: trial-merge again and wait for CI anew.
		rest := parts[nf.at:]
		if res, ok := e.retrial(ctx, t, src, into, m.Handle, rest); !ok {
			res = e.withMerged(ctx, t, m.Handle, res)
			if err := e.settleRows(ctx, rest, string(res.Status), deref(res.Error)); err != nil {
				return err
			}
			return e.mergeNote(ctx, t, m.Handle, string(res.Status), fmt.Sprintf("[Merge %s · %s] %s 合并进 %s 没有完成：%s %s",
				m.Handle, res.Status, src.Branch, into, deref(res.Error), deref(res.Hint)))
		}
		if _, err := e.awaitCI(ctx, t, m.Handle, rest); err != nil {
			return err
		}
		if slices.ContainsFunc(rest, func(p *mergeRepo) bool { return p.trial != "" }) {
			return e.core.Pool.Gorm(ctx).Table("at_merge_queue").Where("id IN ?", rowIDs(rest)).
				Update("attempts", gorm.Expr("attempts + 1")).Error
		}
		// The new target holds the rest already (awaitCI marked them merged): nothing waits, so the
		// lead hears it now.
		err = nil
	}
	if err = e.settleNotFF(ctx, parts, into, err); err != nil {
		return e.mergeNote(ctx, t, m.Handle, "failed", fmt.Sprintf("[Merge %s · failed] %s 合并进 %s 没有完成：%v。%s再调用一次 merge_branch。",
			m.Handle, src.Branch, into, err, e.mergedSoFar(ctx, t, m.Handle)))
	}
	heads, err := e.mergeDone(ctx, t, src, m.Handle)
	if err != nil {
		return err
	}
	return e.mergeNote(ctx, t, m.Handle, "merged", fmt.Sprintf("[Merge %s · merged] %s 已合并进 %s（%s）", m.Handle, src.Branch, into, headsNote(heads)))
}

// branchVerdict reads CI of every trial head still waiting: the first failure's text, or pending.
func (e *Engine) branchVerdict(ctx context.Context, t core.Thread, rows []core.MergeEntry, parts []*mergeRepo) (string, bool, error) {
	pending := false
	for i, r := range rows {
		repo := parts[i].repo
		waited := e.now().Sub(r.UpdatedAt)
		v, failed, rules, err := e.ciGate(ctx, t, repo, r.TrialSHA, &r.ID, waited)
		switch {
		case err != nil && rules.Timeout > 0 && waited >= rules.Timeout:
			return fmt.Sprintf("查询 %s 的 CI 状态超时：%v", r.Repo, err), false, nil
		case err != nil:
			return "", false, err
		case v == CIFail && len(failed) == 0:
			return fmt.Sprintf("%s 等待 CI 检查超时（已超过 %s）", r.Repo, rules.Timeout.Round(time.Second)), false, nil
		case v == CIFail:
			return failedList(r.Repo+" 的检查失败", failed), false, nil
		case v == CIMissing:
			return r.Repo + " 上没有出现任何 CI 检查（项目设置 on_missing=block）", false, nil
		case v == CIPending:
			pending = true
		}
	}
	return "", pending, nil
}

func headsNote(heads map[string]string) string {
	items := make([]string, 0, len(heads))
	for repo, sha := range heads {
		items = append(items, repo+" "+sha[:min(len(sha), 7)])
	}
	slices.Sort(items)
	return strings.Join(items, "、")
}

// mergeNote stores the outcome and delivers it to the lead, the channel of the run results.
func (e *Engine) mergeNote(ctx context.Context, t core.Thread, handle, status, text string) error {
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		lead, err := core.Lead(ctx, tx, t.ID)
		if err != nil {
			return ignoreMissing(err)
		}
		ev := core.SystemEvent{Type: core.EventNotice, Title: fmt.Sprintf("[Merge %s · %s]", handle, status), Status: status}
		rec := core.EventRecord(t.ID, text, ev, map[string]any{"to": lead.Name, "merge_id": handle})
		_, err = e.orch.Deliver(ctx, tx, lead, orchestrator.Delivery{Text: text, Kind: "system", Priority: "later", Record: rec})
		if err != nil {
			return err
		}
		return tx.EmitThread(ctx, t.ID)
	})
}
