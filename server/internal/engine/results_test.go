package engine_test

import (
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func fastSweep(e *engine.Engine) { e.Sched.Interval = 200 * time.Millisecond }

// passReview lets reviewer-1 claim the review gate gateID of the thread and pass it.
func passReview(t *testing.T, rw *reviewWorld, gateID, head string) {
	t.Helper()
	rw.answer(t, rw.reviewSync(t), head)
	rev, open := expectOpen(t, rw.w, rw.n, "reviewer-1")
	answerPrepares(t, rw.w, rw.n)
	rev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(rev.session), MsgID: open.FirstMessage.MsgID})
	rev.mustCall("complete_task", map[string]any{"task_id": gateID, "status": "done", "summary": "调研结论可信"})
}

// TestReviewedWithoutCommitsIsDone: a research task that pushed nothing passes its review and is
// done at once (no merge queue, nothing for the lead to enqueue): the task depending on it starts
// and the lead learns it was finished without code. A task stuck like that from before (in review
// with a passed gate) is finished by the sweep.
func TestReviewedWithoutCommitsIsDone(t *testing.T) {
	gh, ghSrv := newFakeGitHub(t)
	w := newWorldWith(t, ghSrv, fastSweep)
	tm := &team{w: w, b: w.signUp("readonly@example.com")}
	var node nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	reviewer := roles.Roles[2]
	reviewer.ID, reviewer.Role, reviewer.Title, reviewer.Count, reviewer.Gate = "", "reviewer", "审查", 1, "review"
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": append(roles.Roles, reviewer)}, nil)
	tm.setRoleCount(t, "dev", 1)
	var conn struct{ ID string }
	tm.b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "web",
		"repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	tm.projectID = project.ID
	tm.n = w.connect(node.Token, nodetest.Options{Features: reviewFeatures})
	rw := &reviewWorld{team: tm, gh: gh}
	tm.b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Research", "brief": "调研"}, &rw.thread)
	rw.lead, _ = expectOpen(t, w, tm.n, "lead-1")
	answerPrepares(t, w, tm.n)
	rw.lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "调研", "status": "doing"}}})
	rw.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "调研方案", "main": "调研"})
	rw.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "按结论实现", "main": "调研", "depends_on": []string{"t1"}})
	dev1, open := expectOpen(t, w, tm.n, "dev-1")
	answerPrepares(t, w, tm.n)
	dev1.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev1.session), MsgID: open.FirstMessage.MsgID})
	gen := protocol.OpenGen(dev1.gen)
	dev1.send(protocol.TypeToolCall, protocol.ToolCall{CallID: "tc_complete_t1", SessionID: protocol.SessionID(dev1.session), OpenGen: &gen,
		Tool: "complete_task", Args: []byte(`{"task_id":"t1","summary":"done t1","handoff":"结论见总结"}`)})
	pushRepos(t, w, gh, tm.n, map[string]string{"o/r": ""})
	if res := dev1.result("tc_complete_t1"); !res.Ok {
		t.Fatalf("complete t1: %+v", res)
	}
	if p := tm.taskRow(t, rw.thread.ID, "t1"); p.Status != "review" || len(p.Pushed) != 0 || p.HeadSHA != "" {
		t.Fatalf("t1 before review: %s pushed %v head %q", p.Status, p.Pushed, p.HeadSHA)
	}

	passReview(t, rw, "t3", "sha-base")
	rw.lead.expectSend("无代码提交，已直接完成")
	if p := tm.taskRow(t, rw.thread.ID, "t1"); p.Status != "done" {
		t.Fatalf("t1 after passing review: %s", p.Status)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_merge_queue WHERE thread_id = ?`, rw.thread.ID); n != 0 {
		t.Fatalf("%d merge entries for a task without commits", n)
	}
	answerPrepares(t, w, tm.n) // dev-1's pre-task sync for t2
	dev1.expectSend("按结论实现")

	// Passed before this was automatic: the sweep finishes it and tells the lead.
	tm.sql(t, `UPDATE at_tasks SET status = 'review', finished_at = NULL WHERE thread_id = $1 AND id = 't1'`, rw.thread.ID)
	rw.lead.expectSend("[Task t1 · dev-1 · done]")
	if p := tm.taskRow(t, rw.thread.ID, "t1"); p.Status != "done" {
		t.Fatalf("stuck t1 after the sweep: %s", p.Status)
	}
}

// TestLostResultIsResent: the lead's "审查：通过" note never reached it (its session was closed
// with the note still undelivered). The sweep sends it again: the next session opens with it,
// the old note counts as delivered, and a delivered result is not sent a second time.
func TestLostResultIsResent(t *testing.T) {
	rw := newReviewWorld(t, reviewFeatures, fastSweep)
	passReview(t, rw, "t2", reviewedSHA)
	ctx, cancel := rw.w.waitCtx()
	_, err := rw.n.Wait(ctx, protocol.TypeSessionSend, func(f nodetest.Frame) bool {
		return rw.lead.mine(f) && strings.Contains(string(f.Body), "审查（reviewer-1）：通过")
	})
	cancel()
	if err != nil {
		t.Fatal(err) // queued in the session, never confirmed
	}
	rw.sql(t, `UPDATE at_agent_sessions SET state = 'closed', in_turn = false, closed_at = now(), close_reason = 'idle'
		WHERE employee_id = (SELECT id FROM at_employees WHERE thread_id = $1 AND tier = 'lead')`, rw.thread.ID)
	rw.sql(t, `UPDATE at_messages SET created_at = now() - interval '20 minutes' WHERE conversation_id = $1 AND jsonb_exists(meta, 'task_result')`, rw.thread.ID)

	lead, open := expectOpen(t, rw.w, rw.n, "lead-1")
	if !strings.Contains(open.FirstMessage.Text, "[补发] [Task t1 · dev-1 · done]") || !strings.Contains(open.FirstMessage.Text, "审查（reviewer-1）：通过") {
		t.Fatalf("reopened lead's first message: %s", open.FirstMessage.Text)
	}
	lead.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(lead.session), MsgID: open.FirstMessage.MsgID})
	eventually(t, "both notes delivered", func() bool {
		return rw.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND jsonb_exists(meta, 'task_result') AND delivered_at IS NULL`, rw.thread.ID) == 0
	})
	rw.sql(t, `UPDATE at_messages SET created_at = now() - interval '20 minutes' WHERE conversation_id = $1 AND jsonb_exists(meta, 'task_result')`, rw.thread.ID)
	time.Sleep(2 * time.Second) // a few throttled sweeps
	if n := rw.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND jsonb_exists(meta, 'task_result')`, rw.thread.ID); n != 2 {
		t.Fatalf("%d result notes after the resend", n)
	}
}
