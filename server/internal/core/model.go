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
//	member:             task (e.Bound.Model) → /model (e.Model) → project (thread_model / thread_codex_model) → role (Spec.Model) → builtin
//	lead:               project (thread_model / thread_codex_model) → role (Spec.Model) → builtin
//	coordinator:        project (coordinator_model) → role (Spec.Model) → builtin
//	switched lead/coord: switched model (e.Model) → the pinned agent's model → project → builtin
//
// The coordinator and leads follow their role and the project (LeadTier) until the user switches
// them (a pin, #143): then the switch beats the project setting, its model (empty: the agent's)
// only once the switch took (SwitchPending: e.Model belongs to the new runtime). A session's
// employee (a lead with Spec.Solo) goes the member's way: the model its user switched to in the
// session (e.Model) comes first. A Codex employee never falls through to a Claude id: its
// built-in last resort is "", which leaves the choice to the Codex CLI.
func Model(e Employee, p store.Project) string {
	return firstNonEmpty(modelSteps(e, p)...)
}

// modelSteps is Model's fallback order, highest precedence first.
func modelSteps(e Employee, p store.Project) []string {
	if LeadTier(e.Tier) && !e.Spec.Solo && e.PinAgent != nil {
		return []string{
			pinModel(e),                     // 1. the model of the switch ('' = the pinned agent's)
			e.AgentModel(),                  // 2. the pinned agent's model
			runnable(e, projectModel(e, p)), // 3. the project override (coordinator_model only on a runtime that runs it)
			BuiltinModel(e.Runtime),         // 4. built in
		}
	}
	if LeadTier(e.Tier) && !e.Spec.Solo {
		return []string{
			projectModel(e, p),      // 1. the project override for the coordinator / the lead's runtime
			e.AgentModel(),          // 2. the model of the employee's role agent (its spec)
			BuiltinModel(e.Runtime), // 3. built in: the runtime's default
		}
	}
	return []string{
		taskModel(e),            // 1. the model its binding names (a run: spawn_agent model)
		e.Model,                 // 2. picked with /model, or in the session (at_employees.model)
		projectModel(e, p),      // 3. the project override for the employee's runtime
		e.AgentModel(),          // 4. the model of the employee's role agent (its spec)
		BuiltinModel(e.Runtime), // 5. built in: the runtime's default
	}
}

// pinModel is the model a switch picked, once it took (SwitchPending: it is the new runtime's).
func pinModel(e Employee) string {
	if e.SwitchPending() {
		return ""
	}
	return e.Model
}

// runnable is m when the employee's runtime can run it, else "".
func runnable(e Employee, m string) string {
	if m == "" || !runtimes.Of(e.Runtime).Runs(m) {
		return ""
	}
	return m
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
