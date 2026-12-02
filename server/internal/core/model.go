package core

// The model an employee's sessions run (orchestrator opens sessions with it; the member lists
// show it): a pure function of the employee row and its project.

import (
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Model is what the employee's sessions run: the first non-empty step of the fallback order
// below (modelSteps). The whole order lives there, one line per step:
//
//	member:      task (e.Bound.Model) → /model (e.Model) → project (thread_model / thread_codex_model) → role (Spec.Model) → builtin
//	lead:        project (thread_model / thread_codex_model) → role (Spec.Model) → builtin
//	coordinator: project (coordinator_model) → role (Spec.Model) → builtin
//
// The coordinator and leads have no /model (FixedModel): their model is set in their role or in
// the project. A session's employee (a lead with Spec.Solo) goes the member's way: the model its
// user switched to in the session (e.Model) comes first. A Codex employee never falls through to
// a Claude id: its built-in last resort is "", which leaves the choice to the Codex CLI.
func Model(e Employee, p store.Project) string {
	return firstNonEmpty(modelSteps(e, p)...)
}

// FixedModel reports whether the employee's tier cannot switch models with /model (coordinator,
// lead): their model comes from the project and the role only.
func FixedModel(tier string) bool { return tier == "coordinator" || tier == "lead" }

// modelSteps is Model's fallback order, highest precedence first.
func modelSteps(e Employee, p store.Project) []string {
	if FixedModel(e.Tier) && !e.Spec.Solo {
		return []string{
			projectModel(e, p),      // 1. the project override for the coordinator / the lead's runtime
			e.AgentModel(),          // 2. the model of the employee's role agent (its spec)
			BuiltinModel(e.Runtime), // 3. built in: the runtime's default
		}
	}
	return []string{
		taskModel(e),            // 1. the model its current task binds (assign_task model), only while that task runs
		e.Model,                 // 2. picked with /model, or in the session (at_employees.model)
		projectModel(e, p),      // 3. the project override for the employee's runtime
		e.AgentModel(),          // 4. the model of the employee's role agent (its spec)
		BuiltinModel(e.Runtime), // 5. built in: the runtime's default
	}
}

// taskModel is the model the current task binds, when the runtime the employee runs can run it.
func taskModel(e Employee) string {
	if e.Bound.Model == "" || !runtimes.Of(e.Runtime).Runs(e.Bound.Model) {
		return ""
	}
	return e.Bound.Model
}

// AgentModel is the model of the role agent the employee runs on (Agent): the one pickNode
// chose, else the first enabled agent of its runtime.
func (e Employee) AgentModel() string {
	a, _ := e.Agent()
	return a.Model
}

// projectModel is the project's model override for the employee: coordinator_model for the
// coordinator; by runtime for leads and members so an override only reaches roles of its own
// runtime: thread_codex_model for Codex (never thread_model, a Claude id), thread_model for
// Claude. "" falls through to the role's model.
func projectModel(e Employee, p store.Project) string {
	if e.Tier == "coordinator" {
		return p.CoordinatorModel
	}
	return threadModels[runtimes.Of(e.Runtime).ID](p)
}

// threadModels is the project's thread model override of each runtime (TestRuntimeOptionsCoverRegistry).
var threadModels = map[string]func(store.Project) string{
	runtimes.Claude: func(p store.Project) string { return p.ThreadModel },
	runtimes.Codex:  func(p store.Project) string { return p.ThreadCodexModel },
	// No project override for Antigravity yet: the role's model, else agy's own choice.
	runtimes.Antigravity: func(store.Project) string { return "" },
}

// BuiltinModel is the built-in last resort of a runtime (the registry's DefaultModel: Claude's
// default id, "" for Codex so its CLI picks).
func BuiltinModel(runtime string) string { return runtimes.Of(runtime).DefaultModel }

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
