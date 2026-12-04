package delivery

import (
	"cmp"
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
// (nothing is queued). An upstream whose merge failed stands in by its open fix task (standIn).
// seen holds the tasks this call queues: it breaks the recursion when two members' branches carry
// each other, and an upstream in it is already on its way.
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
		if u, err = standIn(ctx, tx, u); err != nil {
			return err
		}
		if seen[u.ID] {
			continue
		}
		why, err := upstreamHeld(ctx, tx, task, u)
		switch {
		case err != nil:
			return err
		case why != "":
			held = append(held, why)
		case u.Status != "merging":
			ready = append(ready, u.Task)
		}
	}
	if len(held) > 0 {
		return fmt.Errorf("%w：%s", ErrUpstreamOpen, strings.Join(held, "；"))
	}
	seen[task.ID] = true
	for _, u := range ready {
		if seen[u.ID] {
			continue // queued meanwhile, by the recursion into another upstream
		}
		seen[u.ID] = true
		if _, _, err := e.enqueue(ctx, tx, t, u, MergeRequest{}, seen); err != nil {
			return err
		}
	}
	return nil
}

// standIn is what merges upstream u's commits: u itself, or, when its merge failed (blocked) and
// the merge loop gave it a fix task not finished yet, that fix (once merged it queues u again,
// ResumeFixed, and u's commits are in by then); a fix whose own merge failed stands in by its fix
// in turn, down to the newest one. The stand-in's Parent is u, the upstream it is named after.
func standIn(ctx context.Context, q core.DB, u core.BranchUpstream) (core.BranchUpstream, error) {
	s := u
	for range maxFixChain {
		if s.Status != "blocked" {
			break
		}
		fix, ok, err := core.OpenFix(ctx, q, s.ConversationID, s.ID)
		if err != nil || !ok {
			return s, err
		}
		fix.Parent = u.ID
		s = core.BranchUpstream{Task: fix, Depth: u.Depth, Via: u.Via}
	}
	return s, nil
}

// maxFixChain bounds standIn's walk down fixes of fixes.
const maxFixChain = 8

// upstreamHeld says why upstream u (or its fix, standIn) keeps task's branch out of the queue (""
// when it is merging or may be queued now: handed in with no open review or decision gate, or
// released by the merge loop after its merge failed).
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
		return fmt.Sprintf("%s的%s还没结束，等它通过", upstreamName(u), gateWord(gates[0])), nil
	case "blocked":
		released, err := cancelledUnmerged(ctx, tx, u.ConversationID, u.ID)
		if err != nil || released {
			return "", err
		}
		why := fmt.Sprintf("%s现在是 blocked：先处理好它，再重新 enqueue_merge(task_id=%s)", upstreamName(u), task.ID)
		if id := upstreamID(u); id != u.ID {
			why += fmt.Sprintf("；也可以直接 enqueue_merge(task_id=%s)，它的分支带着修复的提交", id)
		}
		return why, nil
	}
	return fmt.Sprintf("%s现在是 %s，还没提交审查", upstreamName(u), u.Status), nil
}

// upstreamName names an upstream in a refusal, a fix standing in for one by its parent too.
func upstreamName(u core.BranchUpstream) string {
	who := cmp.Or(u.ClaimedBy, u.ReservedFor, u.Assignee)
	if upstreamID(u) != u.ID {
		return fmt.Sprintf("上游 %s 合并没成功，它的修复任务 %s（%s）", u.Parent, u.ID, who)
	}
	return fmt.Sprintf("上游 %s（%s）", u.ID, who)
}

// upstreamID is the upstream task a stand-in fix is named after (standIn), else u itself.
func upstreamID(u core.BranchUpstream) string {
	if u.Kind == "fix" && u.Parent != "" {
		return u.Parent
	}
	return u.ID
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
// that is not done holds it. wait: an upstream is queued ahead (it merges first). An upstream
// queued behind it lets it merge: only two branches that carry each other's commits are queued
// so (upstreamsFirst), and the first merges both. An upstream with no active entry at all (its
// merge failed, it was sent back or cancelled) gives the reason the entry is cancelled for.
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
	var missing *core.BranchUpstream
	for _, u := range ups {
		if pos := queuedAt(queue, u.ID); pos >= 0 {
			if pos < entry.Position {
				return "", true, nil
			}
			continue
		}
		s, err := standIn(ctx, e.core.Pool, u)
		if err != nil {
			return "", false, err
		}
		switch pos := queuedAt(queue, s.ID); {
		case pos < 0 && missing == nil:
			missing = &s
		case pos >= 0 && pos < entry.Position:
			return "", true, nil
		}
	}
	if missing == nil {
		return "", false, nil
	}
	if missing.Status == "failed" || missing.Status == "cancelled" {
		return endedNote(task, *missing), false, nil
	}
	return fmt.Sprintf("%s还没合并（%s），队列里也没有它的合并条目：等它能合并（提交了审查、关卡已过，或合并失败后已处理好）再 enqueue_merge(task_id=%s)，平台会先把它入队",
		upstreamName(*missing), missing.Status, task.ID), false, nil
}

// queuedAt is the position of task id's first active entry in queue (-1 when it has none).
func queuedAt(queue []core.MergeEntry, id string) int64 {
	for _, m := range queue {
		if m.TaskID != nil && *m.TaskID == id {
			return m.Position
		}
	}
	return -1
}

// scopeOf is the range base..head with the files compare lists; when compare fails it keeps only
// the base (no head: the brief names the range in words, and the next round keeps the base).
func (e *Engine) scopeOf(ctx context.Context, projectID, slug, base, head string) core.TaskMerge {
	repo, err := e.repoIn(ctx, projectID, slug)
	if err == nil {
		var files []string
		if files, err = e.gh.Compare(ctx, repo, base, head); err == nil {
			return core.TaskMerge{Base: base, Head: head, Files: files}
		}
	}
	e.log.Warn("compare review scope", "repo", slug, "err", err)
	return core.TaskMerge{Base: base}
}

// scopeTimeout bounds the compare calls RecordScope makes after complete_task.
const scopeTimeout = 10 * time.Second

// RecordScope stores, for a task handed in on a branch that carries upstream tasks, what it added
// by itself per repository it pushed: its pre-task sync head (the thread branch and the upstream
// commits merged in) to its pushed head, with the files GitHub's compare lists. It runs after the
// commit of complete_task (network). Rework keeps the first round's base, so the range still holds
// every commit of the task; a repository whose compare fails keeps only the base, and the reviewer's
// brief then names the range in words (scheduler.scopeNote).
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
		// the first round's base: a rework's sync head already holds the earlier commits
		base := cmp.Or(task.ReviewScope[slug].Base, task.Sync[slug].HeadSHA)
		if base == "" || base == head {
			continue
		}
		scope[slug] = e.scopeOf(ctx, th.ProjectID, slug, base, head)
	}
	if len(scope) == 0 {
		return nil
	}
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		_, err := core.UpdateTask(ctx, tx, task, map[string]any{"review_scope": scope})
		return err
	})
}
