package delivery

import (
	"context"
	"fmt"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
)

// ResumeFixed (scheduler.AfterFinish): a merge fix that is done, merged or without commits,
// resumes the task whose merge failed. Blocked since, it goes back into the merge queue, where
// commits already in the thread branch finish it without a merge (mergedBefore) and its
// dependents start. A nested fix resumes the fix it fixed, which resumes its own parent once done,
// up to the original task. The note to the lead also wakes it.
func (e *Engine) ResumeFixed(ctx context.Context, tx *core.Tx, fix core.Task) error {
	if fix.Status != "done" || !fix.MergeFix() {
		return nil
	}
	parent, err := core.LockTask(ctx, tx, fix.ConversationID, fix.Parent)
	if err != nil || parent.Status != "blocked" { // finished, or enqueued again by the lead
		return ignoreMissing(err)
	}
	t, err := core.ThreadByID(ctx, tx, fix.ConversationID)
	if err != nil {
		return err
	}
	note := "已自动重新进合并队列：提交已经在讨论串分支里的直接记为 done，其余照常合并"
	if err := tx.Savepoint(ctx, func(sub *core.Tx) error {
		_, _, err := e.Enqueue(ctx, sub, t, parent, MergeRequest{})
		return err
	}); err != nil {
		note = fmt.Sprintf("自动重新入队失败（%v），仍是 blocked：请处理后 enqueue_merge(task_id=%s)，不需要了就 cancel_task", err, parent.ID)
	}
	return e.sched.NotifyLead(ctx, tx, t, fmt.Sprintf("[Merge · %s · resumed] 修复任务 %s 已完成，原任务 %s %s。", parent.ID, fix.ID, parent.ID, note))
}

// mergedBefore reports an entry whose task came through this repository before (failed, or merged
// when another repository failed) and whose pushed commit is in the thread branch by now (a fix
// merged it along): nothing is left to merge.
// A failed check only costs the shortcut: the entry then merges as usual.
func (e *Engine) mergedBefore(ctx context.Context, t core.Thread, repo ghops.Repo, entry core.MergeEntry) bool {
	if entry.TaskID == nil {
		return false
	}
	task, err := core.TaskByID(ctx, e.core.Pool, entry.ThreadID, *entry.TaskID)
	if err != nil {
		return false
	}
	sha := task.Pushed[entry.Repo]
	if len(task.Pushed) == 0 {
		sha = task.HeadSHA
	}
	if sha == "" || !e.cameBefore(ctx, entry) {
		return false
	}
	head, err := e.compareTargetSHA(ctx, t, repo)
	if err != nil || head == "" {
		return false
	}
	ahead, err := e.gh.Ahead(ctx, repo, head, sha)
	if err != nil {
		e.log.Warn("check merged before", "thread_id", t.ID, "repo", repo.Slug, "err", err)
	}
	return err == nil && ahead == 0
}

// cameBefore reports an earlier entry of the same task and repository that conflicted, failed CI or merged.
func (e *Engine) cameBefore(ctx context.Context, entry core.MergeEntry) bool {
	var n int64
	err := e.core.Pool.Gorm(ctx).Table("at_merge_queue").Where("thread_id = ? AND task_id = ? AND repo = ? AND status IN ('conflict','ci_failed','merged')",
		entry.ThreadID, *entry.TaskID, entry.Repo).Count(&n).Error
	return err == nil && n > 0
}
