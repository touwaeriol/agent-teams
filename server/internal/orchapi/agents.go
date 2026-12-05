package orchapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/agentrun"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/httpapi"
)

// RunOps is the part of the run engine (agentrun.Engine) the sub-agent routes call; the rules
// (state checks, copying the lead) live there.
type RunOps interface {
	Get(ctx context.Context, q core.DB, t core.Thread, in protocol.GetAgentInput) (protocol.GetAgentResult, error)
	Message(ctx context.Context, tx *core.Tx, t core.Thread, handle string, by agentrun.Actor, text string, atts []core.AttachmentRef) (core.AgentRun, error)
	Cancel(ctx context.Context, tx *core.Tx, t core.Thread, handle string, by agentrun.Actor, reason string) (core.AgentRun, error)
}

// WithRuns sets the run engine (wired next to the engine's Runs).
func (a *API) WithRuns(r RunOps) *API {
	a.runs = r
	return a
}

// AgentRunView is one sub-agent run on the thread's panel (docs/v2/subagents.md §7).
type AgentRunView struct {
	ID          string                `json:"id"`
	Handle      string                `json:"handle"`
	Title       string                `json:"title"`
	DefKind     string                `json:"def_kind" enum:"employee,role"`
	DefName     string                `json:"def_name"`
	Runtime     string                `json:"runtime"`
	Model       string                `json:"model"`
	NodeID      *string               `json:"node_id"`
	NodeName    string                `json:"node_name"`
	Status      string                `json:"status" enum:"queued,starting,running,interrupted,completed,failed,cancelled,timed_out"`
	QueueReason string                `json:"queue_reason"`
	Group       string                `json:"group"`
	Branch      string                `json:"branch"`
	Merged      bool                  `json:"merged" doc:"merge_branch merged the run's branch into the thread branch"`
	ReadOnly    bool                  `json:"read_only"`
	Progress    string                `json:"progress"`
	SessionID   *string               `json:"session_id" doc:"Live output: GET /api/sessions/{sid}/stream"`
	TimeoutMin  int                   `json:"timeout_min"`
	TimeoutAt   *time.Time            `json:"timeout_at"`
	Attempts    int                   `json:"attempts"`
	ErrorKind   string                `json:"error_kind"`
	CreatedAt   time.Time             `json:"created_at"`
	StartedAt   *time.Time            `json:"started_at"`
	FinishedAt  *time.Time            `json:"finished_at"`
	Result      *protocol.AgentResult `json:"result,omitempty" doc:"Once final (or reported): summary, commits, checks"`
}

// AgentRunDetail is a run with its instruction, result and the tail of its output.
type AgentRunDetail struct {
	AgentRunView
	Instruction string         `json:"instruction"`
	Repos       []core.RunRepo `json:"repos"`
	Inputs      core.RunInputs `json:"inputs"`
	OutputTail  string         `json:"output_tail"`
}

// AgentRunList is GET /api/threads/{tid}/agents.
type AgentRunList struct {
	Items []AgentRunView `json:"items"`
}

func agentRunView(r core.AgentRun, f core.AgentRunFacts) AgentRunView {
	v := AgentRunView{ID: r.ID, Handle: r.Handle, Title: r.Title, DefKind: r.DefKind, DefName: r.DefName,
		Runtime: r.Spec.Runtime, Model: r.Spec.Model, NodeID: r.NodeID, NodeName: f.NodeName, Status: r.Status,
		QueueReason: r.QueueReason, Group: r.GroupTag, Branch: r.Branch, Merged: f.Merged, ReadOnly: r.ReadOnly,
		Progress: r.Progress, SessionID: r.SessionID, TimeoutMin: r.TimeoutMin, TimeoutAt: r.TimeoutAt,
		Attempts: r.Attempts, ErrorKind: r.ErrorKind, CreatedAt: r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt}
	if len(r.Result) > 0 {
		var res protocol.AgentResult
		if json.Unmarshal(r.Result, &res) == nil { // a malformed result shows as none
			v.Result = &res
		}
	}
	return v
}

type agentsInput struct {
	TID    string `path:"tid" maxLength:"64"`
	Status string `query:"status" doc:"Comma separated statuses"`
	Group  string `query:"group" maxLength:"40"`
}

type agentsOutput struct{ Body AgentRunList }

type agentInput struct {
	TID    string `path:"tid" maxLength:"64"`
	Handle string `path:"handle" maxLength:"16"`
}

type agentDetailOutput struct{ Body AgentRunDetail }

type agentMessageInput struct {
	TID    string `path:"tid" maxLength:"64"`
	Handle string `path:"handle" maxLength:"16"`
	Body   struct {
		Content     string   `json:"content" minLength:"1" maxLength:"50000"`
		Attachments []string `json:"attachments,omitempty" maxItems:"20" doc:"Attachment ids of the thread's project"`
	}
}

type agentCancelInput struct {
	TID    string `path:"tid" maxLength:"64"`
	Handle string `path:"handle" maxLength:"16"`
	Body   struct {
		Reason string `json:"reason,omitempty" maxLength:"2000"`
	}
}

type agentOutput struct{ Body AgentRunView }

func (a *API) registerAgents(api huma.API) {
	const t = "agents"
	huma.Register(api, op("list-agents", "GET", "/api/threads/{tid}/agents", t, summary("The thread's sub-agent runs")), a.listAgents)
	huma.Register(api, op("get-agent", "GET", "/api/threads/{tid}/agents/{handle}", t), a.getAgent)
	huma.Register(api, op("message-agent", "POST", "/api/threads/{tid}/agents/{handle}/message", t, status(202),
		summary("Send a message to a run as the user (the lead gets a copy)")), a.messageAgent)
	huma.Register(api, op("cancel-agent", "POST", "/api/threads/{tid}/agents/{handle}/cancel", t,
		summary("Cancel a run (the lead gets its result event)")), a.cancelAgent)
}

func (a *API) listAgents(ctx context.Context, in *agentsInput) (*agentsOutput, error) {
	u, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	f := core.RunFilter{Group: in.Group}
	if in.Status != "" {
		f.Status = strings.Split(in.Status, ",")
	}
	runs, err := core.ListAgentRuns(ctx, a.e.Core.Pool, u.ID, t.ID, f)
	if err != nil {
		return nil, err
	}
	facts, err := core.AgentRunFactsOf(ctx, a.e.Core.Pool, t.ID)
	out := AgentRunList{Items: make([]AgentRunView, 0, len(runs))}
	for _, r := range runs {
		out.Items = append(out.Items, agentRunView(r, facts[r.ID]))
	}
	return &agentsOutput{Body: out}, err
}

func (a *API) getAgent(ctx context.Context, in *agentInput) (*agentDetailOutput, error) {
	u, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	r, err := core.AgentRunByHandle(ctx, a.e.Core.Pool, u.ID, t.ID, in.Handle)
	if err != nil {
		return nil, fail(err, "没有这个子代理")
	}
	facts, err := core.AgentRunFactsOf(ctx, a.e.Core.Pool, t.ID)
	if err != nil {
		return nil, err
	}
	d := AgentRunDetail{AgentRunView: agentRunView(r, facts[r.ID]), Instruction: r.Instruction, Repos: r.Repos, Inputs: r.Inputs}
	if a.runs != nil {
		handle := protocol.AgentHandle(r.Handle)
		g, err := a.runs.Get(ctx, a.e.Core.Pool, t, protocol.GetAgentInput{Handle: &handle})
		if err != nil {
			return nil, fail(err, "没有这个子代理")
		}
		d.OutputTail = deref(g.OutputTail)
	}
	return &agentDetailOutput{Body: d}, nil
}

func (a *API) messageAgent(ctx context.Context, in *agentMessageInput) (*agentOutput, error) {
	return a.agentAction(ctx, agentInput{in.TID, in.Handle}, func(tx *core.Tx, t core.Thread, by agentrun.Actor) (core.AgentRun, error) {
		atts, err := a.attachmentRefs(ctx, tx, t, in.Body.Attachments)
		if err != nil {
			return core.AgentRun{}, err
		}
		return a.runs.Message(ctx, tx, t, in.Handle, by, in.Body.Content, atts)
	})
}

func (a *API) cancelAgent(ctx context.Context, in *agentCancelInput) (*agentOutput, error) {
	return a.agentAction(ctx, agentInput{in.TID, in.Handle}, func(tx *core.Tx, t core.Thread, by agentrun.Actor) (core.AgentRun, error) {
		return a.runs.Cancel(ctx, tx, t, in.Handle, by, in.Body.Reason)
	})
}

// agentAction runs one user action on a run in a transaction and returns the run as it is after.
func (a *API) agentAction(ctx context.Context, in agentInput, fn func(*core.Tx, core.Thread, agentrun.Actor) (core.AgentRun, error)) (*agentOutput, error) {
	u, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	if a.runs == nil {
		return nil, httpapi.Fail(http.StatusServiceUnavailable, "unavailable", "子代理引擎没有启动")
	}
	by := agentrun.Actor{Kind: "user", Name: u.DisplayName}
	var out core.AgentRun
	err = a.e.Core.InTx(ctx, func(tx *core.Tx) error {
		out, err = fn(tx, t, by)
		return err
	})
	if err != nil {
		return nil, fail(err, "没有这个子代理")
	}
	facts, err := core.AgentRunFactsOf(ctx, a.e.Core.Pool, t.ID)
	return &agentOutput{Body: agentRunView(out, facts[out.ID])}, err
}

// attachmentRefs resolves attachment ids of the thread's project.
func (a *API) attachmentRefs(ctx context.Context, tx *core.Tx, t core.Thread, ids []string) ([]core.AttachmentRef, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	list, err := core.UseAttachments(ctx, tx, t.ProjectID, ids, a.e.Core.AttachmentTTL)
	out := make([]core.AttachmentRef, len(list))
	for i, att := range list {
		out[i] = att.Ref()
	}
	return out, err
}
