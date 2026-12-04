package engine_test

import (
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
)

const devBranch = "thread/1/dev-1"

// conflicted enqueues a task of dev-1 whose merge conflicts: t2 blocked, its fix t3 sent to dev-1,
// and t4 (lead's, depends on t2) waiting.
func (c *mergeCase) conflicted(t *testing.T) {
	t.Helper()
	c.gh.setConflict(defaultRepo, devBranch, true)
	c.task(t, "加记住我")
	c.lead.expectSend("合并冲突")
	c.dev.expectSend("[Task t3")
	c.lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "接着做下游", "main": "页面", "depends_on": []string{"t2"}})
	if st := taskStatus(t, c.w, c.thread.ID, "t2"); st != "blocked" {
		t.Fatalf("t2 after its conflict: %s", st)
	}
}

// fixAndMerge completes the fix id with sha (no push when sha is ""), and, with commits, the lead
// enqueues it (no reviewer here).
func (c *mergeCase) fixAndMerge(t *testing.T, id, sha string) {
	t.Helper()
	if sha == "" {
		completeTask(t, c.w, c.gh, c.n, c.dev, id, map[string]string{defaultRepo: ""})
		return
	}
	completeWithPush(t, c.w, c.gh, c.n, c.dev, id, sha)
	c.lead.expectSend("[Task " + id + " · dev-1 · done]")
	c.lead.mustCall("enqueue_merge", map[string]any{"task_id": id})
}

// resumed waits for t2 to be done and its dependent t4 to start, and returns how often dev-1's
// branch was merged.
func (c *mergeCase) resumed(t *testing.T) int {
	t.Helper()
	c.lead.expectSend("[Merge · t2 · resumed] 修复任务")
	eventually(t, "t2 done", func() bool { return taskStatus(t, c.w, c.thread.ID, "t2") == "done" })
	c.dev.expectSend("接着做下游")
	return strings.Count(strings.Join(c.gh.mergeLog(), ","), devBranch+"→")
}

// TestMergeFixResumesOriginal (#112 P12): once the platform's merge fix is done the task whose
// merge failed is no longer left blocked for the lead: its commits already in the thread branch
// finish it without a merge, else it merges again, and the task waiting on it starts.
func TestMergeFixResumesOriginal(t *testing.T) {
	t.Run("fix merged with the original's commits", func(t *testing.T) {
		c := newMergeCase(t, nil)
		c.conflicted(t)
		c.gh.setConflict(defaultRepo, devBranch, false)
		c.gh.commit("sha-fix-3", "sha-dev-t2")
		c.fixAndMerge(t, "t3", "sha-fix-3")
		if merges := c.resumed(t); merges != 2 { // t1 and the fix t3; t2 itself was not merged again
			t.Fatalf("dev-1 merged %d times: %v", merges, c.gh.mergeLog())
		}
		c.lead.expectSend("任务 t2 的提交已经在讨论串分支里（仓库 o/r")
	})
	t.Run("original commits missing: merged again", func(t *testing.T) {
		c := newMergeCase(t, nil)
		c.conflicted(t)
		c.gh.setConflict(defaultRepo, devBranch, false)
		c.fixAndMerge(t, "t3", "sha-fix-3") // a history that does not hold sha-dev-t2
		if merges := c.resumed(t); merges != 3 {
			t.Fatalf("dev-1 merged %d times, want t1, t3 and t2 again: %v", merges, c.gh.mergeLog())
		}
		c.lead.expectSend("[Merge · t2 · dev-1 · merged]")
	})
	t.Run("fix without commits", func(t *testing.T) {
		c := newMergeCase(t, nil)
		c.conflicted(t)
		c.gh.setConflict(defaultRepo, devBranch, false) // e.g. the thread branch changed meanwhile
		c.fixAndMerge(t, "t3", "")
		c.lead.expectSend("无代码提交，已直接完成")
		if merges := c.resumed(t); merges != 2 {
			t.Fatalf("dev-1 merged %d times, want t1 and t2 again: %v", merges, c.gh.mergeLog())
		}
	})
	t.Run("nested fix", func(t *testing.T) {
		c := newMergeCase(t, nil)
		c.conflicted(t)
		c.gh.commit("sha-fix-3", "sha-dev-t2")
		c.fixAndMerge(t, "t3", "sha-fix-3") // still conflicts: t3 gets its own fix t5
		c.lead.expectSend("已派修复任务 t5")
		c.dev.expectSend("[Task t5")
		if st := taskStatus(t, c.w, c.thread.ID, "t2"); st != "blocked" {
			t.Fatalf("t2 while t3 is fixed: %s", st)
		}
		c.gh.setConflict(defaultRepo, devBranch, false)
		c.gh.commit("sha-fix-5", "sha-fix-3")
		c.fixAndMerge(t, "t5", "sha-fix-5")
		c.lead.expectSend("[Merge · t3 · resumed] 修复任务 t5")
		if merges := c.resumed(t); merges != 2 { // t1 and t5 only
			t.Fatalf("dev-1 merged %d times: %v", merges, c.gh.mergeLog())
		}
		if st := taskStatus(t, c.w, c.thread.ID, "t3"); st != "done" {
			t.Fatalf("intermediate fix t3: %s", st)
		}
	})
}

// TestReviewedMergeFixIsEnqueued (#112 P12): a merge fix of the platform that passed its review is
// queued at once (the lead had nothing to add); a lead's task that passed waits for enqueue_merge.
func TestReviewedMergeFixIsEnqueued(t *testing.T) {
	rw := newReviewWorld(t, reviewFeatures, nil)
	rw.answer(t, rw.reviewSync(t), reviewedSHA)
	rev, open := expectOpen(t, rw.w, rw.n, "reviewer-1")
	answerPrepares(t, rw.w, rw.n)
	rev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(rev.session), MsgID: open.FirstMessage.MsgID})
	rev.mustCall("complete_task", map[string]any{"task_id": "t2", "status": "done", "summary": "可以"})
	if note := rw.lead.expectSend("[Task t1 · dev-1 · done]"); strings.Contains(note.Text, "自动进合并队列") {
		t.Fatalf("lead's task enqueued by itself: %q", note.Text)
	}
	if st := rw.taskRow(t, rw.thread.ID, "t1").Status; st != "review" {
		t.Fatalf("t1 after its review: %s", st)
	}

	rw.gh.setConflict(defaultRepo, devBranch, true)
	rw.lead.mustCall("enqueue_merge", map[string]any{"task_id": "t1"})
	rw.lead.expectSend("已派修复任务 t3")
	answerPrepares(t, rw.w, rw.n)
	rw.dev1.expectSend("[Task t3")
	rw.gh.setConflict(defaultRepo, devBranch, false)
	rw.gh.commit("sha-fix-3", reviewedSHA)
	completeWithPush(t, rw.w, rw.gh, rw.n, rw.dev1, "t3", "sha-fix-3")
	rw.answer(t, rw.reviewSync(t), "sha-fix-3")
	rev.expectSend("t3")
	rev.mustCall("complete_task", map[string]any{"task_id": "t4", "status": "done", "summary": "冲突解决得对"})
	rw.lead.expectSend("已自动进合并队列")
	eventually(t, "t3 merged", func() bool { return rw.taskRow(t, rw.thread.ID, "t3").Status == "done" })
	rw.lead.expectSend("[Merge · t1 · resumed] 修复任务 t3")
	eventually(t, "t1 done", func() bool { return rw.taskRow(t, rw.thread.ID, "t1").Status == "done" })
}
