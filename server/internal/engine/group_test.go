package engine_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// boundTeam is a project with one node (a) and one dev whose role has a Claude agent (claude-a)
// and a Codex agent (gpt-c), the Codex one on codexNodes ([] = any node). Codex needs an
// isolating node, so the node runs agent_user.
func boundTeam(t *testing.T, codexNodes func(a string) []string) *team {
	t.Helper()
	w := newWorldWith(t, nil, func(e *engine.Engine) { e.Sched.Interval = 150 * time.Millisecond })
	tm := &team{w: w, b: w.signUp("bound@example.com")}
	var na nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "a"}, &na)
	tm.token = na.Token
	tm.n = w.connect(na.Token, nodetest.Options{Isolation: "agent_user"})
	A := na.Node.ID
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		if r := &roles.Roles[i]; r.Role == "dev" {
			r.Count = 1
			r.Agents = []store.RoleAgent{
				{ID: "claude", Runtime: "claude", Model: "claude-a", NodeIDs: []string{A}, Enabled: true},
				{ID: "codex", Runtime: "codex", Model: "gpt-c", NodeIDs: codexNodes(A), Enabled: true},
			}
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	tm.projectID = project.ID
	return tm
}

// employeeModel is a member's /model column (at_employees.model) and its agent.
func (tm *team) employeeModel(t *testing.T, name string) (model, agent string) {
	t.Helper()
	var row struct{ Model, AgentID string }
	tm.w.db.Pool.Gorm(tm.w.ctx).Raw(`SELECT model, agent_id FROM at_employees WHERE project_id = ? AND name = ?`, tm.projectID, name).Scan(&row)
	return row.Model, row.AgentID
}

// TestBoundAgentDispatch (#93 §10 test 1): assign_task binds a task to an agent and a model.
//   - A binding no enabled agent of the role allows is refused, listing the role's agents (an
//     agent the role lacks, a Claude model on Codex).
//   - A member whose session runs on Claude takes a task bound to codex in a fresh session on the
//     Codex agent (the Claude session is closed; the agent is recorded).
//   - A task with a model switches the live session to it (session.set_mode) without touching the
//     member's /model; the next task without one switches back to the usual model.
//   - list_tasks returns the binding.
func TestBoundAgentDispatch(t *testing.T) {
	tm := boundTeam(t, func(a string) []string { return []string{a} })
	_, lead := tm.openThread(t, "Bound", nil)

	for _, bad := range []map[string]any{
		{"assignee": "dev", "instruction": "x", "main": "做", "agent": "antigravity"},
		{"assignee": "dev-1", "instruction": "x", "main": "做", "agent": "codex", "model": "claude-opus-5-5"},
		{"assignee": "dev", "instruction": "x", "main": "做", "model": "bad model!"},
	} {
		res := lead.call("assign_task", bad)
		if res.Ok || !strings.Contains(text(res), "agent 或模型") {
			t.Fatalf("assign %v: ok=%v %s", bad, res.Ok, text(res))
		}
		if bad["agent"] == "antigravity" && (!strings.Contains(text(res), "claude（claude）") || !strings.Contains(text(res), "codex（codex）")) {
			t.Fatalf("refusal lists the role's agents: %s", text(res))
		}
	}
	if n := tm.count(t, `SELECT count(*) FROM at_tasks t JOIN at_threads th ON th.id = t.thread_id WHERE th.project_id = ?`, tm.projectID); n != 0 {
		t.Fatalf("refused assignments stored %d tasks", n)
	}

	// An unbound task: dev-1 opens on Claude (the first agent on a tie).
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "plain one", "main": "做"})
	dev, open := startTask(t, tm, "dev-1", "plain one")
	if open.Runtime != "claude" || open.Claude == nil || open.Claude.Model != "claude-a" {
		t.Fatalf("unbound task on claude: runtime %s claude %+v", open.Runtime, open.Claude)
	}
	dev.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "ok"})
	lead.expectSend("[Task t1 · dev-1 · done]")

	// Bound to codex: the idle Claude session is closed and the brief opens on the Codex agent.
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "codex two", "main": "做", "agent": "codex"})
	if reason := expectClosed(t, tm.w, tm.n, dev); reason != "context_clear" && reason != "switch_thread" { // switch_thread: a daemon without session_compact
		t.Fatalf("claude session close reason %q", reason)
	}
	dev, open = startTask(t, tm, "dev-1", "codex two")
	if open.Runtime != "codex" || open.Codex == nil || open.Codex.Model != "gpt-c" {
		t.Fatalf("bound task on codex: runtime %s codex %+v", open.Runtime, open.Codex)
	}
	if model, agent := tm.employeeModel(t, "dev-1"); agent != "codex" || model != "" {
		t.Fatalf("dev-1 after the bound task: agent %q model %q", agent, model)
	}
	dev.mustCall("complete_task", map[string]any{"task_id": "t2", "summary": "ok"})
	lead.expectSend("[Task t2 · dev-1 · done]")

	// A model for one task: set_mode to it in the same session, /model untouched.
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "model three", "main": "做", "model": "gpt-5.5-mini"})
	if got := dev.expectSetMode(); got != "gpt-5.5-mini" {
		t.Fatalf("set_mode for the task model %q", got)
	}
	dev.expectSend("model three")
	if model, _ := tm.employeeModel(t, "dev-1"); model != "" {
		t.Fatalf("the task model was written to the member: %q", model)
	}
	var listed protocol.ListTasksResult
	res := lead.mustCall("list_tasks", map[string]any{})
	if err := json.Unmarshal(*res.Structured, &listed); err != nil {
		t.Fatal(err)
	}
	for _, s := range listed.Tasks {
		switch s.TaskID {
		case "t2":
			if s.Agent == nil || *s.Agent != "codex" || s.Model != nil {
				t.Fatalf("t2 summary %+v", s)
			}
		case "t3":
			if s.Model == nil || *s.Model != "gpt-5.5-mini" || s.Agent != nil {
				t.Fatalf("t3 summary %+v", s)
			}
		}
	}
	dev.mustCall("complete_task", map[string]any{"task_id": "t3", "summary": "ok"})
	lead.expectSend("[Task t3 · dev-1 · done]")

	// The next task without a model: back to the agent's model.
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "plain four", "main": "做"})
	if got := dev.expectSetMode(); got != "gpt-c" {
		t.Fatalf("set_mode back to the usual model %q", got)
	}
	dev.expectSend("plain four")
	if model, _ := tm.employeeModel(t, "dev-1"); model != "" {
		t.Fatalf("member model after the task %q", model)
	}
}

// TestBoundAgentWaits (#93 §10 test 1): the platform never switches a bound task's agent; it tells
// the lead once when nobody claimed the task for BoundAgentWaitAfter (not at the ten minutes of an
// unbound task), and once when a member claimed it but its session on the bound agent has not
// started for that long (the Codex agent's only node is offline).
func TestBoundAgentWaits(t *testing.T) {
	var offline nodeCreated
	tm := boundTeam(t, func(string) []string { return nil })
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "off"}, &offline)
	off := tm.w.connect(offline.Token, nodetest.Options{Isolation: "agent_user"}) // it isolates Codex, then goes offline
	off.Close()
	eventually(t, "node off offline", func() bool { return !tm.w.e.Gateway.Online(offline.Node.ID) })
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		if r := &roles.Roles[i]; r.Role == "dev" {
			r.Agents[1].NodeIDs = []string{offline.Node.ID}
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	th, lead := tm.openThread(t, "Waits", nil)

	// Claimed, but the session on the offline Codex node never starts.
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "codex held", "main": "做", "agent": "codex"})
	eventually(t, "t1 claimed", func() bool { return tm.taskRow(t, th.ID, "t1").Status == "claimed" })
	tm.sql(t, `UPDATE at_tasks SET claimed_at = now() - interval '16 minutes' WHERE thread_id = $1 AND id = 't1'`, th.ID)
	note := lead.expectSend("[Task t1 · 需要关注]")
	if !strings.Contains(note.Text, "绑定 codex") || !strings.Contains(note.Text, "cancel_task") {
		t.Fatalf("held note %s", note.Text)
	}

	// Pooled behind it: no note at eleven minutes, one at sixteen.
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "codex queued", "main": "做", "agent": "codex"})
	tm.sql(t, `UPDATE at_tasks SET ready_at = now() - interval '11 minutes' WHERE thread_id = $1 AND id = 't2'`, th.ID)
	time.Sleep(600 * time.Millisecond)
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND meta->>'unclaimed_task' = 't2'`, th.ID); n != 0 {
		t.Fatalf("bound task noted at eleven minutes (%d)", n)
	}
	tm.sql(t, `UPDATE at_tasks SET ready_at = now() - interval '16 minutes' WHERE thread_id = $1 AND id = 't2'`, th.ID)
	note = lead.expectSend("[Task t2 · 待领取提醒]")
	if !strings.Contains(note.Text, "任务绑定 codex") || !strings.Contains(note.Text, "不会自动换方案") {
		t.Fatalf("unclaimed note %s", note.Text)
	}

	// Bound to a model only: the same fifteen minutes and note.
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "model queued", "main": "做", "model": "gpt-5.5"})
	tm.sql(t, `UPDATE at_tasks SET ready_at = now() - interval '11 minutes' WHERE thread_id = $1 AND id = 't3'`, th.ID)
	time.Sleep(600 * time.Millisecond)
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND meta->>'unclaimed_task' = 't3'`, th.ID); n != 0 {
		t.Fatalf("model-bound task noted at eleven minutes (%d)", n)
	}
	tm.sql(t, `UPDATE at_tasks SET ready_at = now() - interval '16 minutes' WHERE thread_id = $1 AND id = 't3'`, th.ID)
	note = lead.expectSend("[Task t3 · 待领取提醒]")
	if !strings.Contains(note.Text, "任务绑定 模型 gpt-5.5") {
		t.Fatalf("model-bound unclaimed note %s", note.Text)
	}

	time.Sleep(600 * time.Millisecond)
	for _, c := range []struct{ meta, id string }{{"bound_wait_task", "t1"}, {"unclaimed_task", "t2"}, {"unclaimed_task", "t3"}} {
		if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND meta->>'`+c.meta+`' = ?`, th.ID, c.id); n != 1 {
			t.Fatalf("%s noted %d times, want 1", c.id, n)
		}
	}
	for _, id := range []string{"t1", "t2"} {
		if row := tm.taskRow(t, th.ID, id); row.Agent != "codex" {
			t.Fatalf("%s binding changed: %+v", id, row)
		}
	}
	if _, agent := tm.employeeModel(t, "dev-1"); agent != "codex" {
		t.Fatalf("dev-1 agent %q (the platform switched)", agent)
	}
}

// groupGHTeam is ghTeam with two reviewers (role reviewer, the review gate).
func groupGHTeam(t *testing.T) (*team, *fakeGitHub) {
	t.Helper()
	tm, gh := ghTeam(t)
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	reviewer := roles.Roles[len(roles.Roles)-1]
	reviewer.ID, reviewer.Role, reviewer.Title, reviewer.Count, reviewer.Gate = "", "reviewer", "审查", 2, "review"
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": append(roles.Roles, reviewer)}, nil)
	return tm, gh
}

// groupTask reads a task of the thread.
func groupTask(t *testing.T, tm *team, th core.ThreadView, id string) core.Task {
	t.Helper()
	task, err := core.TaskByID(tm.w.ctx, tm.w.e.Core.Pool, th.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// starve makes every pending task of the thread claimable for longer than StarveAfter and asks
// for a pass: what still stays unclaimed is held by a hard rule.
func starve(t *testing.T, tm *team, th core.ThreadView) {
	t.Helper()
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Exec(`UPDATE at_tasks SET ready_at = now() - interval '1 hour', created_at = now() - interval '1 hour'
		WHERE conversation_id = ? AND status = 'pending'`, th.ID).Error; err != nil {
		t.Fatal(err)
	}
	tm.w.e.Sched.Kick(tm.w.ctx, tm.projectID)
	time.Sleep(time.Second)
}

func mustRefuse(t *testing.T, res protocol.ToolResult, needle string) {
	t.Helper()
	if res.Ok || !strings.Contains(text(res), needle) {
		t.Fatalf("want a refusal with %q, got ok=%v %s", needle, res.Ok, text(res))
	}
}

// TestGroupIsolation (#93 §10 test 2): members of a group work independently.
//   - Two tasks of g1 go to two members; the idle member who did g1's first task never takes a
//     third, even starving, and naming it is refused.
//   - Members of g1 cannot message each other or read each other's task; the lead they can.
//   - A lead's review is never taken by the author of the task it depends on.
//   - Group names of the meeting form (m3, M12) are refused.
func TestGroupIsolation(t *testing.T) {
	tm := sharedTeam(t)
	th, lead := tm.openThread(t, "Group", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "cand A", "main": "做", "group": "g1"})
	dev1, _ := startTask(t, tm, "dev-1", "cand A")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "cand B", "main": "做", "group": "g1"})
	dev2, _ := startTask(t, tm, "dev-2", "cand B")

	mustRefuse(t, dev2.call("send_message", map[string]any{"to": "dev-1", "text": "how did you do it?"}), "group g1")
	mustRefuse(t, dev2.call("get_task", map[string]any{"task_id": "t1"}), "group g1")
	mustRefuse(t, dev1.call("request_review", map[string]any{"reviewer": "dev-2", "summary": "look"}), "group g1")
	dev2.mustCall("send_message", map[string]any{"to": "lead", "text": "question"})
	dev2.mustCall("get_task", map[string]any{"task_id": "t2"})

	dev1.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "A done"})
	lead.expectSend("[Task t1 · dev-1 · done] (group g1) A done")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "cand C", "main": "做", "group": "g1"})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "review A", "main": "做", "kind": "review", "depends_on": []string{"t1"}})
	starve(t, tm, th)
	for _, id := range []string{"t3", "t4"} {
		if task := groupTask(t, tm, th, id); task.Status != "pending" || task.ClaimedBy != "" {
			t.Fatalf("%s went to the idle dev-1: %s by %s", id, task.Status, task.ClaimedBy)
		}
	}
	if note := lead.expectSend("[Task t3 · 待领取提醒]"); !strings.Contains(note.Text, "组 g1 的份数多于 dev 岗位能领的人数（2 人）") ||
		!strings.Contains(note.Text, "dev-1 已经做过组 g1 的另一份任务") {
		t.Fatalf("unclaimed note without the group reason: %s", note.Text)
	}
	mustRefuse(t, lead.call("assign_task", map[string]any{"assignee": "dev-1", "instruction": "x", "main": "做", "group": "g1"}), "独立执行组")
	for _, g := range []string{"m3", "M12"} {
		if res := lead.call("assign_task", map[string]any{"assignee": "dev", "instruction": "x", "main": "做", "group": g}); res.Ok {
			t.Fatalf("group %s accepted", g)
		}
	}

	dev2.mustCall("complete_task", map[string]any{"task_id": "t2", "summary": "B done"})
	lead.expectSend("[Task t2 · dev-2 · done] (group g1) B done")
	eventually(t, "dev-2 takes t3 or t4", func() bool {
		return groupTask(t, tm, th, "t3").ClaimedBy == "dev-2" || groupTask(t, tm, th, "t4").ClaimedBy == "dev-2"
	})
	starve(t, tm, th)
	for _, id := range []string{"t3", "t4"} {
		if task := groupTask(t, tm, th, id); task.ClaimedBy == "dev-1" {
			t.Fatalf("dev-1 took %s", id)
		}
	}
}

// TestGroupTasksEndWithoutGate (#93 §10 test 3, without panel branches): in a project with a
// repository and a review gate:
//   - a code candidate is done at once (no gate task) and enqueue_merge refuses it;
//   - a group review ends done with its verdict, a failed one too (verdict failed, not requeued);
//   - a candidate completed as failed is pushed first, then fails (claimed_by kept);
//   - a member with an unabsorbed candidate takes no writable task of the thread, even starving,
//     and is refused when named; it takes a review; a merged panel branch frees it;
//   - a task claimed around the rule cannot be queued while its branch carries the candidate;
//   - a member whose branch holds pushed, unfinished work is refused a code group task;
//   - a lead's review without a group still opens the gate.
func TestGroupTasksEndWithoutGate(t *testing.T) {
	tm, gh := groupGHTeam(t)
	var th core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "G", "brief": "do G"}, &th)
	lead, _ := expectOpen(t, tm.w, tm.n, "lead-1")
	answerPrepares(t, tm.w, tm.n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "todo"}}})
	platformTasks := func() int {
		return tm.count(t, `SELECT count(*) FROM at_tasks WHERE conversation_id = ? AND created_by = 'platform'`, th.ID)
	}

	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "cand A", "main": "做", "group": "g1"})
	dev1, _ := startTask(t, tm, "dev-1", "cand A")
	answerPrepares(t, tm.w, tm.n)
	completeWithPush(t, tm.w, gh, tm.n, dev1, "t1", "sha-a")
	lead.expectSend("[Task t1 · dev-1 · done] (group g1)")
	if task := groupTask(t, tm, th, "t1"); task.Status != "done" || task.Pushed["o/r"] != "sha-a" || platformTasks() != 0 {
		t.Fatalf("candidate: %s pushed %v, %d platform tasks", task.Status, task.Pushed, platformTasks())
	}
	mustRefuse(t, lead.call("enqueue_merge", map[string]any{"task_id": "t1"}), "候选")

	// group reviews: a negative verdict and a failed review are both done
	lead.mustCall("assign_task", map[string]any{"assignee": "reviewer", "instruction": "review A", "main": "做", "kind": "review", "group": "r1", "depends_on": []string{"t1"}})
	answerPrepares(t, tm.w, tm.n)
	rev1, _ := startTask(t, tm, "reviewer-1", "review A")
	rev1.mustCall("complete_task", map[string]any{"task_id": "t2", "summary": "结论：建议驳回\n边界没处理"})
	lead.expectSend("[Task t2 · reviewer-1 · done] (group r1, verdict reject)")
	lead.mustCall("assign_task", map[string]any{"assignee": "reviewer", "instruction": "review A again", "main": "做", "kind": "review", "group": "r1", "depends_on": []string{"t1"}})
	answerPrepares(t, tm.w, tm.n)
	rev2, _ := startTask(t, tm, "reviewer-2", "review A again")
	rev2.mustCall("complete_task", map[string]any{"task_id": "t3", "summary": "不行", "status": "failed"})
	lead.expectSend("[Task t3 · reviewer-2 · done] (group r1, verdict failed)")
	for id, want := range map[string]string{"t2": "reject", "t3": "failed"} {
		if task := groupTask(t, tm, th, id); task.Status != "done" || task.Verdict != want || task.Attempt != 0 || task.ClaimedBy == "" {
			t.Fatalf("%s: %s verdict %q attempt %d by %q", id, task.Status, task.Verdict, task.Attempt, task.ClaimedBy)
		}
	}
	if platformTasks() != 0 {
		t.Fatal("a group task opened a gate")
	}

	// a failed candidate is pushed first; dev-1 (unabsorbed g1) is refused, dev-2 takes it
	mustRefuse(t, lead.call("assign_task", map[string]any{"assignee": "dev-1", "instruction": "x", "main": "做", "group": "g2"}), "未吸收")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "cand X", "main": "做", "group": "g2"})
	dev2, _ := startTask(t, tm, "dev-2", "cand X")
	answerPrepares(t, tm.w, tm.n)
	callID := dev2.startCall("complete_task", `{"task_id":"t4","summary":"做不出来","status":"failed"}`)
	push(t, tm.w, gh, tm.n, "thread/1/dev-2", "sha-x")
	if res := dev2.result(callID); !res.Ok {
		t.Fatalf("failed candidate: %s", text(res))
	}
	lead.expectSend("[Task t4 · dev-2 · failed] (group g2)")
	if task := groupTask(t, tm, th, "t4"); task.Status != "failed" || task.ClaimedBy != "dev-2" || task.Pushed["o/r"] != "sha-x" {
		t.Fatalf("failed candidate: %s by %q pushed %v", task.Status, task.ClaimedBy, task.Pushed)
	}
	if sha, _ := gh.ref("thread/1/dev-2"); sha != "sha-x" {
		t.Fatalf("member branch %s", sha)
	}

	// both devs hold unabsorbed candidates: no writable work, even starving; a review they take
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "plain work", "main": "做"})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "old work", "main": "做"})
	starve(t, tm, th)
	for _, id := range []string{"t5", "t6"} {
		if task := groupTask(t, tm, th, id); task.Status != "pending" {
			t.Fatalf("%s taken by %s with an unabsorbed candidate", id, task.ClaimedBy)
		}
	}
	// a member holding a candidate still works for another thread
	var other core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "Other", "brief": "do other"}, &other)
	lead2, _ := expectOpen(t, tm.w, tm.n, "lead-2")
	answerPrepares(t, tm.w, tm.n)
	lead2.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "todo"}}})
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "other work", "main": "做"})
	eventually(t, "a dev holding a candidate takes another thread's work", func() bool { return groupTask(t, tm, other, "t1").ClaimedBy != "" })
	answerPrepares(t, tm.w, tm.n)
	// t6 claimed around the rule (an older task): its branch carries g1's candidate
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Exec(`UPDATE at_tasks SET status = 'review', claimed_by = 'dev-1', branch = 'thread/1/dev-1',
		pushed = '{"o/r":"sha-old"}' WHERE conversation_id = ? AND id = 't6'`, th.ID).Error; err != nil {
		t.Fatal(err)
	}
	gh.commit("sha-old", "sha-a")
	mustRefuse(t, lead.call("enqueue_merge", map[string]any{"task_id": "t6"}), "未会审的候选")
	// the check is by history: a head of dev-1 that does not carry the candidate passes
	t6 := groupTask(t, tm, th, "t6")
	t6.Pushed = map[string]string{"o/r": "sha-fresh"}
	thread := must(core.ThreadByID(tm.w.ctx, tm.w.e.Core.Pool, th.ID))
	if err := tm.w.e.Delivery.CheckCandidates(tm.w.ctx, thread, t6, []string{"g1"}); err != nil {
		t.Fatalf("a head without the candidate: %v", err)
	}

	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "plain review", "main": "做", "kind": "review"})
	eventually(t, "a dev takes the plain review", func() bool { return groupTask(t, tm, th, "t7").ClaimedBy != "" })
	reviewer := groupTask(t, tm, th, "t7").ClaimedBy
	agent := map[string]*fakeAgent{"dev-1": dev1, "dev-2": dev2}[reviewer]
	agent.expectSend("plain review")
	answerPrepares(t, tm.w, tm.n)
	agent.mustCall("complete_task", map[string]any{"task_id": "t7", "summary": "看过了"})
	eventually(t, "the lead's review without a group opens the gate", func() bool {
		return groupTask(t, tm, th, "t7").Status == "review" && platformTasks() == 1
	})

	// merged panel branches absorb g1 and g2: the devs are free again
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Exec(`INSERT INTO at_panels (conversation_id, branch, groups, state, ready)
		VALUES (?, 'panel/1/g1', '["g1"]', 'merged', true), (?, 'panel/1/g2', '["g2"]', 'merged', true)`, th.ID, th.ID).Error; err != nil {
		t.Fatal(err)
	}
	if res := lead.call("enqueue_merge", map[string]any{"task_id": "t6"}); strings.Contains(text(res), "候选") {
		t.Fatalf("t6 still refused for the candidate: %s", text(res))
	}
	mustRefuse(t, lead.call("assign_task", map[string]any{"assignee": "dev-1", "instruction": "x", "main": "做", "group": "g3"}), "分支不干净")
	tm.w.e.Sched.Kick(tm.w.ctx, tm.projectID)
	eventually(t, "plain work is taken once the panels merged", func() bool { return groupTask(t, tm, th, "t5").ClaimedBy != "" })
}

// TestGroupCrashRetryCancel (#93 §10 test 3, v8 cases):
//   - a candidate whose session crashed fails at once (claimed_by kept, lead told); a group review
//     whose session crashed is requeued;
//   - Retry refuses a candidate someone took and retries a group review;
//   - cancelling a running candidate pushes it before the member is told to stop, and records it.
func TestGroupCrashRetryCancel(t *testing.T) {
	tm, gh := groupGHTeam(t)
	var th core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "C", "brief": "do C"}, &th)
	lead, _ := expectOpen(t, tm.w, tm.n, "lead-1")
	answerPrepares(t, tm.w, tm.n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "todo"}}})

	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "cand A", "main": "做", "group": "g1"})
	dev1, _ := startTask(t, tm, "dev-1", "cand A")
	answerPrepares(t, tm.w, tm.n)
	lead.mustCall("assign_task", map[string]any{"assignee": "reviewer", "instruction": "review R", "main": "做", "kind": "review", "group": "r1"})
	answerPrepares(t, tm.w, tm.n)
	rev1, _ := startTask(t, tm, "reviewer-1", "review R")

	dev1.turnEnded(100, 1000) // the turn's autoPush records the candidate's push
	push(t, tm.w, gh, tm.n, "thread/1/dev-1", "sha-auto")
	eventually(t, "the autoPush is recorded", func() bool { return groupTask(t, tm, th, "t1").Pushed["o/r"] == "sha-auto" })
	dev1.setState(t, "crashed")
	lead.expectSend("[Task t1 · dev-1 · failed] (group g1) dev-1 的会话崩溃")
	if task := groupTask(t, tm, th, "t1"); task.Status != "failed" || task.ClaimedBy != "dev-1" {
		t.Fatalf("crashed candidate: %s by %q", task.Status, task.ClaimedBy)
	}
	rev1.setState(t, "crashed")
	eventually(t, "the crashed group review is requeued", func() bool {
		task := groupTask(t, tm, th, "t2")
		return task.Attempt == 1 && task.ClaimedBy != "reviewer-1" && !task.Finished()
	})

	code, raw := tm.b.do("POST", "/api/threads/"+th.ID+"/tasks/t1/retry", nil)
	if code != 409 || !strings.Contains(string(raw), "不能重试") {
		t.Fatalf("retry of a taken candidate: %d %s", code, raw)
	}
	lead.mustCall("cancel_task", map[string]any{"task_id": "t2"})
	tm.b.must(200, "POST", "/api/threads/"+th.ID+"/tasks/t2/retry", nil, nil)

	lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "cand C", "main": "做", "group": "g4"})
	dev2, _ := startTask(t, tm, "dev-2", "cand C")
	answerPrepares(t, tm.w, tm.n)
	lead.mustCall("cancel_task", map[string]any{"task_id": "t3"})
	push(t, tm.w, gh, tm.n, "thread/1/dev-2", "sha-c")
	dev2.expectSend("请停止")
	eventually(t, "the cancelled candidate's push is recorded", func() bool { return groupTask(t, tm, th, "t3").Pushed["o/r"] == "sha-c" })
	code, raw = tm.b.do("POST", "/api/threads/"+th.ID+"/tasks/t3/retry", nil)
	if code != 409 || !strings.Contains(string(raw), "不能重试") {
		t.Fatalf("retry of a cancelled candidate: %d %s", code, raw)
	}

	// dev-1 (crashed after an autoPush) and dev-2 (cancelled after a push) hold unabsorbed
	// candidates: plain work stays pending however long it waits
	mustRefuse(t, lead.call("assign_task", map[string]any{"assignee": "dev-1", "instruction": "x", "main": "做"}), "未吸收")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "plain work", "main": "做"})
	starve(t, tm, th)
	if task := groupTask(t, tm, th, "t4"); task.Status != "pending" {
		t.Fatalf("plain work taken by %s", task.ClaimedBy)
	}
}

// TestGroupFailedPushAndOffline: a candidate completed as failed whose push fails still ends
// failed (claimed_by kept, nothing pushed, the call succeeds); cancelling a candidate whose
// member has no node tells the lead its worktree may keep unpushed commits.
func TestGroupFailedPushAndOffline(t *testing.T) {
	tm, _ := ghTeam(t)
	var th core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "F", "brief": "do F"}, &th)
	lead, _ := expectOpen(t, tm.w, tm.n, "lead-1")
	answerPrepares(t, tm.w, tm.n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "todo"}}})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "cand A", "main": "做", "group": "g1"})
	dev1, _ := startTask(t, tm, "dev-1", "cand A")
	answerPrepares(t, tm.w, tm.n)

	callID := dev1.startCall("complete_task", `{"task_id":"t1","summary":"做不出来","status":"failed"}`)
	ctx, cancel := tm.w.waitCtx()
	defer cancel()
	f, err := tm.n.Wait(ctx, protocol.TypeGitPush, nil)
	if err != nil {
		t.Fatal(err)
	}
	var p protocol.GitPush
	_ = f.Decode(&p)
	why := "remote rejected"
	if _, err := tm.n.Send(ctx, protocol.TypeGitResult, protocol.GitResult{JobID: p.JobID, Ok: false, Error: &why}); err != nil {
		t.Fatal(err)
	}
	if res := dev1.result(callID); !res.Ok {
		t.Fatalf("failed candidate with a failed push: %s", text(res))
	}
	lead.expectSend("[Task t1 · dev-1 · failed] (group g1)")
	if task := groupTask(t, tm, th, "t1"); task.Status != "failed" || task.ClaimedBy != "dev-1" || len(task.Pushed) != 0 {
		t.Fatalf("failed candidate: %s by %q pushed %v", task.Status, task.ClaimedBy, task.Pushed)
	}

	lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "cand B", "main": "做", "group": "g2"})
	startTask(t, tm, "dev-2", "cand B")
	answerPrepares(t, tm.w, tm.n)
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Exec(`UPDATE at_employees SET node_id = NULL WHERE project_id = ? AND name = 'dev-2'`, tm.projectID).Error; err != nil {
		t.Fatal(err)
	}
	lead.mustCall("cancel_task", map[string]any{"task_id": "t2"})
	lead.expectSend("dev-2 的工作区可能有未推送的候选提交")
}

// TestBoundAgentAmongMembers (#93 §10 test 1, several members): a task bound to codex goes only to
// a member whose role copy has a Codex agent, even when another idle member comes first and the
// task starves; naming the member without one is refused; an unbound task still goes to it.
func TestBoundAgentAmongMembers(t *testing.T) {
	tm := boundTeam(t, func(a string) []string { return []string{a} })
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		if roles.Roles[i].Role == "dev" {
			roles.Roles[i].Count = 2
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	th, lead := tm.openThread(t, "Bound members", nil)
	// dev-1 keeps an older copy of the role: Claude only
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Exec(`UPDATE at_employees SET spec = jsonb_set(spec, '{agents}',
		(SELECT jsonb_agg(a) FROM jsonb_array_elements(spec->'agents') a WHERE a->>'runtime' = 'claude'))
		WHERE project_id = ? AND name = 'dev-1'`, tm.projectID).Error; err != nil {
		t.Fatal(err)
	}

	mustRefuse(t, lead.call("assign_task", map[string]any{"assignee": "dev-1", "instruction": "x", "main": "做", "agent": "codex"}), "agent 或模型")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "codex one", "main": "做", "agent": "codex"})
	starve(t, tm, th)
	_, open := startTask(t, tm, "dev-2", "codex one")
	if open.Runtime != "codex" {
		t.Fatalf("codex task on %s", open.Runtime)
	}
	if task := groupTask(t, tm, th, "t1"); task.ClaimedBy != "dev-2" {
		t.Fatalf("codex task taken by %q", task.ClaimedBy)
	}
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "plain two", "main": "做"})
	if _, open := startTask(t, tm, "dev-1", "plain two"); open.Runtime != "claude" {
		t.Fatalf("plain task on %s", open.Runtime)
	}
}

// TestTaskModelSurvivesSwitch (#93): while a task with a model runs, a /model switch of the thread
// is saved for the member but its session stays on the task's model, and /model shows the task's
// model; the member's pick applies after the task.
func TestTaskModelSurvivesSwitch(t *testing.T) {
	tm := boundTeam(t, func(a string) []string { return []string{a} })
	th, lead := tm.openThread(t, "Switch", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "model one", "main": "做", "model": "claude-task"})
	dev, open := startTask(t, tm, "dev-1", "model one")
	if open.Claude == nil || open.Claude.Model != "claude-task" {
		t.Fatalf("task model at open: %+v", open.Claude)
	}
	conv := "/api/conversations/" + th.ID + "/model"
	tm.b.must(200, "PUT", conv, map[string]any{"model": "claude-picked", "scope": "thread"}, nil)
	if got := dev.expectSetMode(); got != "claude-task" {
		t.Fatalf("set_mode during the task %q", got)
	}
	if model, _ := tm.employeeModel(t, "dev-1"); model != "claude-picked" {
		t.Fatalf("the member's pick was not saved: %q", model)
	}
	var shown struct {
		Members []struct{ Name, Model, Override string }
	}
	tm.b.must(200, "GET", conv, nil, &shown)
	i := slices.IndexFunc(shown.Members, func(m struct{ Name, Model, Override string }) bool { return m.Name == "dev-1" })
	if i < 0 {
		t.Fatalf("/model lists no dev-1: %+v", shown.Members)
	}
	if m := shown.Members[i]; m.Model != "claude-task" || m.Override != "claude-picked" {
		t.Fatalf("/model shows %+v", m)
	}
	dev.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "ok"})
	lead.expectSend("[Task t1 · dev-1 · done]")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "plain two", "main": "做"})
	if got := dev.expectSetMode(); got != "claude-picked" {
		t.Fatalf("set_mode after the task %q", got)
	}
}

// TestGroupFirstTaskNamedToBusyBranch: the thread's first group task, named to a member whose
// branch holds a task in review, is refused at once (the facts are read for the thread before the
// task exists).
func TestGroupFirstTaskNamedToBusyBranch(t *testing.T) {
	tm, gh := ghTeam(t)
	var th core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "B", "brief": "do B"}, &th)
	lead, _ := expectOpen(t, tm.w, tm.n, "lead-1")
	answerPrepares(t, tm.w, tm.n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "todo"}}})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "plain work", "main": "做"})
	dev1, _ := startTask(t, tm, "dev-1", "plain work")
	answerPrepares(t, tm.w, tm.n)
	completeWithPush(t, tm.w, gh, tm.n, dev1, "t1", "sha-1")
	lead.expectSend("[Task t1 · dev-1 · done]")
	if task := groupTask(t, tm, th, "t1"); task.Status != "review" {
		t.Fatalf("t1 is %s, want review", task.Status)
	}
	mustRefuse(t, lead.call("assign_task", map[string]any{"assignee": "dev-1", "instruction": "cand", "main": "做", "group": "g1"}), "分支不干净")
	if n := tm.count(t, `SELECT count(*) FROM at_tasks WHERE conversation_id = ? AND task_group <> ''`, th.ID); n != 0 {
		t.Fatalf("the refused group task was stored (%d)", n)
	}
}
