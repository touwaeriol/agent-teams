package engine_test

import (
	"slices"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestRoleAgentsSchedule (#70): a role lists agent configurations, each with its own runtime,
// model and nodes. New sessions spread over the (agent, node) pairs of the enabled ones by load
// score (two Claude agents on two nodes with two models); a disabled agent never runs; the
// employee records its agent (agent_id, in the member list too); a reopened session stays on its
// agent and node with resume; when that node is gone it moves to another agent with a recap
// (no resume), and to another runtime without the old runtime's /model pick.
func TestRoleAgentsSchedule(t *testing.T) {
	w := newWorld(t, nil)
	tm := &team{w: w, b: w.signUp("agents@example.com")}
	var na, nb nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "a"}, &na)
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "b"}, &nb)
	tm.n = w.connect(na.Token, nodetest.Options{Isolation: "agent_user"})
	nB := w.connect(nb.Token, nodetest.Options{Isolation: "agent_user"})
	A, B := na.Node.ID, nb.Node.ID

	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		r := &roles.Roles[i]
		switch {
		case r.Tier != "member":
			r.NodeIDs = []string{A} // an older client's edit: the agents follow node_ids
		case r.Role == "dev":
			r.Count = 2
			r.Agents = []store.RoleAgent{
				{ID: "claude", Runtime: "claude", Model: "claude-a", NodeIDs: []string{A}, Enabled: true},
				{ID: "fast", Runtime: "claude", Model: "claude-b", NodeIDs: []string{B}, Enabled: true},
				{ID: "codex", Runtime: "codex", Model: "gpt-c", NodeIDs: []string{A}, Enabled: false},
			}
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, &roles)
	for _, r := range roles.Roles {
		if r.Tier == "lead" && (len(r.Agents) != 1 || !slices.Equal(r.Agents[0].NodeIDs, []string{A})) {
			t.Fatalf("lead agents after a node_ids edit %+v", r.Agents)
		}
	}
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	tm.projectID = project.ID
	th, lead := tm.openThread(t, "Agents", nil)

	// lead-1 runs on a: dev-1 takes the idle b (agent fast), dev-2 the tie's first agent (a).
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "task one", "main": "做"})
	dev1, open := expectOpen(t, w, nB, "dev-1")
	if open.Claude == nil || open.Claude.Model != "claude-b" {
		t.Fatalf("dev-1 on b: %+v", open.Claude)
	}
	dev1.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: open.SessionID, MsgID: open.FirstMessage.MsgID})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "task two", "main": "做"})
	_, open2 := expectOpen(t, w, tm.n, "dev-2")
	if open2.Claude == nil || open2.Claude.Model != "claude-a" {
		t.Fatalf("dev-2 on a: %+v", open2.Claude)
	}
	agentOf := func(name string) (string, string) {
		var row struct{ AgentID, Runtime string }
		w.db.Pool.Gorm(w.ctx).Raw(`SELECT agent_id, runtime FROM at_employees WHERE project_id = ? AND name = ?`, tm.projectID, name).Scan(&row)
		return row.AgentID, row.Runtime
	}
	if a, _ := agentOf("dev-1"); a != "fast" {
		t.Fatalf("dev-1 agent %q", a)
	}
	if a, _ := agentOf("dev-2"); a != "claude" {
		t.Fatalf("dev-2 agent %q", a)
	}
	var view core.ThreadView
	tm.b.must(200, "GET", "/api/threads/"+th.ID, nil, &view)
	if i := slices.IndexFunc(view.Members, func(m core.EmployeeBrief) bool { return m.Name == "dev-1" }); i < 0 || view.Members[i].AgentID != "fast" {
		t.Fatalf("member list agent %+v", view.Members)
	}

	// Closed by the node: the next mail resumes on the same agent and node.
	dev1.setState(t, "closed")
	lead.mustCall("send_message", map[string]string{"to": "dev-1", "text": "第一封"})
	again, open := expectOpen(t, w, nB, "dev-1")
	if open.Resume == nil || open.Claude.Model != "claude-b" {
		t.Fatalf("dev-1 did not resume on its agent: resume %+v model %s", open.Resume, open.Claude.Model)
	}
	again.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: open.SessionID, MsgID: open.FirstMessage.MsgID})

	// b is gone: the other Claude agent on a, with a recap instead of resume.
	again.setState(t, "closed")
	nB.Close()
	lead.mustCall("send_message", map[string]string{"to": "dev-1", "text": "第二封"})
	moved, open := expectOpen(t, w, tm.n, "dev-1")
	if open.Resume != nil || open.Claude == nil || open.Claude.Model != "claude-a" || open.FirstMessage == nil || !strings.Contains(open.FirstMessage.Text, "第二封") {
		t.Fatalf("dev-1 moved: resume %+v claude %+v first %+v", open.Resume, open.Claude, open.FirstMessage)
	}
	if a, _ := agentOf("dev-1"); a != "claude" {
		t.Fatalf("dev-1 agent after the move %q", a)
	}
	moved.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: open.SessionID, MsgID: open.FirstMessage.MsgID})

	// Only Codex left on a: the session changes runtime, without resume and without the Claude /model pick.
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		if r := &roles.Roles[i]; r.Role == "dev" {
			r.Agents = []store.RoleAgent{r.Agents[1], r.Agents[2]}
			r.Agents[1].Enabled = true
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	if _, err := store.Exec(w.ctx, w.db.Pool, `UPDATE at_employees SET model = 'claude-picked' WHERE project_id = $1 AND name = 'dev-1'`, tm.projectID); err != nil {
		t.Fatal(err)
	}
	moved.setState(t, "closed")
	lead.mustCall("send_message", map[string]string{"to": "dev-1", "text": "第三封"})
	_, open = expectOpen(t, w, tm.n, "dev-1")
	if open.Runtime != "codex" || open.Resume != nil || open.Codex == nil || open.Codex.Model != "gpt-c" {
		t.Fatalf("dev-1 on codex: runtime %s resume %+v codex %+v", open.Runtime, open.Resume, open.Codex)
	}
	var picked string
	w.db.Pool.Gorm(w.ctx).Raw(`SELECT model FROM at_employees WHERE project_id = ? AND name = 'dev-1'`, tm.projectID).Scan(&picked)
	if a, rt := agentOf("dev-1"); a != "codex" || rt != "codex" || picked != "" {
		t.Fatalf("dev-1 after the runtime change: agent %q runtime %q model %q", a, rt, picked)
	}
}
