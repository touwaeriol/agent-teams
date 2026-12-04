package delivery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// ErrUpstreamOpen refuses to merge a branch that carries commits of upstream tasks (soft
// dependencies, core.BranchUpstreams) which are not merged and cannot be queued before it.
var ErrUpstreamOpen = errors.New("分支里带着还没合并的上游任务的提交，上游要先合并")

// upstreamsFirst queues, ahead of task, the upstreams its member's branch carries that are ready to
// merge (handed in, no open gate), in dependency order; one still open refuses the whole merge
// (nothing is queued). seen breaks the recursion when two members' branches carry each other.
func (e *Engine) upstreamsFirst(ctx context.Context, tx *core.Tx, t core.Thread, task core.Task, seen map[string]bool) error {
	if task.TargetBranch != "" {
		return nil // a panel branch carries no member branch
	}
	ups, err := core.BranchUpstreams(ctx, tx, t.ID, task.ClaimedBy, task.ID)
	if err != nil {
		return err
	}
	var ready []core.Task
	var held []string
	for _, u := range ups {
		why, err := upstreamHeld(ctx, tx, task, u)
		switch {
		case err != nil:
			return err
		case why != "":
			held = append(held, why)
		case u.Status != "merging" && !seen[u.ID]:
			ready = append(ready, u.Task)
		}
	}
	if len(held) > 0 {
		return fmt.Errorf("%w：%s", ErrUpstreamOpen, strings.Join(held, "；"))
	}
	seen[task.ID] = true
	for _, u := range ready {
		if _, _, err := e.enqueue(ctx, tx, t, u, MergeRequest{}, seen); err != nil {
			return err
		}
	}
	return nil
}

// upstreamHeld says why upstream u keeps task's branch out of the queue ("" when it is merging or
// may be queued now: handed in with no open review or decision gate).
func upstreamHeld(ctx context.Context, tx *core.Tx, task core.Task, u core.BranchUpstream) (string, error) {
	switch u.Status {
	case "merging":
		return "", nil
	case "failed", "cancelled":
		return endedNote(task, u), nil
	case "review", "decision":
		gates, err := core.OpenGates(ctx, tx, u.ConversationID, u.ID)
		if err != nil || len(gates) == 0 {
			return "", err
		}
		return fmt.Sprintf("上游 %s（%s）的%s还没结束，等它通过", u.ID, u.ClaimedBy, gateWord(gates[0])), nil
	}
	return fmt.Sprintf("上游 %s（%s）现在是 %s，还没提交审查", u.ID, orDefault(u.ClaimedBy, u.Assignee), u.Status), nil
}

// endedNote is the way out for an upstream that will never merge: the member reverts its commits,
// then the lead drops it from the dependencies (core.BranchUpstreams then no longer reads it).
func endedNote(task core.Task, u core.BranchUpstream) string {
	return fmt.Sprintf("上游 %s 已 %s，它的提交不会合并：请 %s 在分支上 revert %s 的提交，再用 set_task_deps 把 %s 从 %s 的依赖里删掉，然后重新 enqueue_merge",
		u.ID, u.Status, task.ClaimedBy, u.ID, u.ID, strings.Join(u.Via, "、"))
}

func gateWord(g core.Task) string {
	if g.Kind == "decision" {
		return "决策关"
	}
	return "审查关"
}

// upstreamHold is the merge loop's guard before it merges entry: an upstream its branch carries
// that is not done holds it. wait: the upstream is queued ahead (it merges first); otherwise
// (its merge failed, it was sent back, cancelled) the reason the entry is cancelled for.
func (e *Engine) upstreamHold(ctx context.Context, t core.Thread, entry core.MergeEntry) (reason string, wait bool, err error) {
	if entry.TaskID == nil {
		return "", false, nil
	}
	task, err := core.TaskByID(ctx, e.core.Pool, entry.ThreadID, *entry.TaskID)
	if err != nil || task.TargetBranch != "" {
		return "", false, ignoreMissing(err)
	}
	ups, err := core.BranchUpstreams(ctx, e.core.Pool, t.ID, orDefault(task.ClaimedBy, entry.Employee), task.ID)
	if err != nil || len(ups) == 0 {
		return "", false, err
	}
	queue, err := core.MergeQueue(ctx, e.core.Pool, t.ID, true)
	if err != nil {
		return "", false, err
	}
	for _, u := range ups {
		if ahead(queue, u.ID, entry.Position) {
			return "", true, nil
		}
	}
	u := ups[0]
	if u.Status == "failed" || u.Status == "cancelled" {
		return endedNote(task, u), false, nil
	}
	return fmt.Sprintf("上游 %s（%s，%s）还没合并，排在它前面的合并条目也没有了：等 %s 合并完成后再 enqueue_merge(task_id=%s)",
		u.ID, u.ClaimedBy, u.Status, u.ID, task.ID), false, nil
}

// ahead reports whether task id has an active entry queued before position.
func ahead(queue []core.MergeEntry, id string, position int64) bool {
	for _, m := range queue {
		if m.TaskID != nil && *m.TaskID == id && m.Position < position {
			return true
		}
	}
	return false
}

// scopeTimeout bounds the compare calls RecordScope makes after complete_task.
const scopeTimeout = 10 * time.Second

// RecordScope stores, for a task handed in on a branch that carries upstream tasks, what it added
// by itself per repository it pushed: its pre-task sync head (the thread branch and the upstream
// commits merged in) to its pushed head, with the files GitHub's compare lists. It runs after the
// commit of complete_task (network); a repository whose compare fails is left out, and the
// reviewer's brief then names the range in words (scheduler.scopeNote).
func (e *Engine) RecordScope(ctx context.Context, threadID, taskID string) error {
	task, err := core.TaskByID(ctx, e.core.Pool, threadID, taskID)
	if err != nil || task.Status != "review" || len(task.Pushed) == 0 {
		return ignoreMissing(err)
	}
	ups, err := core.BranchUpstreams(ctx, e.core.Pool, threadID, task.ClaimedBy, task.ID)
	if err != nil || len(ups) == 0 {
		return err
	}
	th, err := core.ThreadByID(ctx, e.core.Pool, threadID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, scopeTimeout)
	defer cancel()
	scope := map[string]core.TaskMerge{}
	for slug, head := range task.Pushed {
		base := task.Sync[slug].HeadSHA
		if base == "" || base == head {
			continue
		}
		repo, err := e.repoIn(ctx, th.ProjectID, slug)
		if err != nil {
			continue
		}
		files, err := e.gh.Compare(ctx, repo, base, head)
		if err != nil {
			e.log.Warn("compare review scope", "repo", slug, "task", task.ID, "err", err)
			continue
		}
		scope[slug] = core.TaskMerge{Base: base, Head: head, Files: files}
	}
	if len(scope) == 0 {
		return nil
	}
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		_, err := core.UpdateTask(ctx, tx, task, map[string]any{"review_scope": scope})
		return err
	})
}
