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
//
// No scheduler run may land between inserting t2/t3 and completing t2: it would claim both itself
// (t2 → dev-1, t3 → dev-2) and break the claim-on-complete steps below. The periodic sweep is off,
// and the startup run (RunOnStart) and the runs kicked by completing t1 are drained first.
func TestCompleteUnclaimedNamedTaskAndNotYoursDetail(t *testing.T) {
	tm := sharedTeamWith(t, func(e *engine.Engine) { e.Sched.Interval = time.Hour })
	th, lead := tm.openThread(t, "Ownership", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "warmup", "main": "做"})
	dev1, _ := startTask(t, tm, "dev-1", "warmup")
	dev1.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "warmup done"})
	lead.expectSend("[Task t1 · dev-1 · done]")
	tm.drainSchedulerRuns(t)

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
	if badPool.Ok || !strings.Contains(text(badPool), "task t3 is not yours (status=pending, unclaimed, assignee=dev, thread=#1)") ||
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
	if wrongOwner.Ok || !strings.Contains(text(wrongOwner), "task t4 is not yours (status=running, claimed_by=dev-2, thread=#1)") ||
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
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "long work 2", "main": "做"})
	dev2, _ := startTask(t, tm, "dev-2", "long work 2")

	two, lead2 := tm.openThread(t, "WaitingTwo", nil)
	// Named task to dev-1 while every dev is busy in #1: it stays named (no free peer to pool it to).
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "only dev-1", "main": "做"})
	tm.sql(t, `UPDATE at_tasks SET ready_at = now() - interval '11 minutes' WHERE thread_id = $1 AND id = 't1'`, two.ID)

	note1 := lead2.expectSend("[Task t1 · 待领取提醒]")
	if !strings.Contains(note1.Text, "指定的成员 dev-1 正忙在讨论串 #1（任务 t1") ||
		!strings.Contains(note1.Text, `assign_task(assignee="dev")`) {
		t.Fatalf("unexpected named unclaimed note: %s", note1.Text)
	}

	// A pooled task in #2 backdated past UnclaimedAfter.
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
	lead2.mustCall("cancel_task", map[string]any{"task_id": "t1", "reason": "replace"})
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

// TestArchiveCancelsOpenTasksReleasesMemberAndCleansLeaks (#64 / #21 t1 / #62 t26 reproduction):
//  1. Archiving a thread with open tasks (running, review, pending) cancels every non-terminal task
//     and immediately releases the member so waiting tasks in another thread are claimed.
//  2. Historical leaked non-terminal tasks (review, running, blocked) in already-archived threads
//     neither keep the member busy nor survive CleanEndedThreads on startup.
func TestArchiveCancelsOpenTasksReleasesMemberAndCleansLeaks(t *testing.T) {
	tm := sharedTeam(t)
	tm.setRoleCount(t, "dev", 1)

	one, lead1 := tm.openThread(t, "ToArchive", nil)
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "stuck in #1", "main": "做"})
	dev1, _ := startTask(t, tm, "dev-1", "stuck in #1")
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "queued in #1", "main": "做"})

	two, lead2 := tm.openThread(t, "ActiveTwo", nil)
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "waiting in #2", "main": "做"})
	if got := tm.taskRow(t, two.ID, "t1"); got.Status != "pending" {
		t.Fatalf("#2/t1 claimed while dev-1 busy in #1: %+v", got)
	}

	// A merge entry of #1 still queued/merging/ci_running and a nudged task must not survive the archive,
	// and archiving (!deleting) must emit EvMerge for each cancelled entry.
	mergeEvents := tm.b.stream("/api/projects/"+tm.projectID+"/events?topics=merge", "")
	tm.sql(t, `UPDATE at_tasks SET nudges = 2 WHERE thread_id = $1 AND id = 't1'`, one.ID)
	queued := insertQueuedMerge(t, tm, one.ID, "t1")
	mergingEntry := insertQueuedMerge(t, tm, one.ID, "t1")
	tm.sql(t, `UPDATE at_merge_queue SET status = 'merging' WHERE id = $1`, mergingEntry)
	ciEntry := insertQueuedMerge(t, tm, one.ID, "t1")
	tm.sql(t, `UPDATE at_merge_queue SET status = 'ci_running' WHERE id = $1`, ciEntry)

	// Archive #1: #1's open tasks become cancelled, dev-1's #1 session closes, and dev-1 claims #2/t1!
	tm.b.must(200, "POST", "/api/threads/"+one.ID+"/archive", nil, nil)
	for _, mid := range []string{queued, mergingEntry, ciEntry} {
		mergeEvents.wait(t, "merge", `"id":"`+mid+`"`, `"status":"cancelled"`)
		if st := mergeStatus(t, tm, mid); st != "cancelled" {
			t.Fatalf("#1 merge entry %s after archive: %s", mid, st)
		}
	}
	if got := tm.taskRow(t, one.ID, "t1"); got.Nudges != 0 {
		t.Fatalf("#1/t1 nudges after archive: %d", got.Nudges)
	}
	if reason := expectClosed(t, tm.w, tm.n, dev1); reason != "thread_done" {
		t.Fatalf("dev-1 close on archive: %q", reason)
	}
	for _, id := range []string{"t1", "t2"} {
		if got := tm.taskRow(t, one.ID, id); got.Status != "cancelled" || got.FinishedAt == nil {
			t.Fatalf("#1/%s after archive: %+v", id, got)
		}
	}
	dev1In2, _ := startTask(t, tm, "dev-1", "waiting in #2")
	dev1In2.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "done in #2"})
	lead2.expectSend("[Task t1 · dev-1 · done]")

	// Inject historical leaked rows in archived #1 (#21 t1 review + #62 t26 running):
	// 1) dev-1 still counts as idle and claims #2/t2; 2) CleanEndedThreads cancels all leaked rows.
	tm.sql(t, `UPDATE at_tasks SET status = 'review', claimed_by = 'dev-1', finished_at = NULL WHERE thread_id = $1 AND id = 't1'`, one.ID)
	tm.sql(t, `UPDATE at_tasks SET status = 'running', claimed_by = 'dev-1', finished_at = NULL WHERE thread_id = $1 AND id = 't2'`, one.ID)
	if team := text(dev1In2.mustCall("list_team", map[string]any{})); !strings.Contains(team, "dev-1") || !strings.Contains(team, "idle") {
		t.Fatalf("list_team with leaked archived tasks: %s", team)
	}
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "still claims with leak", "main": "做"})
	dev1In2.expectSend("still claims with leak")
	dev1In2.mustCall("complete_task", map[string]any{"task_id": "t2", "summary": "done despite leak"})
	lead2.expectSend("[Task t2 · dev-1 · done]")

	leaked := insertQueuedMerge(t, tm, one.ID, "t2")
	tm.w.e.Orch.CleanEndedThreads(tm.w.ctx)
	for _, id := range []string{"t1", "t2"} {
		if got := tm.taskRow(t, one.ID, id); got.Status != "cancelled" || got.FinishedAt == nil {
			t.Fatalf("#1/%s after CleanEndedThreads: %+v", id, got)
		}
	}
	if st := mergeStatus(t, tm, leaked); st != "cancelled" {
		t.Fatalf("leaked merge entry after CleanEndedThreads: %s", st)
	}

	// Even with NO open tasks left, CleanEndedThreads catches an unclosed session with thread_id IS NULL
	// whose employee belongs to the ended thread (e.thread_id = one.ID) and active merging/ci_running entries.
	tm.sql(t, `UPDATE at_agent_sessions SET state = 'parked', closed_at = NULL, close_reason = '', thread_id = NULL
		WHERE employee_id = (SELECT id FROM at_employees WHERE thread_id = $1 AND tier = 'lead')`, one.ID)
	leakedMerging := insertQueuedMerge(t, tm, one.ID, "t1")
	tm.sql(t, `UPDATE at_merge_queue SET status = 'merging' WHERE id = $1`, leakedMerging)
	leakedCI := insertQueuedMerge(t, tm, one.ID, "t1")
	tm.sql(t, `UPDATE at_merge_queue SET status = 'ci_running' WHERE id = $1`, leakedCI)

	tm.w.e.Orch.CleanEndedThreads(tm.w.ctx)
	if n := tm.count(t, `SELECT count(*) FROM at_agent_sessions s JOIN at_employees e ON e.id = s.employee_id
		WHERE e.thread_id = ? AND s.state <> 'closed'`, one.ID); n != 0 {
		t.Fatalf("unclosed e.thread_id session with thread_id NULL survived CleanEndedThreads: %d", n)
	}
	for _, mid := range []string{leakedMerging, leakedCI} {
		if st := mergeStatus(t, tm, mid); st != "cancelled" {
			t.Fatalf("leaked merge %s after CleanEndedThreads: %s", mid, st)
		}
	}
}

// TestJustOfflineNodeInTurnNotIgnored: when a shared member's node has just gone offline while
// its session in thread #1 is still in_turn=true (after completing #1's task mid-turn), in_turn
// is NOT ignored: neither seats() claims #2's task onto another node nor memberBusyWhere() treats
// the member as free when reporting why #2's task stayed unclaimed.
func TestJustOfflineNodeInTurnNotIgnored(t *testing.T) {
	tm := sharedTeamWith(t, func(e *engine.Engine) { e.Sched.Interval = 150 * time.Millisecond })
	tm.setRoleCount(t, "dev", 1) // no free peer: the named task stays named for the note below
	one, lead1 := tm.openThread(t, "OfflineInTurn", nil)
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "finish mid-turn", "main": "做"})
	dev1, _ := startTask(t, tm, "dev-1", "finish mid-turn")

	turnStarted(dev1)
	eventually(t, "dev-1 session in_turn=true", func() bool {
		return sessionOf(t, tm.w, dev1.session).InTurn
	})
	dev1.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "done before turn_ended"})
	lead1.expectSend("[Task t1 · dev-1 · done]")

	// Connect backup node n2, then take node 1 offline while dev-1's #1 session is still in_turn=true.
	var secondNode nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "backup"}, &secondNode)
	n2 := tm.w.connect(secondNode.Token, nodetest.Options{})
	tm.n.Close()
	eventually(t, "node 1 offline", func() bool {
		var nodeID string
		_ = tm.w.e.Core.Pool.Gorm(tm.w.ctx).Table("at_agent_sessions").Select("node_id").Where("id = ?", dev1.session).Scan(&nodeID)
		return nodeID != "" && !tm.w.e.Orch.NodeOnline(nodeID)
	})

	// Open thread #2 on the online backup node n2 and assign a named task to dev-1.
	var two core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "Two", "brief": "do Two"}, &two)
	lead2, _ := expectOpen(t, tm.w, n2, "lead-2")
	lead2.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "doing"}}})
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "must wait for #1 turn", "main": "做"})

	// Even with n2 online and sweeps running, dev-1 must NOT claim #2/t1 while #1's in_turn is true.
	time.Sleep(350 * time.Millisecond)
	if got := tm.taskRow(t, two.ID, "t1"); got.Status != "pending" || got.ClaimedBy != "" {
		t.Fatalf("#2/t1 claimed while dev-1's just-offline node was still in_turn: %+v", got)
	}

	// Backdate #2/t1 past UnclaimedAfter: memberBusyWhere must report #1's unfinished turn, not free!
	tm.sql(t, `UPDATE at_tasks SET ready_at = now() - interval '11 minutes' WHERE thread_id = $1 AND id = 't1'`, two.ID)
	note := lead2.expectSend("[Task t1 · 待领取提醒]")
	if !strings.Contains(note.Text, "指定的成员 dev-1 在讨论串 #1 的上一轮对话尚未结束") {
		t.Fatalf("expected in_turn busy reason for just-offline node, got: %s", note.Text)
	}
	_ = one
}

func insertQueuedMerge(t *testing.T, tm *team, threadID, taskID string) string {
	t.Helper()
	var id string
	if err := tm.w.e.Core.InTx(tm.w.ctx, func(tx *core.Tx) error {
		m, err := core.InsertMerge(tm.w.ctx, tx, threadID, &taskID, "dev-1", "o/r", "thread/1/dev-1")
		id = m.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func mergeStatus(t *testing.T, tm *team, id string) string {
	t.Helper()
	m, err := core.MergeByID(tm.w.ctx, tm.w.e.Core.Pool, id)
	if err != nil {
		t.Fatal(err)
	}
	return m.Status
}

// TestSessionOutsideThreadDoesNotClaimOnComplete: complete_task from a session not working in the
// task's thread (here a project member's session without thread_id; closed sessions are already
// rejected by the gateway) must not claim a pending task named for the member: claiming would move
// the member and close the very session making the call. It is refused with the task's state.
func TestSessionOutsideThreadDoesNotClaimOnComplete(t *testing.T) {
	tm := sharedTeam(t)
	th, lead := tm.openThread(t, "LateCall", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "warmup", "main": "做"})
	dev1, _ := startTask(t, tm, "dev-1", "warmup")
	dev1.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "warmup done"})
	lead.expectSend("[Task t1 · dev-1 · done]")

	tm.sql(t, `UPDATE at_agent_sessions SET thread_id = NULL WHERE id = $1`, dev1.session)
	if err := tm.w.e.Core.InTx(tm.w.ctx, func(tx *core.Tx) error {
		row, err := core.ThreadByID(tm.w.ctx, tx, th.ID)
		if err != nil {
			return err
		}
		_, err = core.InsertTask(tm.w.ctx, tx, core.NewTask{Thread: row, Assignee: "dev-1", Role: "dev", Instruction: "fresh named", CreatedBy: "lead"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	late := dev1.call("complete_task", map[string]any{"task_id": "t2", "summary": "late"})
	if late.Ok || !strings.Contains(text(late), "task t2 is not yours (status=pending, unclaimed, assignee=dev-1") {
		t.Fatalf("call from a session outside the thread: %+v (%s)", late, text(late))
	}
	if got := tm.taskRow(t, th.ID, "t2"); got.Status == "done" {
		t.Fatalf("t2 completed from a session outside the thread: %+v", got)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_agent_sessions WHERE id = ? AND state = 'closed'`, dev1.session); n != 0 {
		t.Fatal("the calling session was closed by the refused complete_task")
	}
}

// TestCrossThreadCompleteTaskExplainsThreadMismatch: if a member's session is in thread #1 and
// tries to call complete_task for a task_id that exists in thread #2 (for example after receiving
// cross-thread mail from lead-2), the refusal explicitly names both threads.
func TestCrossThreadCompleteTaskExplainsThreadMismatch(t *testing.T) {
	tm := sharedTeam(t)
	_, lead1 := tm.openThread(t, "One", nil)
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "keep dev-1 in #1", "main": "做"})
	dev1, _ := startTask(t, tm, "dev-1", "keep dev-1 in #1")
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "#1 t2 by dev-2", "main": "做"})
	dev2, _ := startTask(t, tm, "dev-2", "#1 t2 by dev-2")

	two, _ := tm.openThread(t, "Two", nil)
	if err := tm.w.e.Core.InTx(tm.w.ctx, func(tx *core.Tx) error {
		th2, err := core.ThreadByID(tm.w.ctx, tx, two.ID)
		if err != nil {
			return err
		}
		for range 3 {
			if _, err := core.InsertTask(tm.w.ctx, tx, core.NewTask{
				Thread: th2, Assignee: "dev-1", Role: "dev", Instruction: "task in #2", CreatedBy: "lead",
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Case 1: #1 has t2 (claimed by dev-2), while #2 ALSO has t2 (assigned to dev-1).
	res1 := dev1.call("complete_task", map[string]any{"task_id": "t2", "summary": "meant #2/t2"})
	if res1.Ok || !strings.Contains(text(res1), "task t2 is not yours (status=running, claimed_by=dev-2, thread=#1)") ||
		!strings.Contains(text(res1), "note: thread #2 has task t2 (status=pending, assignee=dev-1, claimed_by=-) — your session is in thread #1") {
		t.Fatalf("cross-thread collision refusal: %+v (%s)", res1, text(res1))
	}

	// Case 2: #1 has no t3 at all, while #2 has t3 (assigned to dev-1).
	res2 := dev1.call("complete_task", map[string]any{"task_id": "t3", "summary": "meant #2/t3"})
	if res2.Ok || !strings.Contains(text(res2), "no task t3 in thread #1") ||
		!strings.Contains(text(res2), "note: thread #2 has task t3 (status=pending, assignee=dev-1, claimed_by=-) — your session is in thread #1") {
		t.Fatalf("cross-thread missing refusal: %+v (%s)", res2, text(res2))
	}

	dev1.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "done 1"})
	dev2.mustCall("complete_task", map[string]any{"task_id": "t2", "summary": "done 2"})
}

// TestBusyNamedTaskMovesToPool (#113 P10): a task named to a member busy in another thread stays
// named while it is young; once ready for NamedBusyAfter with a free peer of the role, the sweep
// moves it to the role's pool, tells the lead once and the free peer takes it. With no free peer
// it stays named.
func TestBusyNamedTaskMovesToPool(t *testing.T) {
	tm := sharedTeamWith(t, func(e *engine.Engine) { e.Sched.Interval = 150 * time.Millisecond })
	_, lead1 := tm.openThread(t, "BusyOne", nil)
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "busy in one", "main": "做"})
	dev1, _ := startTask(t, tm, "dev-1", "busy in one")

	two, lead2 := tm.openThread(t, "Two", nil)
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "named to busy", "main": "做"})
	time.Sleep(500 * time.Millisecond)
	if got := tm.taskRow(t, two.ID, "t1"); got.Status != "pending" || got.Assignee != "dev-1" {
		t.Fatalf("young named task moved: %+v", got)
	}

	tm.sql(t, `UPDATE at_tasks SET ready_at = now() - interval '6 minutes' WHERE thread_id = $1 AND id = 't1'`, two.ID)
	note := lead2.expectSend("[Task t1 · 点名转岗位队列]")
	for _, part := range []string{"t1 点名给 dev-1", "dev-1 正忙在讨论串 #1", "同岗位 dev-2 空闲", "已转入 dev 岗位队列", "等他空闲后再点名派"} {
		if !strings.Contains(note.Text, part) {
			t.Fatalf("pooled note lacks %q: %s", part, note.Text)
		}
	}
	dev2, _ := startTask(t, tm, "dev-2", "named to busy")
	if got := tm.taskRow(t, two.ID, "t1"); got.Assignee != "dev" || got.ClaimedBy != "dev-2" {
		t.Fatalf("pooled t1: %+v", got)
	}

	// Both devs busy now: a named task waiting past NamedBusyAfter has nobody to go to.
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "no free peer", "main": "做"})
	tm.sql(t, `UPDATE at_tasks SET ready_at = now() - interval '6 minutes' WHERE thread_id = $1 AND id = 't2'`, two.ID)
	time.Sleep(600 * time.Millisecond)
	if got := tm.taskRow(t, two.ID, "t2"); got.Assignee != "dev-1" || got.Status != "pending" {
		t.Fatalf("t2 moved with no free peer: %+v", got)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND meta->>'pooled_task' IS NOT NULL`, two.ID); n != 1 {
		t.Fatalf("pooled notes %d, want 1", n)
	}
	dev2.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "done by peer"})
	dev1.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "one done"})
}
