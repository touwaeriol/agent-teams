package engine_test

import (
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestAgentSpecOpen (#96): a role's builtin_tools round-trips through the roles API (default
// all, the runtimes' support listed); a daemon with agent_spec gets session.open with only the
// AgentSpec (no legacy block), carrying the role's builtin_tools; the session's mode is still
// recorded as before.
func TestAgentSpecOpen(t *testing.T) {
	w := newWorld(t, nil)
	b := w.signUp("spec@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)

	var body struct {
		Roles    []store.Role
		Runtimes []runtimes.RuntimeInfo
	}
	b.must(200, "GET", "/api/roles", nil, &body)
	if len(body.Runtimes) != 3 || body.Runtimes[0].BuiltinTools != runtimes.BuiltinFull || body.Runtimes[1].BuiltinTools != runtimes.BuiltinFeatures {
		t.Fatalf("runtimes %+v", body.Runtimes)
	}
	for i, r := range body.Roles {
		if r.BuiltinTools.Mode != store.BuiltinAll || r.BuiltinTools.Tools == nil || len(r.BuiltinTools.Tools) != 0 {
			t.Fatalf("default builtin_tools of %s: %+v", r.Role, r.BuiltinTools)
		}
		if r.Tier == "lead" {
			body.Roles[i].BuiltinTools = store.BuiltinTools{Mode: store.BuiltinDeny, Tools: []string{"WebSearch"}}
		}
	}
	bad := append([]store.Role(nil), body.Roles...)
	bad[1].BuiltinTools = store.BuiltinTools{Mode: "some", Tools: []string{" "}}
	b.must(422, "PUT", "/api/roles", map[string]any{"roles": bad}, nil)
	b.must(200, "PUT", "/api/roles", map[string]any{"roles": body.Roles}, nil)
	b.must(200, "GET", "/api/roles", nil, &body)
	for _, r := range body.Roles {
		if r.Tier == "lead" && (r.BuiltinTools.Mode != store.BuiltinDeny || len(r.BuiltinTools.Tools) != 1 || r.BuiltinTools.Tools[0] != "WebSearch") {
			t.Fatalf("saved builtin_tools %+v", r.BuiltinTools)
		}
	}

	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	n := w.connect(node.Token, nodetest.Options{Features: []string{"sessions", "git_worktree", "cred_helper", "file_download", "agent_spec"}})
	var th core.ThreadView
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Spec", "brief": "go"}, &th)
	_, open := expectOpen(t, w, n, "lead-1")
	a := open.Agent
	if a == nil || open.Claude != nil || open.Codex != nil || open.Antigravity != nil {
		t.Fatalf("agent_spec daemon got %+v / claude %v", a, open.Claude)
	}
	if a.Profile != protocol.AgentSpecProfileReadOnly || a.Permission != protocol.AgentSpecPermissionAsk || a.BashPolicy == nil ||
		a.BuiltinTools.Mode != protocol.BuiltinToolsModeDeny || len(a.BuiltinTools.Tools) != 1 || a.Instructions == "" || a.Model == "" {
		t.Fatalf("lead agent %+v", a)
	}
	var mode string
	if err := store.QueryRow(w.ctx, w.db.Pool, `SELECT permission_mode FROM at_agent_sessions WHERE id = $1`, string(open.SessionID)).Scan(&mode); err != nil || mode != "dontAsk" {
		t.Fatalf("recorded mode %q %v", mode, err)
	}
}

// TestLeadRosterListsRoles: a lead's "## Team" lists the member roles it may spawn (role, title,
// enabled runtimes, description), not employees.
func TestLeadRosterListsRoles(t *testing.T) {
	tm := sharedTeam(t)
	var th core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "Roster", "brief": "go"}, &th)
	_, open := expectOpen(t, tm.w, tm.n, "lead-1")
	sys := *open.Claude.SystemAppend
	if !strings.Contains(sys, "## Team (definitions for spawn_agent: a role name; a definition is never occupied)\n- dev (开发, claude) ") ||
		strings.Contains(sys, "dev-1") || strings.Contains(sys, "an employee name") {
		t.Fatalf("roster:\n%s", sys)
	}
}
