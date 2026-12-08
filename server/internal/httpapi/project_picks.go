package httpapi

import (
	"context"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/roles"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// PickInput is an agent pick a create or an update sends (store.AgentPick; omitted fields are ”).
type PickInput struct {
	Agent  string `json:"agent,omitempty" maxLength:"32" doc:"An agent of the role (its id, or a runtime: its first agent), disabled ones included; '' (leads only) = auto, the role's enabled agents by load"`
	Model  string `json:"model,omitempty" maxLength:"100" doc:"'' = the agent's model, then the built-in default; must be empty with an auto agent"`
	Effort string `json:"effort,omitempty" maxLength:"16" doc:"'' = the role's effort; low | medium | high | xhigh | max"`
}

func (p *PickInput) pick() *store.AgentPick {
	if p == nil {
		return nil
	}
	return &store.AgentPick{Agent: p.Agent, Model: p.Model, Effort: p.Effort}
}

// pickFields are the agent choices (#151) a project create or update asks for: the picks, and
// the fields of older clients mapped onto them (legacyPicks).
type pickFields struct {
	Coordinator, Lead *store.AgentPick
	// CoordinatorAgent is POST's coordinator_agent ('' = unchanged).
	CoordinatorAgent                                              string
	CoordinatorModel, ThreadModel, ThreadCodexModel, ThreadEffort *string
}

// coordinatorSet / leadSet: the request touches that pick (only those are checked: a pick left
// alone stays as it is, even one its role no longer takes).
func (f pickFields) coordinatorSet() bool {
	return f.Coordinator != nil || f.CoordinatorAgent != "" || f.CoordinatorModel != nil
}

func (f pickFields) leadSet() bool {
	return f.Lead != nil || f.ThreadModel != nil || f.ThreadCodexModel != nil || f.ThreadEffort != nil
}

// projectPicks is the project's coordinator and lead picks after f (cur: the current ones; a new
// project's coordinator starts on its role's first enabled agent), the ones f touches (all on
// create) checked against the user's coordinator and lead roles (roles.CheckPick).
func (s *Server) projectPicks(ctx context.Context, userID string, cur store.Project, f pickFields) (store.AgentPick, store.AgentPick, error) {
	coord, lead := cur.CoordinatorPick, cur.LeadPick
	create := cur.ID == ""
	coordSet, leadSet := create || f.coordinatorSet(), create || f.leadSet()
	if !coordSet && !leadSet {
		return coord, lead, nil
	}
	list, err := s.store.Roles(ctx, userID)
	if err != nil {
		return coord, lead, err
	}
	coordRole, leadRole := roles.TierRole(list, roles.Coordinator), roles.TierRole(list, roles.Lead)
	if _, ok := coordRole.AgentByRef(coord.Agent); !ok && coordSet {
		coord.Agent = firstAgent(coordRole) // new, or a pick its role lost: the role's default
	}
	coord, lead = legacyPicks(coordRole, leadRole, coord, lead, f)
	if f.Coordinator != nil {
		agent := coord.Agent
		coord = *f.Coordinator
		if coord.Agent == "" && create {
			coord.Agent = agent // a new project: the role's first enabled agent
		}
	}
	if f.Lead != nil {
		lead = *f.Lead
	}
	var bad *roles.PickProblem
	if coordSet {
		if coord, bad = roles.CheckPick(coordRole, coord, false); bad != nil {
			return coord, lead, pickInvalid("coordinator_pick", bad)
		}
	}
	if leadSet {
		if lead, bad = roles.CheckPick(leadRole, lead, true); bad != nil {
			return coord, lead, pickInvalid("lead_pick", bad)
		}
	}
	return coord, lead, nil
}

func pickInvalid(field string, p *roles.PickProblem) error {
	return invalidField(field+"."+p.Field, p.Message)
}

// firstAgent is the role's first enabled agent (its first agent when all are off).
func firstAgent(r store.Role) string {
	if on := r.EnabledAgents(); len(on) > 0 {
		return on[0].ID
	}
	if all := r.AgentList(); len(all) > 0 {
		return all[0].ID
	}
	return ""
}

// legacyPicks maps the fields of older clients: coordinator_agent and coordinator_model onto the
// coordinator's pick (a model its agent's runtime cannot run moves it to the first agent that
// can, as migration 00940 did); thread_model / thread_codex_model onto the lead's (the lead
// role's first enabled agent of that runtime; ” puts a lead pick of that runtime back on auto;
// Claude wins when both are set) and thread_effort onto its effort.
func legacyPicks(coordRole, leadRole store.Role, coord, lead store.AgentPick, f pickFields) (store.AgentPick, store.AgentPick) {
	if f.CoordinatorAgent != "" {
		coord.Agent = strings.TrimSpace(f.CoordinatorAgent)
	}
	if f.CoordinatorModel != nil {
		coord.Model = strings.TrimSpace(*f.CoordinatorModel)
		coord.Agent = agentRunning(coordRole, coord.Agent, coord.Model)
	}
	for _, m := range []struct {
		runtime string
		model   *string
	}{{runtimes.Codex, f.ThreadCodexModel}, {runtimes.Claude, f.ThreadModel}} {
		if m.model == nil {
			continue
		}
		v := strings.TrimSpace(*m.model)
		a, ok := leadRole.AgentByRef(lead.Agent)
		if !ok {
			lead.Agent, lead.Model = "", "" // a pick its role lost runs auto anyway
		}
		switch {
		case v == "" && ok && runtimes.Of(a.Runtime).ID == m.runtime:
			lead.Agent, lead.Model = "", ""
		case v != "" && roles.FirstAgentOf(leadRole, m.runtime) != "":
			lead.Agent, lead.Model = roles.FirstAgentOf(leadRole, m.runtime), v
		}
	}
	if _, ok := leadRole.AgentByRef(lead.Agent); !ok && f.ThreadEffort != nil {
		lead.Agent, lead.Model = "", ""
	}
	if f.ThreadEffort != nil {
		lead.Effort = *f.ThreadEffort
	}
	return coord, lead
}

// agentRunning is ref when its agent runs model, else the role's first enabled agent that does.
func agentRunning(r store.Role, ref, model string) string {
	if a, ok := r.AgentByRef(ref); !ok || runtimes.Of(a.Runtime).Runs(model) {
		return ref
	}
	for _, a := range r.EnabledAgents() {
		if runtimes.Of(a.Runtime).Runs(model) {
			return a.ID
		}
	}
	return ref
}
