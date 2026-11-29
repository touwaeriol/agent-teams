package orchestrator

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// agentSpec is a member role with two Claude agents (opus on n1, sonnet on n2), a Codex one and
// a disabled Antigravity one.
func agentSpec() store.Role {
	return store.Role{Agents: []store.RoleAgent{
		{ID: "claude", Runtime: runtimes.Claude, Model: "opus", NodeIDs: []string{"n1"}, Enabled: true},
		{ID: "fast", Runtime: runtimes.Claude, Model: "sonnet", NodeIDs: []string{"n2"}, Enabled: true},
		{ID: "codex", Runtime: runtimes.Codex, Model: "gpt-role", Enabled: true},
		{ID: "agy", Runtime: runtimes.Antigravity, Model: "gemini-x", Enabled: false},
	}}
}

// TestChooseAgent: the (agent, node) pairs of every enabled agent compete on load score, two
// agents of the same runtime are told apart, stay keeps the current agent on its node, and a stay
// whose pair is gone (node offline) moves to the best other pair.
func TestChooseAgent(t *testing.T) {
	pair := func(agent, rt, id string, used float64) nodeState {
		s := roomy(id, used)
		s.agent, s.rt = agent, rt
		return s
	}
	offline := func(agent, rt, id string) nodeState { return nodeState{id: id, agent: agent, rt: rt} }
	cases := []struct {
		name    string
		current nodeState
		cands   []nodeState
		stay    bool
		want    nodeState
	}{
		{"the less used Claude agent", nodeState{},
			[]nodeState{pair("claude", "claude", "n1", 70), pair("fast", "claude", "n2", 20), pair("codex", "codex", "n1", 50)}, false,
			nodeState{id: "n2", agent: "fast", rt: "claude"}},
		{"stay keeps the agent and its node", nodeState{id: "n1", agent: "claude", rt: "claude"},
			[]nodeState{pair("claude", "claude", "n1", 70), pair("fast", "claude", "n2", 20)}, true,
			nodeState{id: "n1", agent: "claude", rt: "claude"}},
		{"two agents on one node: the current one is not confused with the other", nodeState{id: "n1", agent: "fast", rt: "claude"},
			[]nodeState{pair("claude", "claude", "n1", 30), pair("fast", "claude", "n1", 30)}, true,
			nodeState{id: "n1", agent: "fast", rt: "claude"}},
		{"stay on an offline node moves to another agent", nodeState{id: "n1", agent: "claude", rt: "claude"},
			[]nodeState{offline("claude", "claude", "n1"), pair("codex", "codex", "n2", 60)}, true,
			nodeState{id: "n2", agent: "codex", rt: "codex"}},
		{"an agent whose runtime is not ready there is skipped", nodeState{},
			[]nodeState{{id: "n1", agent: "claude", rt: "claude", online: true, gated: true, free: 1 << 20}, pair("codex", "codex", "n1", 90)}, false,
			nodeState{id: "n1", agent: "codex", rt: "codex"}},
	}
	for _, c := range cases {
		if got := chooseNode(c.current, c.cands, c.stay); !got.same(c.want) {
			t.Errorf("%s: got %s/%s, want %s/%s", c.name, got.agent, got.id, c.want.agent, c.want.id)
		}
	}
}

// TestEmployeeAgents: disabled agents never run; a copy from before agents runs the employee's
// runtime; onAgent keeps a /model pick only on the same runtime.
func TestEmployeeAgents(t *testing.T) {
	e := emp("member", "dev", agentSpec())
	var ids []string
	for _, a := range e.Agents() {
		ids = append(ids, a.ID)
	}
	if len(ids) != 3 || ids[2] != "codex" {
		t.Fatalf("enabled agents %v", ids)
	}
	if got := agentRuntimes(e.Agents()); len(got) != 2 || got[0] != runtimes.Claude || got[1] != runtimes.Codex {
		t.Fatalf("runtimes %v", got)
	}
	old := emp("member", "dev", store.Role{Model: "gpt-old"})
	old.Runtime = runtimes.Codex
	if a := old.Agents(); len(a) != 1 || a[0].Runtime != runtimes.Codex || a[0].Model != "gpt-old" {
		t.Fatalf("legacy copy %+v", a)
	}

	e.Model = "claude-picked"
	if as := onAgent(e, e.Agents()[1]); as.Model != "claude-picked" || as.AgentID != "fast" {
		t.Fatalf("same runtime: %+v", as)
	}
	if as := onAgent(e, e.Agents()[2]); as.Model != "" || as.Runtime != runtimes.Codex || as.AgentID != "codex" {
		t.Fatalf("other runtime keeps a Claude /model pick: %q", as.Model)
	}
}

// TestModelByAgent: the role step of Model is the employee's agent's model (by agent_id, else
// the first enabled agent of its runtime); the project override only reaches its own runtime.
func TestModelByAgent(t *testing.T) {
	on := func(agent, rt, picked string) string {
		e := emp("member", "dev", agentSpec())
		e.AgentID, e.Runtime, e.Model = agent, rt, picked
		return core.Model(e, store.Project{ThreadCodexModel: "gpt-project"})
	}
	cases := []struct{ name, got, want string }{
		{"agent claude", on("claude", runtimes.Claude, ""), "opus"},
		{"agent fast", on("fast", runtimes.Claude, ""), "sonnet"},
		{"unknown id: first Claude agent", on("gone", runtimes.Claude, ""), "opus"},
		{"codex: the project override", on("codex", runtimes.Codex, ""), "gpt-project"},
		{"/model first", on("fast", runtimes.Claude, "picked"), "picked"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s: %q, want %q", c.name, c.got, c.want)
		}
	}
	e := emp("member", "dev", agentSpec())
	e.AgentID, e.Runtime = "fast", runtimes.Claude
	if got := core.Model(e, store.Project{ThreadModel: "claude-project"}); got != "claude-project" {
		t.Errorf("thread_model on a Claude agent: %q", got)
	}
}
