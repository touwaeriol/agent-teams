package engine_test

import (
	"encoding/json"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// agyEffortSession opens an Antigravity session (effort picked: high) on a node with features and
// returns its session.open and the controls' URL.
func agyEffortSession(t *testing.T, features ...string) (protocol.SessionOpen, *browser, string) {
	t.Helper()
	w := newWorld(t, nil)
	b := w.signUp("agy-effort@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "agy"}, &node)
	cli, auth := "1.5.20", protocol.AntigravityRuntimeAuth("oauth")
	n := w.connect(node.Token, nodetest.Options{MaxActive: 4, Isolation: "agent_user",
		Features: append([]string{"sessions", "git_worktree", "cred_helper", "file_download", "session_controls"}, features...),
		Runtimes: &protocol.Runtimes{Antigravity: &protocol.AntigravityRuntime{CLI: &cli, Auth: &auth}}})
	var roles struct{ Roles []store.Role }
	b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		if r := &roles.Roles[i]; r.Role == "dev" {
			r.Agents, r.Runtime, r.Runtimes, r.Model = nil, "antigravity", []string{"antigravity"}, ""
		}
	}
	b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	var created struct{ Project struct{ ID string } }
	b.must(201, "POST", "/api/sessions", map[string]any{"message": "go", "role": "dev", "runtime": "antigravity",
		"node_id": node.Node.ID, "effort": "high", "repos": []any{}}, &created)
	_, open := expectOpen(t, w, n, "lead-1")
	return open, b, "/api/projects/" + created.Project.ID + "/session-controls"
}

// TestAntigravityEffort (#96): an Antigravity session's effort reaches a daemon with agent_spec
// in the AgentSpec and is recorded; the menu is the default thought levels (no levels reported)
// and checks a pick. A daemon without agent_spec gets the legacy block without effort and no menu.
func TestAntigravityEffort(t *testing.T) {
	open, b, base := agyEffortSession(t, "agent_spec")
	if open.Agent == nil || open.Antigravity != nil || open.Agent.Effort == nil || *open.Agent.Effort != "high" {
		t.Fatalf("agent_spec daemon: %+v / %+v", open.Agent, open.Antigravity)
	}
	var c controlsView
	b.must(200, "GET", base, nil, &c)
	if strings.Join(c.Efforts, ",") != "low,medium,high,xhigh" || c.Effort != "high" || c.NodeOutdated {
		t.Fatalf("controls %+v", c)
	}
	b.must(422, "PUT", base, map[string]any{"effort": "max"}, nil)
	c = controlsView{}
	b.must(200, "PUT", base, map[string]any{"effort": "xhigh"}, &c)
	if c.Pending == nil || c.Pending.Effort != "xhigh" {
		t.Fatalf("switch %+v", c)
	}
}

func TestAntigravityEffortOldDaemon(t *testing.T) {
	open, b, base := agyEffortSession(t)
	if open.Agent != nil || open.Antigravity == nil || strings.Contains(string(mustMarshal(t, open.Antigravity)), "effort") {
		t.Fatalf("old daemon: %+v", open.Antigravity)
	}
	var c controlsView
	b.must(200, "GET", base, nil, &c)
	if len(c.Efforts) != 0 || c.Effort != "" {
		t.Fatalf("no effort menu without agent_spec: %+v", c)
	}
	b.must(422, "PUT", base, map[string]any{"effort": "low"}, nil)
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
