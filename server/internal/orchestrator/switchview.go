package orchestrator

import (
	"context"
	"errors"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// AgentRef is a role agent as the model menu shows it.
type AgentRef struct {
	ID      string `json:"id"`
	Runtime string `json:"runtime"`
	Model   string `json:"model" doc:"The agent's configured model ('' = the built-in default)"`
}

// SwitchPendingView is a switch to another runtime that has not taken yet.
type SwitchPendingView struct {
	Agent   string    `json:"agent"`
	Runtime string    `json:"runtime"`
	Model   string    `json:"model" doc:"The model picked ('' = the agent's)"`
	Since   time.Time `json:"since"`
	Stage   string    `json:"stage" enum:"turn,transcript" doc:"What it waits for: turn (the running turn's end) or transcript (the old session's record, read for the handoff)"`
}

// AgentChoiceView is one agent of the lead or coordinator role the menu offers.
type AgentChoiceView struct {
	ID      string `json:"id"`
	Runtime string `json:"runtime"`
	Model   string `json:"model"`
	Enabled bool   `json:"enabled" doc:"Enabled in the role (a disabled agent may still be switched to)"`
	Ready   bool   `json:"ready" doc:"An online candidate node has the runtime logged in"`
	Reason  string `json:"reason" doc:"Why it is not ready ('' when it is)"`
}

// LeadModel is what GET /api/conversations/{cid}/model adds for a lead or coordinator (#143).
type LeadModel struct {
	Agent         AgentRef           `json:"agent" doc:"The agent the employee runs on, or opens its next session on (the old one only while switch_pending)"`
	Pinned        bool               `json:"pinned" doc:"On a chosen agent (the coordinator always: the project's; a lead: switched in its thread or given the project's lead_pick), else its role's agents by load"`
	Effort        string             `json:"effort" doc:"The effort it runs with ('' = the runtime's default)"`
	Source        string             `json:"source" enum:"project,thread,auto" doc:"Where the choice comes from: project (the coordinator: the project's coordinator_pick), thread (a lead with its own choice), auto (a lead on its role's enabled agents by load)"`
	SwitchPending *SwitchPendingView `json:"switch_pending" doc:"A switch to another runtime waiting for the running turn or for the old transcript (null: none)"`
	Choices       []AgentChoiceView  `json:"choices" doc:"The role's agents, disabled ones included"`
	Override      string             `json:"override" doc:"The model the switch picked ('' = the agent's or not switched)"`
}

// Running is the runtime and model the employee runs, or opens its next session with.
type Running struct{ Runtime, Model string }

// LeadModelOf computes LeadModel for the employee of a conversation, and what it runs: while a
// switch to another runtime waits for the running session (its turn, or its transcript), the old
// session's (the switch's target is in SwitchPending); with no session to wait for, the switch's.
func (o *Orchestrator) LeadModelOf(ctx context.Context, e core.Employee, p store.Project) (LeadModel, Running, error) {
	q := o.core.Pool // a read: no transaction
	s, err := core.LiveSession(ctx, q, e.ID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return LeadModel{}, Running{}, err
	}
	pin := e.PinAgent
	waits := e.SwitchPending() && ((err == nil && s.NodeID != nil) || pin.Transcript != nil)
	run := running(e, waits)
	cur := currentAgent(run)
	out := LeadModel{Agent: AgentRef{ID: cur.ID, Runtime: cur.Runtime, Model: cur.Model}, Pinned: pin != nil,
		Effort: shownEffort(run, p), Source: modelSource(e), Choices: []AgentChoiceView{}}
	ran := Running{Runtime: run.Runtime, Model: core.Model(run, p)}
	switch {
	case waits:
		out.SwitchPending = &SwitchPendingView{Agent: pin.ID, Runtime: pin.Runtime, Model: e.Model, Since: pin.Since, Stage: "turn"}
		if pin.Transcript != nil {
			out.SwitchPending.Stage = "transcript"
		}
		if pin.From != nil {
			ran.Model = pin.From.Model
		}
	case out.Pinned:
		out.Override = e.Model
	}
	out.Choices, err = o.agentChoices(ctx, q, e, p)
	return out, ran, err
}

// running is the employee as its sessions run: a switch to another runtime that waits for no
// session (none runs, no transcript is read) counts as taken.
func running(e core.Employee, waits bool) core.Employee {
	if !e.SwitchPending() || waits {
		return e
	}
	return onAgent(e, e.PinAgent.Pinned(e.Spec))
}

// modelSource is LeadModel.Source.
func modelSource(e core.Employee) string {
	switch {
	case e.Tier == "coordinator":
		return "project"
	case e.PinAgent != nil:
		return "thread"
	}
	return "auto"
}

// agentChoices lists the role's agents with whether a node could run each now.
func (o *Orchestrator) agentChoices(ctx context.Context, tx core.DB, e core.Employee, p store.Project) ([]AgentChoiceView, error) {
	nodes, err := o.store.On(tx).ListNodes(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	reports, err := o.store.On(tx).NodeRuntimes(ctx, nodeIDs(nodes))
	if err != nil {
		return nil, err
	}
	limits, err := o.quotaLimits(ctx, tx, p.UserID)
	if err != nil {
		return nil, err
	}
	out := []AgentChoiceView{}
	for _, a := range e.Spec.AgentList() {
		as := e
		as.PinAgent = &core.AgentPin{RoleAgent: a} // the agent alone, enabled or not
		as = onAgent(as, a)
		states := o.nodeStates(ctx, tx, core.NodeCandidates(as, nodes), a.ID, a.Runtime, pickModel(as, p), reports, limits)
		v := AgentChoiceView{ID: a.ID, Runtime: a.Runtime, Model: a.Model, Enabled: a.Enabled}
		for _, s := range states {
			v.Ready = v.Ready || s.usable
		}
		if !v.Ready {
			v.Reason = runtimeHoldReason(a.Runtime, states)
		}
		out = append(out, v)
	}
	return out, nil
}

// InheritedModel is what the employee would run without the user's pick: a lead or coordinator on
// its role's default (first enabled) agent without a switch, anyone else without its /model.
func InheritedModel(e core.Employee, p store.Project) string {
	e.Model = ""
	if core.LeadTier(e.Tier) && !e.Spec.Solo {
		e.PinAgent = nil
		if a, err := choiceAgent(e, ""); err == nil {
			e.Runtime, e.AgentID = a.Runtime, a.ID
		}
	}
	return core.Model(e, p)
}
