package core

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// leadSpec is a lead role with a Claude agent first and a disabled Codex agent.
func leadSpec() store.Role {
	return store.Role{Tier: "lead", Agents: []store.RoleAgent{
		{ID: "claude", Runtime: runtimes.Claude, Model: "claude-role", NodeIDs: []string{"n1"}, Enabled: true},
		{ID: "codex", Runtime: runtimes.Codex, Model: "gpt-role", NodeIDs: []string{"n2"}, Enabled: false}}}
}

// TestPinnedModel (#143): a switched lead or coordinator runs the switch's model, else the pinned
// agent's; while a switch to another runtime waits, its model is skipped (it belongs to the new
// runtime). Without a pin a lead runs its role's model (#151: no project override).
func TestPinnedModel(t *testing.T) {
	p := store.Project{CoordinatorPick: store.AgentPick{Agent: "claude", Model: "claude-coord"}, LeadPick: store.AgentPick{Agent: "claude", Model: "claude-project"}}
	lead := Employee{Tier: "lead", Runtime: runtimes.Claude, AgentID: "claude", Spec: leadSpec()}
	if got := Model(lead, p); got != "claude-role" {
		t.Fatalf("unpinned lead %q", got)
	}
	pinned := lead
	pinned.PinAgent, pinned.Model = &AgentPin{RoleAgent: leadSpec().Agents[0], Session: "s1"}, "claude-picked"
	if got := Model(pinned, p); got != "claude-picked" {
		t.Fatalf("switch model first %q", got)
	}
	pinned.Model = ""
	if got := Model(pinned, p); got != "claude-role" {
		t.Fatalf("then the pinned agent's: %q", got)
	}
	waiting := lead
	waiting.PinAgent, waiting.Model = &AgentPin{RoleAgent: leadSpec().Agents[1]}, "gpt-picked"
	if !waiting.SwitchPending() || Model(waiting, p) == "gpt-picked" {
		t.Fatalf("a waiting switch keeps its model off the old runtime: pending %v model %q", waiting.SwitchPending(), Model(waiting, p))
	}
	waiting.Runtime, waiting.AgentID = runtimes.Codex, "codex"
	if waiting.SwitchPending() || Model(waiting, p) != "gpt-picked" {
		t.Fatalf("on the new runtime: %q", Model(waiting, p))
	}
	spec := leadSpec()
	spec.Agents[1].Model = ""
	coord := Employee{Tier: "coordinator", Runtime: runtimes.Codex, AgentID: "codex", Spec: spec,
		PinAgent: &AgentPin{RoleAgent: store.RoleAgent{ID: "codex", Runtime: runtimes.Codex}, Session: "s1"}}
	if got := Model(coord, p); got != "" {
		t.Fatalf("a pinned coordinator runs its pin, not a Claude project model: %q", got)
	}
	coord.Model = "gpt-5.5"
	if got := Model(coord, p); got != "gpt-5.5" {
		t.Fatalf("the switch beats the project setting: %q", got)
	}
}

// TestPinSpec: a pin narrows the agents to the pinned one, enabled even when the role disables it,
// with the role copy's current settings, else the snapshot when the role lost it; candidate nodes
// follow it.
func TestPinSpec(t *testing.T) {
	e := Employee{Tier: "lead", Runtime: runtimes.Codex, AgentID: "codex", Spec: leadSpec(),
		PinAgent: &AgentPin{RoleAgent: store.RoleAgent{ID: "codex", Runtime: runtimes.Codex, Model: "old"}}}
	agents := e.Agents()
	if len(agents) != 1 || agents[0].ID != "codex" || !agents[0].Enabled || agents[0].Model != "gpt-role" {
		t.Fatalf("pinned agents %+v", agents)
	}
	if a, ok := e.Agent(); !ok || a.ID != "codex" {
		t.Fatalf("agent %+v %v", a, ok)
	}
	nodes := []store.Node{{ID: "n1", Isolated: true, Isolation: "agent_user"}, {ID: "n2", Isolated: true, Isolation: "agent_user"}}
	if c := NodeCandidates(e, nodes); len(c) != 1 || c[0].ID != "n2" {
		t.Fatalf("candidates %+v", c)
	}
	e.Spec.Agents = e.Spec.Agents[:1] // the role lost the agent: the snapshot runs
	if a, _ := e.Agent(); a.Model != "old" {
		t.Fatalf("snapshot %+v", a)
	}
}
