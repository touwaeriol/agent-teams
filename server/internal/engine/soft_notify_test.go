package engine_test

import (
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/status"
)

// TestSoftDependentsHearOfRework (p9-soft-deps §3): when a task with soft dependents is rejected,
// the member working on one is told to go on and the lead's note sorts the dependents by what
// they do; the member does not show as waiting. When the rework is handed in again, that member
// gets the new commit to merge and the lead hears of the dependents handed in on the old one.
func TestSoftDependentsHearOfRework(t *testing.T) {
	tm, gh, th, lead := reviewedTeam(t, "softrework@example.com")
	w, n := tm.w, tm.n
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "写表单", "main": "页面"})
	dev1, open := expectOpen(t, w, n, "dev-1")
	answerPrepares(t, w, n)
	dev1.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev1.session), MsgID: open.FirstMessage.MsgID})
	completeWithPush(t, w, gh, n, dev1, "t1", "sha-dev-1") // review gate t2
	rev, revOpen := expectOpen(t, w, n, "reviewer-1")
	answerPrepares(t, w, n)
	rev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(rev.session), MsgID: revOpen.FirstMessage.MsgID})

	lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "接登录接口", "main": "页面", "depends_on": []string{"t1"}})
	dev2, open2 := expectOpen(t, w, n, "dev-2")
	answerPrepares(t, w, n)
	dev2.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev2.session), MsgID: open2.FirstMessage.MsgID})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "部署", "main": "页面", "depends_on": []string{"t1"}, "dep_wait": "done"})
	// t5 was handed in on t1's old commit, t6 runs on t3 (started on t1 indirectly), t7 is a soft
	// dependent still pending (locked: created hard, then made soft without unlocking it).
	for _, a := range []map[string]any{
		{"instruction": "文案", "depends_on": []string{"t1"}},
		{"instruction": "联调", "depends_on": []string{"t3"}},
		{"instruction": "样式", "depends_on": []string{"t1"}},
	} {
		a["assignee"], a["main"], a["dep_wait"] = "dev", "页面", "done"
		lead.mustCall("assign_task", a)
	}
	tm.sql(t, `UPDATE at_tasks SET status = 'review', dep_wait = 'submitted', claimed_by = 'dev-9' WHERE thread_id = $1 AND id = 't5'`, th.ID)
	tm.sql(t, `UPDATE at_tasks SET status = 'running', dep_wait = 'submitted', claimed_by = 'dev-8' WHERE thread_id = $1 AND id = 't6'`, th.ID)
	tm.sql(t, `UPDATE at_tasks SET dep_wait = 'submitted' WHERE thread_id = $1 AND id = 't7'`, th.ID)

	rev.mustCall("complete_task", map[string]any{"task_id": "t2", "status": "failed", "summary": "缺少输入校验"})
	dev2.expectSend("上游 t1 被审查打回：缺少输入校验")
	note := lead.expectSend("预留给 dev-1 返工")
	for _, part := range []string{"下游 t4（pending）、t7（pending）继续等它返工完成", "下游 t3 已基于它的旧提交在做，已通知成员",
		"下游 t5（review）、t6（running）已基于它的旧提交推进"} {
		if !strings.Contains(note.Text, part) {
			t.Fatalf("rejection note lacks %q: %s", part, note.Text)
		}
	}
	if state := tm.refreshedState(t, "dev-2"); state == "waiting" {
		t.Fatalf("dev-2 working on t3 shows as %s", state)
	}

	answerPrepares(t, w, n)
	dev1.expectSend("缺少输入校验")
	gen := protocol.OpenGen(dev1.gen) // a new call id: completeWithPush's would be deduplicated
	dev1.send(protocol.TypeToolCall, protocol.ToolCall{CallID: "tc_complete_t1_rework", SessionID: protocol.SessionID(dev1.session), OpenGen: &gen,
		Tool: "complete_task", Args: []byte(`{"task_id":"t1","summary":"补了校验","handoff":"接口不变"}`)})
	push(t, w, gh, n, "thread/1/dev-1", "sha-dev-1-rework")
	if res := dev1.result("tc_complete_t1_rework"); !res.Ok {
		t.Fatalf("complete rework: %+v", res)
	}
	resent := dev2.expectSend("上游 t1 已返工并重新提交")
	if !strings.Contains(resent.Text, "git fetch origin thread/1/dev-1 && git merge sha-dev-1-rework") {
		t.Fatalf("resubmission message %s", resent.Text)
	}
	if lateNote := lead.expectSend("已返工重新提交"); !strings.Contains(lateNote.Text, "下游 t5（review · dev-9）基于它返工前的旧提交交付") {
		t.Fatalf("lead's resubmission note %s", lateNote.Text)
	}
	// The pending soft dependent needs no message: the resubmission unlocked it, its sync merges
	// the new commit. The indirect one hears only through t3's member.
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE content LIKE '%已返工并重新提交%'`); n != 1 {
		t.Fatalf("%d resubmission messages, want dev-2's only", n)
	}
}

// TestSoftDependentsHearOfRetriedMerge: a task released to blocked after its review passed (a
// merge conflict) and handed in again with a new commit tells the member working on its soft
// dependent, though its last review was no rejection.
func TestSoftDependentsHearOfRetriedMerge(t *testing.T) {
	tm, gh, th, lead := reviewedTeam(t, "softretry@example.com")
	w, n := tm.w, tm.n
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "写表单", "main": "页面"})
	dev1, open := expectOpen(t, w, n, "dev-1")
	answerPrepares(t, w, n)
	dev1.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev1.session), MsgID: open.FirstMessage.MsgID})
	completeWithPush(t, w, gh, n, dev1, "t1", "sha-dev-1") // review gate t2
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "接登录接口", "main": "页面", "depends_on": []string{"t1"}})
	dev2, open2 := expectOpen(t, w, n, "dev-2")
	answerPrepares(t, w, n)
	dev2.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev2.session), MsgID: open2.FirstMessage.MsgID})

	// The review passed, the merge conflicted and released t1 to blocked; the lead retries it.
	tm.sql(t, `UPDATE at_tasks SET status = 'done' WHERE thread_id = $1 AND id = 't2'`, th.ID)
	tm.sql(t, `UPDATE at_tasks SET status = 'blocked' WHERE thread_id = $1 AND id = 't1'`, th.ID)
	tm.b.must(200, "POST", "/api/threads/"+th.ID+"/tasks/t1/retry", nil, nil)
	answerPrepares(t, w, n)
	dev1.expectSend("写表单")
	gen := protocol.OpenGen(dev1.gen)
	dev1.send(protocol.TypeToolCall, protocol.ToolCall{CallID: "tc_complete_t1_fixed", SessionID: protocol.SessionID(dev1.session), OpenGen: &gen,
		Tool: "complete_task", Args: []byte(`{"task_id":"t1","summary":"解决了冲突","handoff":"接口不变"}`)})
	push(t, w, gh, n, "thread/1/dev-1", "sha-dev-1-fixed")
	if res := dev1.result("tc_complete_t1_fixed"); !res.Ok {
		t.Fatalf("complete after the conflict: %+v", res)
	}
	if resent := dev2.expectSend("上游 t1 已返工并重新提交"); !strings.Contains(resent.Text, "git merge sha-dev-1-fixed") {
		t.Fatalf("resubmission message %s", resent.Text)
	}
}

// TestFailureWarnsStartedDependents (p9-soft-deps §4): a cancelled task blocks its pending
// dependents and leaves the soft dependents already started on it, also through another such
// one, running: their members are asked to pause and the lead gets one note naming both.
func TestFailureWarnsStartedDependents(t *testing.T) {
	tm := sharedTeam(t)
	th, lead := tm.openThread(t, "Fail", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "first", "main": "做"})
	startTask(t, tm, "dev-1", "first")
	for _, a := range []map[string]any{
		{"instruction": "handed in", "depends_on": []string{"t1"}}, // t2: review on t1
		{"instruction": "on top", "depends_on": []string{"t2"}},    // t3: running on t2
		{"instruction": "hard", "depends_on": []string{"t1"}},      // t4: pending → blocked
		{"instruction": "after top", "depends_on": []string{"t3"}}, // t5: pending on t3, left alone
	} {
		a["assignee"], a["main"], a["dep_wait"] = "dev", "做", "done"
		lead.mustCall("assign_task", a)
	}
	tm.sql(t, `UPDATE at_tasks SET dep_wait = 'submitted', status = 'review', claimed_by = 'dev-9' WHERE thread_id = $1 AND id = 't2'`, th.ID)
	tm.sql(t, `UPDATE at_tasks SET dep_wait = 'submitted', status = 'running', claimed_by = 'dev-2' WHERE thread_id = $1 AND id = 't3'`, th.ID)

	lead.mustCall("cancel_task", map[string]any{"task_id": "t1", "reason": "方案变了"})
	_, open := expectOpen(t, tm.w, tm.n, "dev-2")
	if open.FirstMessage == nil || !strings.Contains(open.FirstMessage.Text, "[Task t3 · 暂停] 上游 t1 被取消了") {
		t.Fatalf("dev-2 pause message %+v", open.FirstMessage)
	}
	note := lead.expectSend("[Task t1 · 被取消了]")
	for _, part := range []string{"依赖它的 t4 已标为 blocked", "已基于它的提交开工的 t2（review · dev-9）、t3（running · dev-2）没有停"} {
		if !strings.Contains(note.Text, part) {
			t.Fatalf("lead note lacks %q: %s", part, note.Text)
		}
	}
	for id, want := range map[string]string{"t2": "review", "t3": "running", "t4": "blocked", "t5": "pending"} {
		if got := tm.taskRow(t, th.ID, id).Status; got != want {
			t.Fatalf("%s is %s, want %s", id, got, want)
		}
	}
}

// refreshedState recomputes the status of an employee between turns and returns its state.
func (tm *team) refreshedState(t *testing.T, name string) string {
	t.Helper()
	e, err := core.ProjectMemberByName(tm.w.ctx, tm.w.e.Core.Pool, tm.projectID, name)
	if err != nil {
		t.Fatal(err)
	}
	tm.w.e.Status.Observe(tm.w.ctx, e.ID, status.Observation{Kind: status.TurnEnded})
	if err := tm.w.e.Core.InTx(tm.w.ctx, func(tx *core.Tx) error { return tm.w.e.Status.Refresh(tm.w.ctx, tx, e.ID) }); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Raw(`SELECT state FROM at_employee_status WHERE employee_id = ?`, e.ID).Scan(&state).Error; err != nil {
		t.Fatal(err)
	}
	return state
}
