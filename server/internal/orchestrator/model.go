package orchestrator

import (
	"context"
	"errors"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// ModelApplied is what /model did to one employee.
type ModelApplied struct {
	Employee string `json:"employee"`
	Model    string `json:"model" doc:"What the employee runs from now on"`
	Live     bool   `json:"live" doc:"Sent to the employee's running session (from its next turn); false: the next session opens with it"`
}

// ModelChange is PUT /api/conversations/{cid}/model.
type ModelChange struct {
	UserID, ConvID string
	// Model is the id to use; "" goes back to what the employee would run without it (for the
	// lead or coordinator: the agent's model).
	Model string
	// WholeThread (thread conversations, scope thread): the thread's members with the lead's
	// runtime. Without it the change is the lead's (or the coordinator's) own: a switch (#143).
	WholeThread bool
	// Agent is the role agent of the switch (an agent id or a runtime, switch.go); "" keeps the
	// agent the employee runs on.
	Agent string
	// Effort is the switch's effort (nil keeps the current one, "" = the role's).
	Effort *string
	// Reset puts a lead back on the project's lead_pick (auto: no pin); refused for the coordinator.
	Reset bool
	// Now: a switch to another runtime interrupts the running turn instead of waiting for its end.
	Now bool
}

// Errors of SetConversationModel.
var (
	ErrNoThreadScope = msg.Err("统筹对话没有讨论串成员可以统一切换")
	ErrSoloSwitch    = msg.Err("普通会话请用输入框上方的模型菜单切换")
)

// ModelResult lists the employees changed and the ones left alone.
type ModelResult struct {
	Applied []ModelApplied `json:"applied"`
	Skipped []string       `json:"skipped" doc:"Employees that keep their model: the lead (scope thread) and members of another runtime"`
	Switch  *ModelSwitch   `json:"switch,omitempty" doc:"Scope lead: what the switch of the lead or coordinator did"`
}

// ModelSwitch is what a switch of the lead or coordinator did (#143).
type ModelSwitch struct {
	FromRuntime string `json:"from_runtime"`
	ToRuntime   string `json:"to_runtime"`
	How         string `json:"how" enum:"live,handoff,after_turn,next_open" doc:"live: the running session switched (set_mode); handoff: a new session on the new runtime takes over now (old transcript carried over); after_turn: that happens when the running turn ends; next_open: no session runs, the next one opens with it"`
}

// SetConversationModel changes a model in a conversation: scope thread switches every member
// (tier member) of the thread with the lead's runtime; otherwise the conversation's own employee
// (the lead, or the coordinator) switches to an agent of its role and a model (switchLead).
// Running sessions switch from their next turn (session.set_mode; Claude: Query.setModel, Codex:
// the next turn's model).
func (o *Orchestrator) SetConversationModel(ctx context.Context, in ModelChange) (ModelResult, error) {
	out := ModelResult{Applied: []ModelApplied{}, Skipped: []string{}}
	var lead core.Employee
	err := o.core.InTx(ctx, func(tx *core.Tx) error {
		c, err := core.ConversationOfUser(ctx, tx, in.UserID, in.ConvID)
		if err != nil {
			return err
		}
		if c.Kind == "coordinator" && in.WholeThread {
			return ErrNoThreadScope
		}
		if lead, err = o.targetOf(ctx, tx, c); err != nil {
			return err
		}
		p, err := o.project(ctx, tx, lead.ProjectID)
		if err != nil {
			return err
		}
		if in.WholeThread {
			return o.setThreadModel(ctx, tx, c.ID, lead, p, in.Model, &out)
		}
		return o.switchLead(ctx, tx, lead, p, in, &out)
	})
	return out, err
}

func (o *Orchestrator) setThreadModel(ctx context.Context, tx *core.Tx, threadID string, lead core.Employee, p store.Project, model string, out *ModelResult) error {
	all, err := core.ThreadParticipants(ctx, tx, threadID)
	if err != nil {
		return err
	}
	for _, e := range all {
		if core.LeadTier(e.Tier) || e.Runtime != lead.Runtime {
			out.Skipped = append(out.Skipped, e.Name)
			continue
		}
		if err := tx.Gorm(ctx).Table("at_employees").Where("id = ?", e.ID).Update("model", model).Error; err != nil {
			return err
		}
		e.Model = model
		a, err := o.ApplyModel(ctx, tx, e, p)
		if err != nil {
			return err
		}
		out.Applied = append(out.Applied, a)
	}
	return nil
}

// ApplyEmployeeModel is ApplyModel with the employee's project (its model includes the binding of
// its task, e.Bound).
func (o *Orchestrator) ApplyEmployeeModel(ctx context.Context, tx *core.Tx, e core.Employee) (ModelApplied, error) {
	p, err := o.project(ctx, tx, e.ProjectID)
	if err != nil {
		return ModelApplied{Employee: e.Name}, err
	}
	return o.ApplyModel(ctx, tx, e, p)
}

// ApplyModel sends the employee's model to its session on a node, if it has one.
//
// m is ” only for a Codex employee with nothing set at any level (DefaultCodexModel). Nothing is
// sent then (Live false): a set_mode with an empty model would be ignored by the node anyway, and
// the running Codex session keeps what it runs; the next session opens without a model, on the
// Codex CLI's own default. Nothing is sent either while a switch to another runtime waits
// (SwitchPending): the running session is the old runtime's.
func (o *Orchestrator) ApplyModel(ctx context.Context, tx *core.Tx, e core.Employee, p store.Project) (ModelApplied, error) {
	m := core.Model(e, p)
	out := ModelApplied{Employee: e.Name, Model: m}
	if m == "" || e.SwitchPending() {
		return out, nil
	}
	s, err := core.LiveSession(ctx, tx, e.ID)
	if errors.Is(err, core.ErrNotFound) || (err == nil && s.NodeID == nil) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	_, err = o.gw.Enqueue(ctx, tx, *s.NodeID, nodegw.Command{Type: protocol.TypeSessionSetMode,
		Body: protocol.SessionSetMode{SessionID: protocol.SessionID(s.ID), Model: &m}, SessionID: s.ID, OpenGen: s.OpenGen})
	out.Live = err == nil
	return out, err
}
