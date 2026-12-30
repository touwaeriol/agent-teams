package orchapi

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/httpapi"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// MemberModel is one employee of a thread and the model it runs.
type MemberModel struct {
	Name     string `json:"name"`
	Tier     string `json:"tier"`
	Runtime  string `json:"runtime"`
	Model    string `json:"model"`
	Override string `json:"override" doc:"Picked with /model ('' = project or role setting; for the lead: the model of its switch, see the conversation's override)"`
}

// ConversationModel is GET /api/conversations/{cid}/model: what /model shows. The lead or
// coordinator switches to an agent of its role and a model (#143, LeadModel: agent, pinned,
// switch_pending, choices, override).
type ConversationModel struct {
	Scope     string        `json:"scope" enum:"coordinator,thread"`
	Employee  string        `json:"employee"`
	Runtime   string        `json:"runtime"`
	Model     string        `json:"model" doc:"What the employee runs (or opens its next session with): its switch or pick, else its role's, else the built-in default; while a switch to another runtime waits for the running session, the old session's"`
	Inherited string        `json:"inherited" doc:"What the employee would run without the user's pick: the lead or coordinator on its role's default agent without a switch"`
	Session   string        `json:"session" doc:"The model the live session reported for its last turn ('' = no live session or no turn yet)"`
	Live      bool          `json:"live" doc:"A session is open on a node: a change takes effect from its next turn"`
	Members   []MemberModel `json:"members" doc:"Thread: every employee of the thread (lead first)"`
	orchestrator.LeadModel
}

type conversationModelOutput struct{ Body ConversationModel }

type setModelInput struct {
	CID  string `path:"cid" maxLength:"64"`
	Body struct {
		Model  string  `json:"model" maxLength:"100" doc:"Model id; '' goes back to the project / role setting (lead scope: the agent's model)"`
		Scope  string  `json:"scope,omitempty" enum:"lead,thread" default:"lead" doc:"thread: every member of the thread with the lead's runtime (the lead keeps its model; refused in the coordinator conversation). lead: the conversation's lead or coordinator switches (its current session only) to agent and model; a session (普通会话) is refused (409 model_fixed)"`
		Agent  string  `json:"agent,omitempty" maxLength:"32" doc:"Lead scope: an agent of the lead / coordinator role (its id, or a runtime: its first agent), disabled ones included; omitted = the agent it runs on. Not in the role: 422 agent_not_in_role"`
		Effort *string `json:"effort,omitempty" enum:"low,medium,high,xhigh,max," doc:"Lead scope: the effort ('' = the role's); omitted keeps the current one"`
		Reset  bool    `json:"reset,omitempty" doc:"Lead scope: a lead goes back to the project's lead_pick (auto: its role's enabled agents by load); agent, model and effort are ignored. The coordinator always runs a chosen agent: 422 coordinator_reset"`
		When   string  `json:"when,omitempty" enum:"after_turn,now" default:"after_turn" doc:"Lead scope, another runtime: after_turn waits for the running turn to end, now interrupts it"`
	}
}

// ModelSwitchResult is PUT /api/conversations/{cid}/model: what the switch did and the model view
// right after it (GET's), so the box shows a handoff from the answer on instead of guessing.
type ModelSwitchResult struct {
	orchestrator.ModelResult
	State ConversationModel `json:"state" doc:"GET /api/conversations/{cid}/model after the change (a cross-runtime switch still reading the old record: switch_pending with stage transcript)"`
}

type setModelOutput struct{ Body ModelSwitchResult }

func (a *API) registerModel(api huma.API) {
	t := "conversations"
	huma.Register(api, op("conversation-model", "GET", "/api/conversations/{cid}/model", t,
		summary("The model of the conversation's employee (and of the thread's employees)")), a.getModel)
	huma.Register(api, op("set-conversation-model", "PUT", "/api/conversations/{cid}/model", t,
		summary("Switch the lead or coordinator to an agent of its role and a model (scope lead, kept until the next switch; the coordinator's is the project's coordinator_pick), or the thread's members' model (scope thread). Same runtime: the running session switches; another runtime: a new session takes over with the old transcript; no session: the next one opens with it")), a.setModel)
}

func (a *API) getModel(ctx context.Context, in *cidInput) (*conversationModelOutput, error) {
	out, err := a.modelView(ctx, in.CID)
	if err != nil {
		return nil, err
	}
	return &conversationModelOutput{Body: out}, nil
}

// modelView is the conversation's model view (GET /model).
func (a *API) modelView(ctx context.Context, cid string) (ConversationModel, error) {
	u, c, e, err := a.conversationEmployee(ctx, cid)
	if err != nil {
		return ConversationModel{}, err
	}
	p, err := a.e.Store.ProjectOf(ctx, u.ID, e.ProjectID)
	if err != nil {
		return ConversationModel{}, err
	}
	q := a.e.Core.Pool
	out := ConversationModel{Scope: "thread", Employee: e.Name, Runtime: e.Runtime, Members: []MemberModel{}}
	out.Inherited = orchestrator.InheritedModel(e, p)
	lm, run, err := a.e.Orch.LeadModelOf(ctx, e, p)
	if err != nil {
		return ConversationModel{}, err
	}
	out.LeadModel, out.Runtime, out.Model = lm, run.Runtime, run.Model
	if s, err := core.LiveSession(ctx, q, e.ID); err == nil && s.NodeID != nil {
		out.Live = true
		if usage, err := sessionUsage(ctx, q, e.ID); err == nil && usage != nil {
			out.Session = usage.Model
		}
	}
	if c.Kind == "coordinator" {
		out.Scope = "coordinator"
		return out, nil
	}
	out.Members, err = a.memberModels(ctx, c.ID, p)
	return out, err
}

func (a *API) memberModels(ctx context.Context, threadID string, p store.Project) ([]MemberModel, error) {
	q := a.e.Core.Pool
	list, err := core.ThreadParticipants(ctx, q, threadID)
	if err != nil {
		return nil, err
	}
	out := make([]MemberModel, 0, len(list))
	for _, e := range list {
		out = append(out, MemberModel{Name: e.Name, Tier: e.Tier, Runtime: e.Runtime, Override: e.Model,
			Model: core.Model(e, p)})
	}
	return out, nil
}

func (a *API) setModel(ctx context.Context, in *setModelInput) (*setModelOutput, error) {
	u, c, err := a.conversation(ctx, in.CID)
	if err != nil {
		return nil, err
	}
	if in.Body.Model != "" && !composer.ValidModel(in.Body.Model) {
		return nil, httpapi.Invalid("model", composer.ModelFormatProblem)
	}
	b := in.Body
	res, err := a.e.Orch.SetConversationModel(ctx, orchestrator.ModelChange{UserID: u.ID, ConvID: c.ID, Model: b.Model,
		WholeThread: b.Scope == "thread", Agent: b.Agent, Effort: b.Effort, Reset: b.Reset, Now: b.When == "now"})
	if err != nil {
		return nil, fail(err, "没有这个对话")
	}
	_ = a.e.Core.Pool.Gorm(ctx).Table("at_audit_log").Create(map[string]any{"user_id": u.ID, "actor": "user:" + u.ID,
		"action": "model_change", "target_type": "conversation", "target_id": c.ID,
		"detail": store.Param(map[string]any{"model": b.Model, "scope": b.Scope, "agent": b.Agent, "effort": b.Effort, "when": b.When, "reset": b.Reset,
			"applied": res.Applied, "switch": res.Switch})}).Error
	state, err := a.modelView(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	return &setModelOutput{Body: ModelSwitchResult{ModelResult: res, State: state}}, nil
}

// TransformSchema marks switch_pending nullable.
func (ConversationModel) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	return nullableRef(s, "switch_pending")
}

// nullableRef marks a property nullable: huma's nullable tag does not take an object ref.
func nullableRef(s *huma.Schema, name string) *huma.Schema {
	if p := s.Properties[name]; p != nil && p.Ref != "" {
		s.Properties[name] = &huma.Schema{Description: p.Description, OneOf: []*huma.Schema{{Ref: p.Ref}, {Type: "null"}}}
	}
	return s
}
