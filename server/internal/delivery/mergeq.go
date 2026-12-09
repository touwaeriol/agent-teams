package delivery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
)

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// Tick processes the head entry of every thread's queue, then pull requests waiting to merge.
func (e *Engine) Tick(ctx context.Context) {
	e.sweepStalePushes(ctx)
	e.branchMergeTick(ctx)
	e.prTick(ctx)
	e.readyTick(ctx)
	e.stallTick(ctx)
	e.ciWatchTick(ctx)
}

// threadHead reads the thread branch head; a branch GitHub lost is cut again first.
func (e *Engine) threadHead(ctx context.Context, t core.Thread, repo ghops.Repo) (string, error) {
	head, err := e.gh.RefSHA(ctx, repo, t.Branch)
	if ghops.Status(err) == 404 {
		head, err = e.recreateThreadBranch(ctx, t, repo)
	}
	return head, err
}

// trialRefError: the trial branch could not be created.
type trialRefError struct{ error }

// trialMerge cuts trial from head and merges branch into it; a conflict or failure deletes it.
func (e *Engine) trialMerge(ctx context.Context, repo ghops.Repo, trial, head, branch, message string) (ghops.MergeResult, error) {
	_ = e.gh.DeleteRef(ctx, repo, trial)
	if err := e.gh.CreateRef(ctx, repo, trial, head); err != nil {
		return ghops.MergeResult{}, trialRefError{err}
	}
	res, err := e.gh.Merge(ctx, repo, trial, branch, message)
	if err != nil || res.Conflict {
		_ = e.gh.DeleteRef(ctx, repo, trial)
	}
	return res, err
}

// recreateThreadBranch cuts the thread branch again from the thread's base when GitHub no longer
// has it although the thread recorded it (deleted by hand, or with a merged pull request while
// the thread kept working), instead of cancelling the merge. The lead is always told; when the
// repository's pull request is not merged, the tasks merged into the lost branch are named: their
// changes may be missing from the new one (lostMergesNote).
func (e *Engine) recreateThreadBranch(ctx context.Context, t core.Thread, repo ghops.Repo) (string, error) {
	base := e.orch.BaseFor(ctx, e.core.Pool, t, repo)
	if base == "" {
		return "", fmt.Errorf("讨论串分支 %s 不存在：%w", t.Branch, ErrBaseUnknown)
	}
	e.log.Warn("thread branch missing, recreating it", "thread_id", t.ID, "repo", repo.Slug, "branch", t.Branch, "base", base)
	sha, err := e.gh.EnsureBranch(ctx, repo, t.Branch, base)
	if err != nil {
		return "", fmt.Errorf("讨论串分支 %s 不存在，从 %s 重新创建也失败了：%w", t.Branch, base, err)
	}
	err = e.core.InTx(ctx, func(tx *core.Tx) error {
		note, err := lostMergesNote(ctx, tx, t, repo.Slug)
		if err != nil {
			return err
		}
		return e.orch.NotifyLead(ctx, tx, t, fmt.Sprintf("[Merge · %s] 讨论串分支 %s 在仓库 %s 上不存在，已从 %s 重新切出。%s",
			repo.Slug, t.Branch, repo.Slug, base, note))
	})
	return sha, err
}

// lostMergesNote names the branches merged into a thread branch that is gone, unless the
// repository's pull request merged (their changes are in the base the branch was cut from).
func lostMergesNote(ctx context.Context, tx *core.Tx, t core.Thread, repo string) (string, error) {
	if tr, err := core.ThreadRepoOf(ctx, tx, t.ID, repo); err == nil && tr.PRNumber != nil && tr.PRState == "merged" {
		return "这个仓库的 PR 已经合并，之前合并的改动都在基准分支里，不需要处理。", nil
	}
	var branches []string
	err := tx.Gorm(ctx).Table("at_merge_queue").Where("thread_id = ? AND repo = ? AND status = 'merged'", t.ID, repo).
		Order("position").Pluck("head_branch", &branches).Error
	if err != nil || len(branches) == 0 {
		return "此前没有合并进这个仓库讨论串分支的改动。", err
	}
	return fmt.Sprintf("这个仓库的 PR 还没有合并，之前合并进旧讨论串分支的改动可能不在新分支里：%s。请核对新分支；"+
		"缺了的改动用 merge_branch 从还在的分支再合并一次，分支已经删了的只能起子代理重新做。", strings.Join(branches, "、")), nil
}

// ciGate is the CI verdict on a trial head under the project's effective rules (returned too:
// the caller times out by them).
func (e *Engine) ciGate(ctx context.Context, t core.Thread, repo ghops.Repo, sha string, queueID *string, waited time.Duration) (Verdict, []core.CheckView, CIRules, error) {
	d, err := core.DeliveryOf(ctx, e.core.Pool, t.ProjectID)
	if err != nil {
		return CIPending, nil, CIRules{}, err
	}
	rules := e.effectiveCIRules(d)
	v, failed, err := e.ciVerdictWith(ctx, t, repo, rules, sha, queueID, waited)
	return v, failed, rules, err
}

// ciVerdict reads the checks of sha, records them and evaluates the project's CI rules.
// Without checks:read the gate degrades to off and the thread is told once.
func (e *Engine) ciVerdict(ctx context.Context, t core.Thread, repo ghops.Repo, sha string, queueID *string, since time.Time) (Verdict, []core.CheckView, error) {
	d, err := core.DeliveryOf(ctx, e.core.Pool, t.ProjectID)
	if err != nil {
		return CIPending, nil, err
	}
	return e.ciVerdictWith(ctx, t, repo, RulesOf(d), sha, queueID, e.now().Sub(since))
}

func (e *Engine) ciVerdictWith(ctx context.Context, t core.Thread, repo ghops.Repo, rules CIRules, sha string, queueID *string,
	waited time.Duration) (Verdict, []core.CheckView, error) {
	if !rules.Reads() {
		return CIPass, nil, nil
	}
	if !rules.Blocking() { // the CI watch reads and records the checks, and reports a failure
		return CIPass, nil, e.core.InTx(ctx, func(tx *core.Tx) error { return watchCI(ctx, tx, t, repo.Slug, sha, watchBranch, nil) })
	}
	checks, err := e.gh.CheckRuns(ctx, repo, sha)
	if errors.Is(err, ghops.ErrNoChecks) {
		return CIPass, nil, e.degraded(ctx, t, repo)
	}
	if err != nil {
		return CIPending, nil, err
	}
	if err := e.recordChecks(ctx, t, queueID, sha, checks); err != nil {
		return CIPending, nil, err
	}
	v, failed := Evaluate(checks, rules, waited)
	return v, failed, nil
}

func (e *Engine) recordChecks(ctx context.Context, t core.Thread, queueID *string, sha string, checks []core.CheckView) error {
	if len(checks) == 0 {
		return nil
	}
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		if err := core.SaveChecks(ctx, tx, t.ProjectID, &t.ID, queueID, sha, checks); err != nil {
			return err
		}
		_, err := tx.Emit(ctx, t.ProjectID, &t.ID, core.EvCI, "", map[string]any{"thread_no": t.No, "sha": sha, "checks": checks})
		return err
	})
}

// degradedNote is posted once per thread when CI cannot be read.
const degradedNote = "CI 关卡已降级为 off：平台的 GitHub App 没有 checks:read 权限（请管理员在 GitHub 上给 App 加权限并批准），合并不等待检查。"

// standaloneCINote is degradedNote for a standalone Git repository (plain git has no check runs).
const standaloneCINote = "CI 关卡已降级为 off：%s 是独立 Git 仓库，平台读不到它的 CI 结果，合并不等待检查（需要时让成员在任务里自己跑测试）。"

func (e *Engine) degraded(ctx context.Context, t core.Thread, repo ghops.Repo) error {
	note := degradedNote
	if repo.Standalone() {
		note = fmt.Sprintf(standaloneCINote, repo.Slug)
	}
	var n int64
	err := e.core.Pool.Gorm(ctx).Model(&core.Message{}).Where("conversation_id = ? AND meta->>'notice' = 'ci_degraded'", t.ID).
		Count(&n).Error
	if err != nil || n > 0 {
		return err
	}
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		m, err := core.InsertMessage(ctx, tx, core.NewMessage{ConversationID: t.ID, Role: "system", Author: "platform", Kind: "note",
			Content: note, Meta: map[string]any{"notice": "ci_degraded", "thread_no": t.No}})
		if err != nil {
			return err
		}
		return tx.EmitMessage(ctx, t.ProjectID, &t.ID, m)
	})
}

// Hints fires when a merge hint arrives (the merge job then runs Tick at once).
func (e *Engine) Hints(ctx context.Context) <-chan struct{} {
	hints, cancel := e.hub.Subscribe(mergeChannel)
	out := make(chan struct{}, 1)
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case <-hints:
				select {
				case out <- struct{}{}:
				default:
				}
			}
		}
	}()
	return out
}
