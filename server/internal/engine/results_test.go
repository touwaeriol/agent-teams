package engine_test

import (
	"fmt"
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

// TestLostResultIsResent: the lead's "审查：通过" note never reached it. While the lead's node is
// offline nothing is sent again (a resend would expire too); once the node is back the sweep
// sends it again, and when that one is lost as well (the session closed) the next session opens
// with it, headed "[补发]" once. A delivered result is not sent again.
func TestLostResultIsResent(t *testing.T) {
	rw := newReviewWorld(t, reviewFeatures, fastSweep)
	passReview(t, rw, "t2", reviewedSHA)
	rw.lead.lostSend(t, "审查（reviewer-1）：通过")
	notes := func(where string) int {
		return rw.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND jsonb_exists(meta, 'task_result') `+where, rw.thread.ID)
	}
	age := func() {
		rw.sql(t, `UPDATE at_messages SET created_at = now() - interval '20 minutes' WHERE conversation_id = $1 AND jsonb_exists(meta, 'task_result')`, rw.thread.ID)
	}
	leadSession := `UPDATE at_agent_sessions SET %s WHERE employee_id = (SELECT id FROM at_employees WHERE thread_id = $1 AND tier = 'lead') AND state <> 'closed'`
	var offline nodeCreated
	rw.b.must(201, "POST", "/api/nodes", map[string]string{"name": "offline"}, &offline)
	var home string
	rw.w.e.Core.Pool.Gorm(rw.w.ctx).Raw(`SELECT node_id FROM at_agent_sessions WHERE id = ?`, rw.lead.session).Scan(&home)

	// The lead's node is offline: no resend, whatever the age.
	rw.sql(t, fmt.Sprintf(leadSession, "node_id = '"+offline.Node.ID+"', state = 'active', in_turn = false"), rw.thread.ID)
	age()
	time.Sleep(2 * time.Second) // a few throttled sweeps
	if n, lost := notes(""), notes("AND delivered_at IS NULL"); n != 1 || lost != 1 {
		t.Fatalf("offline lead: %d notes, %d undelivered", n, lost)
	}

	// Back online: sent again into the live session (and lost once more).
	rw.sql(t, fmt.Sprintf(leadSession, "node_id = '"+home+"'"), rw.thread.ID)
	rw.lead.lostSend(t, "[补发] [Task t1 · dev-1 · done]")

	// The session closed: the next one opens with it.
	rw.sql(t, fmt.Sprintf(leadSession, "state = 'closed', in_turn = false, closed_at = now(), close_reason = 'idle'"), rw.thread.ID)
	age()
	lead, open := expectOpen(t, rw.w, rw.n, "lead-1")
	text := open.FirstMessage.Text
	if !strings.Contains(text, "[补发] [Task t1 · dev-1 · done]") || strings.Contains(text, "[补发] [补发]") || !strings.Contains(text, "审查（reviewer-1）：通过") {
		t.Fatalf("reopened lead's first message: %s", text)
	}
	lead.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(lead.session), MsgID: open.FirstMessage.MsgID})
	eventually(t, "all notes delivered", func() bool { return notes("AND delivered_at IS NULL") == 0 })
	age()
	time.Sleep(2 * time.Second)
	if n := notes(""); n != 3 {
		t.Fatalf("%d result notes after the resends", n)
	}
}

// TestUnreviewedWithoutCommitsIsDone: without a review gate a task of a project with a repository
// that pushed nothing is done at once instead of waiting in review for a merge.
func TestUnreviewedWithoutCommitsIsDone(t *testing.T) {
	gh, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	tm := &team{w: w, b: w.signUp("unreviewed@example.com")}
	var node nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	var conn struct{ ID string }
	tm.b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "web",
		"repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	tm.projectID = project.ID
	tm.n = w.connect(node.Token, nodetest.Options{})
	var th struct{ ID string }
	tm.b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Look", "brief": "看看"}, &th)
	lead, _ := expectOpen(t, w, tm.n, "lead-1")
	answerPrepares(t, w, tm.n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "调研", "status": "doing"}}})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "读代码写结论", "main": "调研"})
	dev1, open := expectOpen(t, w, tm.n, "dev-1")
	answerPrepares(t, w, tm.n)
	dev1.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev1.session), MsgID: open.FirstMessage.MsgID})
	if res, _ := completeTask(t, w, gh, tm.n, dev1, "t1", map[string]string{"o/r": ""}); !res.Ok {
		t.Fatalf("complete t1: %+v", res)
	}
	lead.expectSend("无代码提交，已直接完成")
	if p := tm.taskRow(t, th.ID, "t1"); p.Status != "done" {
		t.Fatalf("t1: %s", p.Status)
	}
}

// lostSend waits for a session.send to this session containing needle and never confirms it.
func (a *fakeAgent) lostSend(t *testing.T, needle string) {
	t.Helper()
	ctx, cancel := a.w.waitCtx()
	defer cancel()
	if _, err := a.node.Wait(ctx, protocol.TypeSessionSend, func(f nodetest.Frame) bool {
		return a.mine(f) && strings.Contains(string(f.Body), needle)
	}); err != nil {
		t.Fatal(err)
	}
}
