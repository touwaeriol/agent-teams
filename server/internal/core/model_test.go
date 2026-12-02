package core

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Every registered runtime has its project thread model override (and nothing else does).
func TestThreadModelsCoverRegistry(t *testing.T) {
	for _, id := range runtimes.IDs() {
		if threadModels[id] == nil {
			t.Errorf("threadModels has no entry for %s", id)
		}
	}
	if len(threadModels) != len(runtimes.IDs()) {
		t.Error("an entry names a runtime the registry does not have")
	}
}

// An unknown runtime takes the default runtime's project override instead of panicking.
func TestProjectModelUnknownRuntime(t *testing.T) {
	e := Employee{Tier: "member", Runtime: "gemini"}
	if got := projectModel(e, store.Project{ThreadModel: "m", ThreadCodexModel: "c"}); got != "m" {
		t.Fatalf("projectModel(unknown) = %q", got)
	}
}

// TestTaskModel: a task's model comes first for a member while the task runs, only on a runtime
// that can run it; without a task binding the usual order applies again (nothing is written to the
// member's /model, #93). A lead has no task model.
func TestTaskModel(t *testing.T) {
	spec := store.Role{Agents: []store.RoleAgent{{ID: "claude", Runtime: runtimes.Claude, Model: "opus", Enabled: true},
		{ID: "codex", Runtime: runtimes.Codex, Model: "gpt-role", Enabled: true}}}
	e := Employee{Tier: "member", Runtime: runtimes.Claude, AgentID: "claude", Model: "picked", Spec: spec}
	p := store.Project{ThreadModel: "claude-project"}
	cases := []struct {
		name string
		bind TaskBinding
		want string
	}{
		{"the task's model first", TaskBinding{Model: "claude-sonnet-5-5"}, "claude-sonnet-5-5"},
		{"with an agent too", TaskBinding{Agent: "claude", Model: "claude-haiku-5-5"}, "claude-haiku-5-5"},
		{"a Codex model on a Claude session is skipped", TaskBinding{Model: "gpt-5.5"}, "picked"},
		{"agent only: the usual order", TaskBinding{Agent: "claude"}, "picked"},
		{"after the task: the usual order", TaskBinding{}, "picked"},
	}
	for _, c := range cases {
		b := e
		b.Bound = c.bind
		if got := Model(b, p); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	lead := Employee{Tier: "lead", Runtime: runtimes.Claude, Spec: spec, Bound: TaskBinding{Model: "claude-sonnet-5-5"}}
	if got := Model(lead, p); got != "claude-project" {
		t.Errorf("a lead has no task model: %q", got)
	}
}

// TestBoundAgentsOfEmployee: Agents narrows to what the task binds.
func TestBoundAgentsOfEmployee(t *testing.T) {
	spec := store.Role{Agents: []store.RoleAgent{{ID: "claude", Runtime: runtimes.Claude, Enabled: true},
		{ID: "codex-2", Runtime: runtimes.Codex, Enabled: true}}}
	e := Employee{Tier: "member", Runtime: runtimes.Claude, Spec: spec}
	if len(e.Agents()) != 2 {
		t.Fatalf("unbound %v", e.Agents())
	}
	e.Bound = TaskBinding{Agent: "codex"}
	if a := e.Agents(); len(a) != 1 || a[0].ID != "codex-2" {
		t.Fatalf("bound codex %v", a)
	}
}
