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
	Model   string `json:"model" doc:"The agent's configured model ('' = the project setting, then the built-in default)"`
}

// SwitchPendingView is a switch to another runtime that has not taken yet.
type SwitchPendingView struct {
	Agent   string    `json:"agent"`
	Runtime string    `json:"runtime"`
	Model   string    `json:"model" doc:"The model picked ('' = the agent's)"`
	Since   time.Time `json:"since"`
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
	Agent         AgentRef           `json:"agent" doc:"The agent the employee runs on (the old one while a switch waits)"`
	Pinned        bool               `json:"pinned" doc:"Switched by the user for its current session (else its role's default)"`
	SwitchPending *SwitchPendingView `json:"switch_pending" doc:"A switch to another runtime waiting for the running turn or for the old transcript (null: none)"`
	Choices       []AgentChoiceView  `json:"choices" doc:"The role's agents, disabled ones included"`
	Override      string             `json:"override" doc:"The model the switch picked ('' = the agent's or not switched)"`
}

// RunningModel is the model the employee's session runs: while a switch to another runtime waits,
// the old session's (the switch's target is in LeadModel.SwitchPending).
func RunningModel(e core.Employee, p store.Project) string {
	if e.SwitchPending() && e.PinAgent.From != nil {
		return e.PinAgent.From.Model
	}
	return core.Model(e, p)
}

// LeadModelOf computes LeadModel for the employee of a conversation.
func (o *Orchestrator) LeadModelOf(ctx context.Context, e core.Employee, p store.Project) (LeadModel, error) {
	cur := currentAgent(e)
	out := LeadModel{Agent: AgentRef{ID: cur.ID, Runtime: cur.Runtime, Model: cur.Model}, Pinned: e.PinAgent != nil,
		Choices: []AgentChoiceView{}}
	if out.Pinned && !e.SwitchPending() {
		out.Override = e.Model
	}
	q := o.core.Pool // a read: no transaction
	s, err := core.LiveSession(ctx, q, e.ID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return out, err
	}
	live := err == nil && s.NodeID != nil
	if pin := e.PinAgent; e.SwitchPending() && (live || pin.Transcript != nil) {
		out.SwitchPending = &SwitchPendingView{Agent: pin.ID, Runtime: pin.Runtime, Model: e.Model, Since: pin.Since}
	}
	out.Choices, err = o.agentChoices(ctx, q, e, p)
	return out, err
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
