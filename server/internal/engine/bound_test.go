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
	if task := taskOf(t, tm, th, "t1"); task.ClaimedBy != "dev-2" {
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

func taskOf(t *testing.T, tm *team, th core.ThreadView, id string) core.Task {
	t.Helper()
	task, err := core.TaskByID(tm.w.ctx, tm.w.e.Core.Pool, th.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	return task
}
