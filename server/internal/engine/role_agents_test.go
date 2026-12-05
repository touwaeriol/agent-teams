package engine_test

import (
	"slices"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestRoleAgentsSchedule (#70): a role lists agent configurations, each with its own runtime,
// model and nodes. Runs of the role spread over the (agent, node) pairs of the enabled ones by
// load score (two Claude agents on two nodes with two models); a disabled agent never runs; an
// older client's node_ids edit of the lead's role becomes its agents' nodes.
func TestRoleAgentsSchedule(t *testing.T) {
	w := newWorld(t, nil)
	tm := &team{w: w, b: w.signUp("agents@example.com")}
	var na, nb nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "a"}, &na)
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "b"}, &nb)
	tm.n = w.connect(na.Token, nodetest.Options{Isolation: "agent_user", Features: runFeatures})
	nB := w.connect(nb.Token, nodetest.Options{Isolation: "agent_user", Features: runFeatures})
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

	// lead-1 runs on a: a1 takes the idle b (agent fast), a2 the tie's first agent (a).
	lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "task one"})
	_, open := expectOpen(t, w, nB, "a1")
	if open.Claude == nil || open.Claude.Model != "claude-b" {
		t.Fatalf("a1 on b: %+v", open.Claude)
	}
	lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "task two"})
	_, open2 := expectOpen(t, w, tm.n, "a2")
	if open2.Claude == nil || open2.Claude.Model != "claude-a" {
		t.Fatalf("a2 on a: %+v", open2.Claude)
	}
	var view core.ThreadView
	tm.b.must(200, "GET", "/api/threads/"+th.ID, nil, &view)
	if len(view.Members) != 1 {
		t.Fatalf("runs are not thread members: %+v", view.Members)
	}
}
