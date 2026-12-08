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
//	member, run, session: task (e.Bound.Model) → /model (e.Model) → role (Spec.Model) → builtin
//	switched lead/coord:  switched model (e.Model) → the pinned agent's model → builtin
//	lead (auto):          role (Spec.Model) → builtin
//	coordinator:          project (coordinator_pick model, where it runs) → role → builtin
//
// The coordinator runs the project's coordinator_pick, which it holds as a pin (#151); a lead runs
// its pin (the user's switch, or the project's lead_pick when its thread opened), else its role.
// A switch's model (empty: the agent's) counts only once the switch took (SwitchPending: e.Model
// belongs to the new runtime). Members and runs take no project override. A Codex employee never
// falls through to a Claude id: its built-in last resort is "", which leaves the choice to the
// Codex CLI.
func Model(e Employee, p store.Project) string {
	return firstNonEmpty(modelSteps(e, p)...)
}

// modelSteps is Model's fallback order, highest precedence first.
func modelSteps(e Employee, p store.Project) []string {
	if LeadTier(e.Tier) && !e.Spec.Solo && e.PinAgent != nil {
		return []string{
			pinModel(e),             // 1. the model of the switch ('' = the pinned agent's)
			e.AgentModel(),          // 2. the pinned agent's model
			BuiltinModel(e.Runtime), // 3. built in
		}
	}
	if LeadTier(e.Tier) && !e.Spec.Solo {
		return []string{
			runnable(e, coordinatorModel(e, p)), // 1. a coordinator not pinned yet: the project's pick
			e.AgentModel(),                      // 2. the model of the employee's role agent (its spec)
			BuiltinModel(e.Runtime),             // 3. built in: the runtime's default
		}
	}
	return []string{
		taskModel(e),            // 1. the model its binding names (a run: spawn_agent model)
		e.Model,                 // 2. picked with /model, or in the session (at_employees.model)
		e.AgentModel(),          // 3. the model of the employee's role agent (its spec)
		BuiltinModel(e.Runtime), // 4. built in: the runtime's default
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

// coordinatorModel is the project's coordinator_pick model for the coordinator ("" for leads).
func coordinatorModel(e Employee, p store.Project) string {
	if e.Tier != "coordinator" {
		return ""
	}
	return p.CoordinatorPick.Model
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
