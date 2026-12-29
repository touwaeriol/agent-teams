package delivery

import (
	"context"
	"fmt"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
)

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// Tick follows the threads' pull requests and what their leads left undone.
func (e *Engine) Tick(ctx context.Context) {
	e.sweepStalePushes(ctx)
	e.prTick(ctx)
	e.readyTick(ctx)
	e.stallTick(ctx)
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
		return "", fmt.Errorf("任务分支 %s 不存在：%w", t.Branch, ErrBaseUnknown)
	}
	e.log.Warn("thread branch missing, recreating it", "thread_id", t.ID, "repo", repo.Slug, "branch", t.Branch, "base", base)
	sha, err := e.gh.EnsureBranch(ctx, repo, t.Branch, base)
	if err != nil {
		return "", fmt.Errorf("任务分支 %s 不存在，从 %s 重新创建也失败了：%w", t.Branch, base, err)
	}
	err = e.core.InTx(ctx, func(tx *core.Tx) error {
		note, err := lostMergesNote(ctx, tx, t, repo.Slug)
		if err != nil {
			return err
		}
		return e.orch.NotifyLead(ctx, tx, t, fmt.Sprintf("[Merge · %s] 任务分支 %s 在仓库 %s 上不存在，已从 %s 重新切出。%s",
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
		return "此前没有合并进这个仓库任务分支的改动。", err
	}
	return fmt.Sprintf("这个仓库的 PR 还没有合并，之前合并进原来那条任务分支的改动可能不在新分支里：%s。请核对新分支；"+
		"缺了的改动用 merge_branch 从还在的分支再合并一次，分支已经删了的只能起子代理重新做。", strings.Join(branches, "、")), nil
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
