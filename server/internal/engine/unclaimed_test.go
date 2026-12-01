package engine_test

import (
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

// TestReviewThreadClaimsAssignedTasks (#64 reproduction): when a thread is in status="review"
// (open PR waiting on manual acceptance or checks) and the lead assigns named or pooled tasks,
// idle members claim them immediately without requiring a pause+resume cycle.
func TestReviewThreadClaimsAssignedTasks(t *testing.T) {
	c := newAcceptCase(t, "manual", "review")
	lead, _ := expectOpen(t, c.w, c.n, "lead-1")
	answerPrepares(t, c.w, c.n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "修", "status": "doing"}}})

	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "fix named in review", "main": "修"})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "fix pooled in review", "main": "修"})

	tm := &team{w: c.w, n: c.n, b: c.b, projectID: c.thread.ProjectID}
	dev1, _ := startTask(t, tm, "dev-1", "fix named in review")
	dev2, _ := startTask(t, tm, "dev-2", "fix pooled in review")
	answerPrepares(t, c.w, c.n)

	if got := tm.taskRow(t, c.thread.ID, "t1"); got.ClaimedBy != "dev-1" || got.Status != "running" {
		t.Fatalf("t1 in review thread: %+v", got)
	}
	if got := tm.taskRow(t, c.thread.ID, "t2"); got.ClaimedBy != "dev-2" || got.Status != "running" {
		t.Fatalf("t2 in review thread: %+v", got)
	}

	gen1 := protocol.OpenGen(dev1.gen)
	dev1.send(protocol.TypeToolCall, protocol.ToolCall{
		CallID: "tc_rev_1", SessionID: protocol.SessionID(dev1.session), OpenGen: &gen1,
		Tool: "complete_task", Args: []byte(`{"task_id":"t1","summary":"named done"}`),
	})
	push(t, c.w, c.gh, c.n, "thread/1/dev-1", "sha-rev-1")
	if res := dev1.result("tc_rev_1"); !res.Ok {
		t.Fatalf("complete t1 in review thread: %+v", res)
	}
	lead.mustCall("cancel_task", map[string]any{"task_id": "t2", "reason": "done enough"})
	_ = dev2
	if v := c.view(t); v.Status != "review" {
		t.Fatalf("thread left review unexpectedly: %s", v.Status)
	}
}

// TestCompleteUnclaimedNamedTaskAndNotYoursDetail:
//  1. An idle member with a session in the thread can complete a ready, unclaimed pending task
//     explicitly assigned to it (#64 t15 scenario: lead messaged dev-1 directly while t15 was pending).
//  2. Completing a generic unclaimed pooled task or another member's task is refused with "is not yours",
//     stating the task's current status, owner/assignee, unmet dependencies, and the caller's own task.
func TestCompleteUnclaimedNamedTaskAndNotYoursDetail(t *testing.T) {
	tm := sharedTeam(t)
	th, lead := tm.openThread(t, "Ownership", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "warmup", "main": "做"})
	dev1, _ := startTask(t, tm, "dev-1", "warmup")
	dev1.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "warmup done"})
	lead.expectSend("[Task t1 · dev-1 · done]")

	if err := tm.w.e.Core.InTx(tm.w.ctx, func(tx *core.Tx) error {
		threadRow, err := core.ThreadByID(tm.w.ctx, tx, th.ID)
		if err != nil {
			return err
		}
		if _, err := core.InsertTask(tm.w.ctx, tx, core.NewTask{
			Thread: threadRow, Assignee: "dev-1", Role: "dev", Instruction: "direct named pending", CreatedBy: "lead",
		}); err != nil {
			return err
		}
		_, err = core.InsertTask(tm.w.ctx, tx, core.NewTask{
			Thread: threadRow, Assignee: "dev", Role: "dev", Instruction: "pooled pending", CreatedBy: "lead",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Pooled pending task t3 is NOT auto-claimed on complete_task even when dev-1 is idle.
	badPool := dev1.call("complete_task", map[string]any{"task_id": "t3", "summary": "wrong"})
	if badPool.Ok || !strings.Contains(text(badPool), "task t3 is not yours (status=pending, unclaimed, assignee=dev)") ||
		!strings.Contains(text(badPool), "you currently hold no claimed/running task") {
		t.Fatalf("pooled pending refusal: %+v (%s)", badPool, text(badPool))
	}

	// Named pending task t2 assigned to dev-1 IS auto-claimed and completed when idle dev-1 completes it.
	dev1.mustCall("complete_task", map[string]any{"task_id": "t2", "summary": "finished via message"})
	lead.expectSend("[Task t2 · dev-1 · done] finished via message")
	if got := tm.taskRow(t, th.ID, "t2"); got.Status != "done" || got.ClaimedBy != "dev-1" {
		t.Fatalf("t2 after auto-claim complete: %+v", got)
	}

	// Completing t2 kicked the scheduler, so sticky dev-1 claims t3 ("pooled pending").
	dev1.expectSend("pooled pending")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "dev2 active task", "main": "做"})
	dev2, _ := startTask(t, tm, "dev-2", "dev2 active task")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "blocked on t4", "main": "做", "depends_on": []string{"t4"}})

	wrongOwner := dev1.call("complete_task", map[string]any{"task_id": "t4", "summary": "oops"})
	if wrongOwner.Ok || !strings.Contains(text(wrongOwner), "task t4 is not yours (status=running, claimed_by=dev-2)") ||
		!strings.Contains(text(wrongOwner), `your current task in this thread is t3 (running) — pass task_id="t3"`) {
		t.Fatalf("wrong owner refusal: %+v (%s)", wrongOwner, text(wrongOwner))
	}

	unready := dev1.call("complete_task", map[string]any{"task_id": "t5", "summary": "too early"})
	if unready.Ok || !strings.Contains(text(unready), "waiting on depends_on=t4[running]") {
		t.Fatalf("unready refusal: %+v (%s)", unready, text(unready))
	}

	dev1.mustCall("complete_task", map[string]any{"task_id": "t3", "summary": "t3 done"})
	dev2.mustCall("complete_task", map[string]any{"task_id": "t4", "summary": "t4 done", "handoff": "none"})
	dev1.expectSend("blocked on t4")
	dev1.mustCall("complete_task", map[string]any{"task_id": "t5", "summary": "t5 done"})
}

// TestOfflineNodeTurnDoesNotBlockClaim: if a member's old node disconnected while its session row
// still had in_turn=true (after its task was already done), the stale TurnThread on the offline
// node must not prevent the member from claiming a task in another thread on an online node.
func TestOfflineNodeTurnDoesNotBlockClaim(t *testing.T) {
	tm := sharedTeam(t)
	tm.setRoleCount(t, "dev", 1)
	var node2 nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "backup"}, &node2)

	one, lead1 := tm.openThread(t, "One", nil)
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "work on n1", "main": "做"})
	dev1, _ := startTask(t, tm, "dev-1", "work on n1")
	dev1.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "done on n1"})
	lead1.expectSend("[Task t1 · dev-1 · done]")

	// Start a turn on dev-1's session on tm.n, then disconnect tm.n abruptly.
	turnStarted(dev1)
	var oldNodeID string
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Raw(`SELECT node_id FROM at_agent_sessions WHERE id = ?`, dev1.session).Scan(&oldNodeID).Error; err != nil {
		t.Fatal(err)
	}
	tm.n.Close()
	eventually(t, "first node offline", func() bool { return !tm.w.e.Gateway.Online(oldNodeID) })

	// Connect backup node n2, open thread #2 and assign a task to dev-1: dev-1 claims it on n2.
	tm.n = tm.w.connect(node2.Token, nodetest.Options{})
	two, lead2 := tm.openThread(t, "Two", nil)
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "work on n2", "main": "做"})
	dev1OnN2, _ := startTask(t, tm, "dev-1", "work on n2")
	if got := tm.taskRow(t, two.ID, "t1"); got.ClaimedBy != "dev-1" || got.Status != "running" {
		t.Fatalf("t1 in #2 not claimed on online node: %+v (one=%s)", got, one.ID)
	}
	dev1OnN2.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "done on n2"})
}

// TestSweepKicksAndNotifiesLeadOnceForUnclaimedTasks:
//  1. Periodic sweep notifies the lead once (never spamming on later sweeps) when a named task stays
//     unclaimed past UnclaimedAfter, explaining which thread the named member is busy in and reminding
//     the lead they can cancel + reassign to the role queue.
//  2. Periodic sweep notifies the lead once when a pooled task stays unclaimed past UnclaimedAfter
//     because all members of that role are busy.
//  3. Periodic sweep claims a ready pending task inserted without an AfterCommit Kick once a member frees up.
func TestSweepKicksAndNotifiesLeadOnceForUnclaimedTasks(t *testing.T) {
	tm := sharedTeamWith(t, func(e *engine.Engine) { e.Sched.Interval = 150 * time.Millisecond })
	one, lead1 := tm.openThread(t, "BusyOne", nil)
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "long work 1", "main": "做"})
	dev1, _ := startTask(t, tm, "dev-1", "long work 1")

	two, lead2 := tm.openThread(t, "WaitingTwo", nil)
	// Named task to dev-1 while dev-1 is busy in #1 and dev-2 is idle.
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "only dev-1", "main": "做"})
	tm.sql(t, `UPDATE at_tasks SET ready_at = now() - interval '11 minutes' WHERE thread_id = $1 AND id = 't1'`, two.ID)

	note1 := lead2.expectSend("[Task t1 · 待领取提醒]")
	if !strings.Contains(note1.Text, "指定的成员 dev-1 正忙在讨论串 #1（任务 t1") ||
		!strings.Contains(note1.Text, `assign_task(assignee="dev")`) ||
		!strings.Contains(note1.Text, "dev-2") {
		t.Fatalf("unexpected named unclaimed note: %s", note1.Text)
	}

	// Make dev-2 busy too, then add a pooled task in #2 backdated past UnclaimedAfter.
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "long work 2", "main": "做"})
	dev2, _ := startTask(t, tm, "dev-2", "long work 2")
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "pooled waiting", "main": "做"})
	tm.sql(t, `UPDATE at_tasks SET ready_at = now() - interval '11 minutes' WHERE thread_id = $1 AND id = 't2'`, two.ID)

	note2 := lead2.expectSend("[Task t2 · 待领取提醒]")
	if !strings.Contains(note2.Text, "没有 dev 岗位的空闲成员") ||
		!strings.Contains(note2.Text, "dev-1 正忙在讨论串 #1") ||
		!strings.Contains(note2.Text, "dev-2 正忙在讨论串 #1") {
		t.Fatalf("unexpected pooled unclaimed note: %s", note2.Text)
	}

	// Let multiple sweep intervals pass: neither t1 nor t2 may notify lead-2 a second time.
	time.Sleep(650 * time.Millisecond)
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND meta->>'unclaimed_task' = 't1'`, two.ID); n != 1 {
		t.Fatalf("t1 notified %d times, want 1", n)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND meta->>'unclaimed_task' = 't2'`, two.ID); n != 1 {
		t.Fatalf("t2 notified %d times, want 1", n)
	}

	// Insert t3 directly in SQL without Kick while dev-2 finishes its task without triggering #2:
	// verify the periodic sweep picks up pending+ready work automatically.
	lead2.mustCall("cancel_task", map[string]any{"task_id": "t2", "reason": "replace"})
	dev2.mustCall("complete_task", map[string]any{"task_id": "t2", "summary": "done 2"})
	lead1.expectSend("[Task t2 · dev-2 · done]")
	if err := tm.w.e.Core.InTx(tm.w.ctx, func(tx *core.Tx) error {
		thRow, err := core.ThreadByID(tm.w.ctx, tx, two.ID)
		if err != nil {
			return err
		}
		_, err = core.InsertTask(tm.w.ctx, tx, core.NewTask{
			Thread: thRow, Assignee: "dev", Role: "dev", Instruction: "picked up by sweep without kick", CreatedBy: "lead",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if reason := expectClosed(t, tm.w, tm.n, dev2); reason != "switch_thread" {
		t.Fatalf("dev-2 close reason: %q (one=%s)", reason, one.ID)
	}
	movedDev2, _ := startTask(t, tm, "dev-2", "picked up by sweep without kick")
	movedDev2.mustCall("complete_task", map[string]any{"task_id": "t3", "summary": "sweep claimed done"})
	dev1.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "done 1"})
}
