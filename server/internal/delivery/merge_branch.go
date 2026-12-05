package delivery

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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
	d, err := core.DeliveryOf(ctx, e.core.Pool, t.ProjectID)
	if err != nil {
		return protocol.MergeBranchResult{}, err
	}
	handle, parts, err := e.startBranchMerge(ctx, t, src, into)
	if err != nil {
		return protocol.MergeBranchResult{}, err
	}
	if res, ok := e.trialAll(ctx, t, src, into, handle, parts); !ok {
		return res, e.settleRows(ctx, parts, string(res.Status), deref(res.Error))
	}
	if d.Gates.MergeQueue && !d.CIInBackground() {
		return e.awaitCI(ctx, handle, parts)
	}
	return e.promoteAll(ctx, t, src, into, parts)
}

// startBranchMerge allocates mg<n> and records one merging row per repository.
func (e *Engine) startBranchMerge(ctx context.Context, t core.Thread, src MergeSource, into string) (string, []*mergeRepo, error) {
	var handle string
	var parts []*mergeRepo
	err := e.core.InTx(ctx, func(tx *core.Tx) error {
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
	theirs, err1 := e.gh.Compare(ctx, p.repo, p.head, src.Branch)
	ours, err2 := e.gh.Compare(ctx, p.repo, src.Branch, p.head)
	var files []string
	if err1 == nil && err2 == nil {
		files = slices.DeleteFunc(theirs, func(f string) bool { return !slices.Contains(ours, f) })
	}
	hint := fmt.Sprintf("什么都没有合并。让 %s 把 %s 合并进自己的分支并解决冲突后再调用 merge_branch（message_agent），"+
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
func (e *Engine) awaitCI(ctx context.Context, handle string, parts []*mergeRepo) (protocol.MergeBranchResult, error) {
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
		return nil
	})
	return protocol.MergeBranchResult{Status: protocol.MergeBranchResultStatusCiRunning, MergeID: &handle}, err
}

// promoteAll fast-forwards every target to its trial head.
func (e *Engine) promoteAll(ctx context.Context, t core.Thread, src MergeSource, into string, parts []*mergeRepo) (protocol.MergeBranchResult, error) {
	heads, err := e.promote(ctx, t, src, into, parts)
	if err != nil {
		res := mergeFailed("", err.Error(), "目标分支在合并过程中变化了，已合并的仓库保留；再调用一次 merge_branch 会只合并剩下的。")
		res.Repos = heads
		return res, nil
	}
	return protocol.MergeBranchResult{Status: protocol.MergeBranchResultStatusMerged, Repos: heads}, nil
}

// promote moves each target to its trial head, records the rows merged and deletes a run's
// branch once all of them are in; a failure stops (the repositories merged so far stay).
func (e *Engine) promote(ctx context.Context, t core.Thread, src MergeSource, into string, parts []*mergeRepo) (map[string]string, error) {
	heads := map[string]string{}
	for i, p := range parts {
		sha := cmp.Or(p.sha, p.head)
		if p.trial != "" {
			err := e.gh.UpdateRef(ctx, p.repo, into, p.sha, false)
			_ = e.gh.DeleteRef(ctx, p.repo, p.trial)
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
	if isRunBranch(t, src.Branch) {
		for _, p := range parts {
			_ = e.gh.DeleteRef(ctx, p.repo, src.Branch)
		}
	}
	return heads, nil
}

func (e *Engine) mergedRow(ctx context.Context, t core.Thread, p *mergeRepo, into, sha string) error {
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		err := tx.Gorm(ctx).Table("at_merge_queue").Where("id = ?", p.row).Updates(map[string]any{"status": "merged",
			"head_sha": sha, "base_sha": p.head, "error": "", "updated_at": e.now().UTC()}).Error
		if err != nil || into != t.Branch || p.trial == "" {
			return err
		}
		return watchInBackground(ctx, tx, t, p.repo.Slug, sha, watchBranch, nil)
	})
}

// settleRows ends rows that did not merge (conflict, failed, ci_failed) with their reason.
func (e *Engine) settleRows(ctx context.Context, parts []*mergeRepo, status, reason string) error {
	ids := make([]string, len(parts))
	for i, p := range parts {
		ids[i] = p.row
	}
	return e.core.Pool.Gorm(ctx).Table("at_merge_queue").Where("id IN ? AND status IN ('merging','ci_running')", ids).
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
	if err := e.core.Pool.Gorm(ctx).Where("thread_id = ? AND handle = ?", m.ThreadID, m.Handle).Order("position").Find(&rows).Error; err != nil {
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
		return e.mergeNote(ctx, t, m.Handle, "ci_failed", fmt.Sprintf("[Merge %s · ci_failed] %s 合并进 %s 前 CI 没有通过，什么都没有合并。%s\n"+
			"让 %s 修好后再调用 merge_branch（message_agent）。", m.Handle, src.Branch, into, failed, src.Label))
	}
	heads, err := e.promote(ctx, t, src, into, parts)
	if err != nil {
		return e.mergeNote(ctx, t, m.Handle, "failed", fmt.Sprintf("[Merge %s · failed] %s 合并进 %s 没有完成：%v。再调用一次 merge_branch。",
			m.Handle, src.Branch, into, err))
	}
	return e.mergeNote(ctx, t, m.Handle, "merged", fmt.Sprintf("[Merge %s · merged] %s 已合并进 %s（%s）", m.Handle, src.Branch, into, headsNote(heads)))
}

// branchVerdict reads CI of every trial head still waiting: the first failure's text, or pending.
func (e *Engine) branchVerdict(ctx context.Context, t core.Thread, rows []core.MergeEntry, parts []*mergeRepo) (string, bool, error) {
	pending := false
	for i, r := range rows {
		if r.Status != "ci_running" {
			continue
		}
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
		return err
	})
}
