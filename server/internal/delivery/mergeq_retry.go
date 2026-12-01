package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Defaults for merge queue leases, retry bounds, CI fallback timeout and stale git.push cleanup.
const (
	DefaultMergeLease       = 2 * time.Minute
	DefaultMergeMaxAttempts = 3
	DefaultCITimeout        = time.Hour
	DefaultPushTimeout      = 35 * time.Minute
)

func (e *Engine) mergeLease() time.Duration {
	if e.MergeLease > 0 {
		return e.MergeLease
	}
	return DefaultMergeLease
}

func (e *Engine) maxAttempts() int {
	if e.MaxMergeAttempts > 0 {
		return e.MaxMergeAttempts
	}
	return DefaultMergeMaxAttempts
}

func (e *Engine) ciTimeout() time.Duration {
	if e.CITimeout > 0 {
		return e.CITimeout
	}
	return DefaultCITimeout
}

func (e *Engine) pushTimeout() time.Duration {
	if e.PushTimeout > 0 {
		return e.PushTimeout
	}
	return DefaultPushTimeout
}

func (e *Engine) effectiveCIRules(d core.Delivery) CIRules {
	r := RulesOf(d)
	if r.Timeout <= 0 {
		r.Timeout = e.ciTimeout()
	}
	return r
}

func transientMergeErr(err error) bool {
	return ghops.Status(err) >= 500 || rateLimited(err)
}

func isActiveMerge(status string) bool {
	return status == "queued" || status == "merging" || status == "ci_running"
}

func uncompletedTask(status string) bool {
	return status == "running" || status == "blocked" || status == "claimed"
}

// projectRepoSlugs lists the repositories bound to a project, in project order.
func (e *Engine) projectRepoSlugs(ctx context.Context, projectID string) []string {
	p, err := e.orch.Project(ctx, projectID)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(p.Repos))
	for _, r := range p.Repos {
		if r.Repo != "" {
			out = append(out, r.Repo)
		}
	}
	return out
}

// activeTaskMerges returns the active merge queue entries of a task and the first one's queue position.
func activeTaskMerges(ctx context.Context, tx *core.Tx, threadID, taskID string) ([]core.MergeEntry, int, error) {
	queue, err := core.MergeQueue(ctx, tx, threadID, true)
	if err != nil {
		return nil, 0, err
	}
	var own []core.MergeEntry
	for _, m := range queue {
		if m.TaskID != nil && *m.TaskID == taskID {
			own = append(own, m)
		}
	}
	if len(own) == 0 {
		return nil, 0, nil
	}
	pos, err := core.QueuePosition(ctx, tx, own[0])
	return own, pos, err
}

// unmergedRepos filters out repositories that already merged for this task (manual retry of a
// multi-repository task whose other repositories failed).
func unmergedRepos(ctx context.Context, q core.DB, threadID, taskID string, repos []string) ([]string, error) {
	if len(repos) <= 1 || taskID == "" {
		return repos, nil
	}
	var merged []string
	err := q.Gorm(ctx).Table("at_merge_queue").Where("thread_id = ? AND task_id = ? AND status = 'merged'", threadID, taskID).
		Pluck("repo", &merged).Error
	if err != nil || len(merged) == 0 {
		return repos, err
	}
	var left []string
	for _, r := range repos {
		if !slices.ContainsFunc(merged, func(m string) bool { return strings.EqualFold(m, r) }) {
			left = append(left, r)
		}
	}
	if len(left) == 0 {
		return repos, nil
	}
	return left, nil
}

// claimMerge acquires or renews the lease ("merging") on a queued or lease-expired entry.
// While an active "merging" lease is still fresh it returns ok=false; once the retry limit is
// reached it cancels the entry and alerts the lead.
func (e *Engine) claimMerge(ctx context.Context, t core.Thread, repo ghops.Repo, entry core.MergeEntry) (core.MergeEntry, bool, error) {
	now := e.now().UTC()
	if entry.Status == "merging" && now.Sub(entry.UpdatedAt) < e.mergeLease() {
		return entry, false, nil
	}
	if entry.Attempts >= e.maxAttempts() {
		return entry, false, e.exhausted(ctx, t, repo, entry, e.stuckStep(ctx, t, entry))
	}
	var claimed core.MergeEntry
	var ok bool
	cutoff := now.Add(-e.mergeLease())
	err := e.core.InTx(ctx, func(tx *core.Tx) error {
		q := tx.Gorm(ctx).Table("at_merge_queue").Where("id = ?", entry.ID)
		if entry.Status == "merging" {
			q = q.Where("status = 'merging' AND updated_at <= ?", cutoff)
		} else {
			q = q.Where("status = 'queued'")
		}
		res := q.Updates(map[string]any{"status": "merging", "attempts": entry.Attempts + 1, "updated_at": now})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		var err error
		if claimed, err = core.MergeByID(ctx, tx, entry.ID); err != nil {
			return err
		}
		ok = true
		return tx.EmitMerge(ctx, t, claimed)
	})
	return claimed, ok, err
}

// stuckStep describes where an interrupted or stalled entry stopped when no explicit error was saved.
func (e *Engine) stuckStep(ctx context.Context, t core.Thread, entry core.MergeEntry) string {
	if entry.Error != "" {
		return entry.Error
	}
	if entry.Status == "ci_running" {
		return fmt.Sprintf("等待试合并分支 %s 的 CI 检查超时", entry.TrialBranch)
	}
	if entry.Status == "merging" {
		if tr, err := core.ThreadRepoOf(ctx, e.core.Pool, t.ID, entry.Repo); err != nil || !tr.BranchCreated {
			return fmt.Sprintf("创建讨论串分支 %s 超时（合并租约已过期）", t.Branch)
		}
		if entry.TrialBranch == "" {
			return fmt.Sprintf("创建试合并分支并合并 %s 超时（合并租约已过期）", entry.HeadBranch)
		}
		return fmt.Sprintf("快进讨论串分支 %s 超时（合并租约已过期）", t.Branch)
	}
	return "排队等待合并重试已达上限"
}

// stepFailed handles an error during a merge step: transient errors retry up to maxAttempts,
// permanent ones fail immediately.
func (e *Engine) stepFailed(ctx context.Context, t core.Thread, repo ghops.Repo, entry core.MergeEntry, label string, cause error) error {
	if !transientMergeErr(cause) {
		return e.fail(ctx, t, entry, label, cause)
	}
	reason := label + "：" + cause.Error()
	if entry.Attempts >= e.maxAttempts() {
		return e.exhausted(ctx, t, repo, entry, reason)
	}
	if err := e.requeue(ctx, t, entry, reason); err != nil {
		return err
	}
	return cause
}

// retryFastForward records a transient fast-forward failure on a ci_running entry so the next tick
// retries UpdateRef without rebuilding the trial branch or rerunning CI.
func (e *Engine) retryFastForward(ctx context.Context, t core.Thread, entry core.MergeEntry, reason string, cause error) error {
	err := e.core.InTx(ctx, func(tx *core.Tx) error {
		res := tx.Gorm(ctx).Table("at_merge_queue").Where("id = ? AND status = 'ci_running'", entry.ID).
			Updates(map[string]any{"attempts": entry.Attempts + 1, "error": clip(reason, 500)})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		updated, err := core.MergeByID(ctx, tx, entry.ID)
		if err != nil {
			return err
		}
		return tx.EmitMerge(ctx, t, updated)
	})
	if err != nil {
		return err
	}
	return cause
}

// exhausted cancels an entry that used up its retry budget, releases the task back to blocked and
// alerts the lead with the stuck step and manual retry instructions.
func (e *Engine) exhausted(ctx context.Context, t core.Thread, repo ghops.Repo, entry core.MergeEntry, stuckAt string) error {
	if entry.TrialBranch != "" {
		_ = e.gh.DeleteRef(ctx, repo, entry.TrialBranch)
	}
	reason := fmt.Sprintf("重试 %d 次仍未成功（卡在：%s）", max(entry.Attempts, 1), stuckAt)
	note := fmt.Sprintf("[Merge · %s · %s · 超时] 合并条目 %s（分支 %s）%s", entry.Employee, entry.Repo, entry.ID, entry.HeadBranch, reason)
	return e.cancelMerge(ctx, t, entry, reason, note)
}

func (e *Engine) cancelMerge(ctx context.Context, t core.Thread, entry core.MergeEntry, reason, prefix string) error {
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		cur, err := core.MergeByID(ctx, tx, entry.ID)
		if err != nil || !isActiveMerge(cur.Status) {
			return ignoreMissing(err)
		}
		updated, err := e.updateMerge(ctx, tx, entry.ID, map[string]any{"status": "cancelled", "error": clip(reason, 500)})
		if err != nil {
			return err
		}
		if err := tx.EmitMerge(ctx, t, updated); err != nil {
			return err
		}
		retry, err := e.releaseTask(ctx, tx, updated)
		if err != nil {
			return err
		}
		return e.sched.NotifyLead(ctx, tx, t, prefix+retry)
	})
}

func (e *Engine) updateMerge(ctx context.Context, tx *core.Tx, id string, set map[string]any) (core.MergeEntry, error) {
	out := make(map[string]any, len(set)+1)
	for col, val := range set {
		out[col] = store.Param(val)
	}
	out["updated_at"] = e.now().UTC()
	if err := core.Changed(tx.Gorm(ctx).Table("at_merge_queue").Where("id = ?", id).Updates(out)); err != nil {
		return core.MergeEntry{}, err
	}
	return core.MergeByID(ctx, tx, id)
}

// needsBranchCheck reports whether entry belongs to a task enqueued without a recorded push
// (enqueue_merge on a running/blocked/claimed task before complete_task).
func (e *Engine) needsBranchCheck(ctx context.Context, entry core.MergeEntry) (bool, error) {
	if entry.TaskID == nil {
		return false, nil
	}
	task, err := core.TaskByID(ctx, e.core.Pool, entry.ThreadID, *entry.TaskID)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return len(task.Pushed) == 0 && task.HeadSHA == "", nil
}

// branchUnchanged checks on GitHub whether headBranch is absent or sits on the thread branch / base
// without new commits.
func (e *Engine) branchUnchanged(ctx context.Context, t core.Thread, repo ghops.Repo, headBranch string) (bool, error) {
	sha, err := e.gh.RefSHA(ctx, repo, headBranch)
	if ghops.Status(err) == 404 {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if tr, err := core.ThreadRepoOf(ctx, e.core.Pool, t.ID, repo.Slug); err == nil && tr.BranchCreated {
		if tsha, terr := e.gh.RefSHA(ctx, repo, t.Branch); terr == nil && tsha == sha {
			return true, nil
		}
	}
	if base := e.orch.BaseFor(ctx, e.core.Pool, t, repo); base != "" {
		if bsha, berr := e.gh.RefSHA(ctx, repo, base); berr == nil && bsha == sha {
			return true, nil
		}
	}
	return false, nil
}

// mergedUnchanged finishes an entry whose repository had no commits to merge without creating an
// empty thread branch there.
func (e *Engine) mergedUnchanged(ctx context.Context, t core.Thread, entry core.MergeEntry) error {
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		updated, err := e.updateMerge(ctx, tx, entry.ID, map[string]any{"status": "merged", "error": ""})
		if err != nil {
			return err
		}
		if err := tx.EmitMerge(ctx, t, updated); err != nil {
			return err
		}
		task, err := e.finishTasks(ctx, tx, updated)
		if err != nil {
			return err
		}
		if task.Status == "done" && len(task.Merged) == 0 {
			return e.sched.NotifyLead(ctx, tx, t, fmt.Sprintf("[Merge · %s · %s · merged] %s 没有新的仓库提交，任务已记为完成",
				task.ID, entry.Employee, entry.HeadBranch))
		}
		return nil
	})
}

// sweepStalePushes fails git.push commands that expired or never reported git.result within
// PushTimeout, releasing any waiting complete_task / push_branch call.
func (e *Engine) sweepStalePushes(ctx context.Context) {
	cutoff := e.now().Add(-e.pushTimeout()).UTC()
	rows, err := store.Query(ctx, e.core.Pool, `SELECT node_id, COALESCE(body->>'job_id', ''), meta FROM at_node_commands
		WHERE type = $1 AND (status IN ('expired', 'superseded')
			OR (status IN ('pending', 'sent', 'acked') AND created_at <= $2)) LIMIT 100`,
		protocol.TypeGitPush, cutoff)
	if err != nil {
		e.log.Warn("sweep stale pushes", "err", err)
		return
	}
	type stalePush struct {
		nodeID, jobID string
		meta          map[string]any
	}
	var list []stalePush
	for rows.Next() {
		var sp stalePush
		var raw []byte
		if err := rows.Scan(&sp.nodeID, &sp.jobID, &raw); err == nil && sp.jobID != "" {
			_ = json.Unmarshal(raw, &sp.meta)
			list = append(list, sp)
		}
	}
	rows.Close()
	msg := "waiting for node git.push timed out; check that the node is online and retry"
	for _, sp := range list {
		res := protocol.GitResult{JobID: protocol.JobID(sp.jobID), Ok: false, Error: &msg}
		err := e.core.InTx(ctx, func(tx *core.Tx) error {
			if err := nodegw.FinishCommand(ctx, tx, sp.nodeID, protocol.TypeGitPush+":"+sp.jobID, false, &res); err != nil {
				return err
			}
			return e.PushDone(ctx, tx, sp.meta, &res)
		})
		if err != nil {
			e.log.Warn("fail stale push", "node_id", sp.nodeID, "job_id", sp.jobID, "err", err)
		}
	}
}
