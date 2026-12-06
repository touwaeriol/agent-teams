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

// AgentRunUsage aggregates real-time token and cost usage of a run across its sessions.
type AgentRunUsage struct {
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	Turns            int     `json:"turns"`
}

// AgentRunView is one sub-agent run on the thread's panel or the project office (docs/v2/subagents.md §7).
type AgentRunView struct {
	ID          string                `json:"id"`
	ThreadID    string                `json:"thread_id"`
	ThreadNo    int                   `json:"thread_no"`
	ThreadTitle string                `json:"thread_title"`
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
	WarnedAt    *time.Time            `json:"warned_at"`
	Attempts    int                   `json:"attempts"`
	ErrorKind   string                `json:"error_kind"`
	Usage       AgentRunUsage         `json:"usage"`
	CreatedAt   time.Time             `json:"created_at"`
	StartedAt   *time.Time            `json:"started_at"`
	FinishedAt  *time.Time            `json:"finished_at"`
	Result      *protocol.AgentResult `json:"result,omitempty" doc:"Once final (or reported): summary, commits, checks"`
}

// AgentRunTimelineItem is one chronological event in a run's execution timeline.
type AgentRunTimelineItem struct {
	At    time.Time `json:"at"`
	Kind  string    `json:"kind" enum:"spawned,queued,started,progress,tool,message,question,deliverable,warned,interrupted,finished,merged"`
	Text  string    `json:"text"`
	Actor string    `json:"actor"`
}

// AgentRunDetail is a run with its instruction, result, output tail and merged timeline.
type AgentRunDetail struct {
	AgentRunView
	Instruction string                 `json:"instruction"`
	Repos       []core.RunRepo         `json:"repos"`
	Inputs      core.RunInputs         `json:"inputs"`
	OutputTail  string                 `json:"output_tail"`
	Timeline    []AgentRunTimelineItem `json:"timeline"`
}

// AgentRunList is GET /api/threads/{tid}/agents.
type AgentRunList struct {
	Items []AgentRunView `json:"items"`
}

// ProjectAgentRunList is GET /api/projects/{pid}/agents.
type ProjectAgentRunList struct {
	Runs       []AgentRunView `json:"runs"`
	NextBefore *time.Time     `json:"next_before"`
}

// AgentDefStats is per-definition run stats in ProjectAgentStats.
type AgentDefStats struct {
	DefKind      string  `json:"def_kind" enum:"employee,role"`
	DefName      string  `json:"def_name"`
	Total        int     `json:"total"`
	Completed    int     `json:"completed"`
	Failed       int     `json:"failed"`
	AvgDurationS float64 `json:"avg_duration_s"`
	CostUSD      float64 `json:"cost_usd"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
}

// AgentThreadStats is per-thread run stats in ProjectAgentStats.
type AgentThreadStats struct {
	ThreadNo    int    `json:"thread_no"`
	ThreadTitle string `json:"thread_title"`
	Total       int    `json:"total"`
	Active      int    `json:"active"`
	Completed   int    `json:"completed"`
	Failed      int    `json:"failed"`
}

// ProjectAgentStats is GET /api/projects/{pid}/agents/stats.
type ProjectAgentStats struct {
	From            time.Time          `json:"from"`
	To              time.Time          `json:"to"`
	Total           int                `json:"total"`
	ByStatus        map[string]int     `json:"by_status"`
	CompletionRate  float64            `json:"completion_rate"`
	PeakConcurrency int                `json:"peak_concurrency"`
	ByDef           []AgentDefStats    `json:"by_def"`
	ByThread        []AgentThreadStats `json:"by_thread"`
}

// AgentRunDiffFile is one changed file on a run's branch relative to the thread branch.
type AgentRunDiffFile struct {
	Filename  string `json:"filename"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

// AgentRunFiles is GET /api/threads/{tid}/agents/{handle}/files.
type AgentRunFiles struct {
	Base      string             `json:"base"`
	Head      string             `json:"head"`
	Files     []AgentRunDiffFile `json:"files"`
	Truncated bool               `json:"truncated"`
}

func agentRunView(r core.AgentRun, f core.AgentRunFacts) AgentRunView {
	v := AgentRunView{
		ID: r.ID, ThreadID: r.ThreadID, ThreadNo: f.ThreadNo, ThreadTitle: f.ThreadTitle,
		Handle: r.Handle, Title: r.Title, DefKind: r.DefKind, DefName: r.DefName,
		Runtime: r.Spec.Runtime, Model: r.Spec.Model, NodeID: r.NodeID, NodeName: f.NodeName, Status: r.Status,
		QueueReason: r.QueueReason, Group: r.GroupTag, Branch: r.Branch, Merged: f.Merged, ReadOnly: r.ReadOnly,
		Progress: r.Progress, SessionID: r.SessionID, TimeoutMin: r.TimeoutMin, TimeoutAt: r.TimeoutAt,
		WarnedAt: r.WarnedAt, Attempts: r.Attempts, ErrorKind: r.ErrorKind,
		Usage: AgentRunUsage{
			InputTokens: f.Usage.InputTokens, OutputTokens: f.Usage.OutputTokens,
			CacheReadTokens: f.Usage.CacheReadTokens, CacheWriteTokens: f.Usage.CacheWriteTokens,
			CostUSD: f.Usage.CostUSD, Turns: f.Usage.Turns,
		},
		CreatedAt: r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
	}
	if len(r.Result) > 0 {
		var res protocol.AgentResult
		if json.Unmarshal(r.Result, &res) == nil { // a malformed result shows as none
			v.Result = &res
		}
	}
	return v
}

func agentRunViews(ctx context.Context, q core.DB, runs []core.AgentRun) ([]AgentRunView, error) {
	ids := make([]string, len(runs))
	for i, r := range runs {
		ids[i] = r.ID
	}
	facts, err := core.AgentRunFactsByIDs(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	out := make([]AgentRunView, len(runs))
	for i, r := range runs {
		out[i] = agentRunView(r, facts[r.ID])
	}
	return out, nil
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

type projectAgentsInput struct {
	PID      string    `path:"pid" maxLength:"64"`
	DefName  string    `query:"def_name" maxLength:"64"`
	ThreadNo int       `query:"thread_no" minimum:"0"`
	Status   string    `query:"status" doc:"Comma separated statuses"`
	Before   time.Time `query:"before" doc:"RFC3339 cursor (created_at)"`
	Limit    int       `query:"limit" minimum:"0" maximum:"200" doc:"Default 50, max 200"`
}

type projectAgentsOutput struct{ Body ProjectAgentRunList }

type projectAgentStatsInput struct {
	PID  string `path:"pid" maxLength:"64"`
	Days int    `query:"days" minimum:"0" maximum:"90" doc:"Window in days (default 7)"`
}

type projectAgentStatsOutput struct{ Body ProjectAgentStats }

type agentFilesOutput struct{ Body AgentRunFiles }

func (a *API) registerAgents(api huma.API) {
	const t = "agents"
	huma.Register(api, op("list-agents", "GET", "/api/threads/{tid}/agents", t, summary("The thread's sub-agent runs")), a.listAgents)
	huma.Register(api, op("get-agent", "GET", "/api/threads/{tid}/agents/{handle}", t), a.getAgent)
	huma.Register(api, op("get-agent-files", "GET", "/api/threads/{tid}/agents/{handle}/files", t,
		summary("Files changed on the run's branch relative to the thread branch")), a.getAgentFiles)
	huma.Register(api, op("message-agent", "POST", "/api/threads/{tid}/agents/{handle}/message", t, status(202),
		summary("Send a message to a run as the user (the lead gets a copy)")), a.messageAgent)
	huma.Register(api, op("cancel-agent", "POST", "/api/threads/{tid}/agents/{handle}/cancel", t,
		summary("Cancel a run (the lead gets its result event)")), a.cancelAgent)
	huma.Register(api, op("list-project-agents", "GET", "/api/projects/{pid}/agents", t,
		summary("Sub-agent runs across the project")), a.listProjectAgents)
	huma.Register(api, op("project-agent-stats", "GET", "/api/projects/{pid}/agents/stats", t,
		summary("Project sub-agent throughput, concurrency peak and stats")), a.projectAgentStats)
}

func (a *API) listProjectAgents(ctx context.Context, in *projectAgentsInput) (*projectAgentsOutput, error) {
	if _, _, err := a.project(ctx, in.PID); err != nil {
		return nil, err
	}
	return &projectAgentsOutput{Body: ProjectAgentRunList{Runs: []AgentRunView{}}}, nil
}

func (a *API) projectAgentStats(ctx context.Context, in *projectAgentStatsInput) (*projectAgentStatsOutput, error) {
	if _, _, err := a.project(ctx, in.PID); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	days := usageDays(in.Days)
	return &projectAgentStatsOutput{Body: ProjectAgentStats{
		From: now.Add(-time.Duration(days) * 24 * time.Hour), To: now,
		ByStatus: map[string]int{}, ByDef: []AgentDefStats{}, ByThread: []AgentThreadStats{},
	}}, nil
}

func (a *API) getAgentFiles(ctx context.Context, in *agentInput) (*agentFilesOutput, error) {
	u, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	if _, err := core.AgentRunByHandle(ctx, a.e.Core.Pool, u.ID, t.ID, in.Handle); err != nil {
		return nil, fail(err, "没有这个子代理")
	}
	return &agentFilesOutput{Body: AgentRunFiles{Files: []AgentRunDiffFile{}}}, nil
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
	d := AgentRunDetail{
		AgentRunView: agentRunView(r, facts[r.ID]), Instruction: r.Instruction, Repos: r.Repos, Inputs: r.Inputs,
		Timeline: []AgentRunTimelineItem{},
	}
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
