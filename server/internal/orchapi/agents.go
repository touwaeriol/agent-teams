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
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/gitrelay"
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

// AgentRunEntry is one line of a run's conversation: a message to or from it, its thinking, a tool
// call (ok, duration and output once it ended) or a platform notice.
type AgentRunEntry struct {
	ID         int64     `json:"id"`
	Kind       string    `json:"kind" enum:"message,thinking,tool,system"`
	Role       string    `json:"role"`
	Author     string    `json:"author"`
	Content    string    `json:"content"`
	Tool       string    `json:"tool,omitempty"`
	Category   string    `json:"category,omitempty"`
	ToolUseID  string    `json:"tool_use_id,omitempty"`
	Summary    string    `json:"summary,omitempty"`
	Input      string    `json:"input,omitempty"`
	Output     string    `json:"output,omitempty"`
	OK         *bool     `json:"ok,omitempty"`
	DurationMS *int      `json:"duration_ms,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// AgentRunDetail is a run with its instruction, result, output tail, merged timeline and conversation.
type AgentRunDetail struct {
	AgentRunView
	Instruction string                 `json:"instruction"`
	Repos       []core.RunRepo         `json:"repos"`
	Inputs      core.RunInputs         `json:"inputs"`
	OutputTail  string                 `json:"output_tail"`
	Timeline    []AgentRunTimelineItem `json:"timeline"`
	Entries     []AgentRunEntry        `json:"entries"`
	// EntriesSource: archive = the conversation its node archived at its end (kept 30 days),
	// legacy = pieced together from its instruction, messages, activity and result.
	EntriesSource string `json:"entries_source" enum:"archive,legacy"`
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

func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (a *API) listProjectAgents(ctx context.Context, in *projectAgentsInput) (*projectAgentsOutput, error) {
	u, p, err := a.project(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	runs, next, err := core.ListProjectAgentRuns(ctx, a.e.Core.Pool, u.ID, p.ID, core.ProjectRunFilter{
		DefName:  strings.TrimSpace(in.DefName),
		ThreadNo: in.ThreadNo,
		Status:   splitCSV(in.Status),
		Before:   in.Before,
		Limit:    pageLimit(in.Limit, 50),
	})
	if err != nil {
		return nil, err
	}
	views, err := agentRunViews(ctx, a.e.Core.Pool, runs)
	if err != nil {
		return nil, err
	}
	return &projectAgentsOutput{Body: ProjectAgentRunList{Runs: views, NextBefore: next}}, nil
}

func (a *API) projectAgentStats(ctx context.Context, in *projectAgentStatsInput) (*projectAgentStatsOutput, error) {
	u, p, err := a.project(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	to := time.Now().UTC()
	from := to.Add(-time.Duration(usageDays(in.Days)) * 24 * time.Hour)
	st, err := core.ProjectAgentRunStats(ctx, a.e.Core.Pool, u.ID, p.ID, from, to)
	if err != nil {
		return nil, err
	}
	out := ProjectAgentStats{
		From: st.From, To: st.To, Total: st.Total, ByStatus: st.ByStatus,
		CompletionRate: st.CompletionRate, PeakConcurrency: st.PeakConcurrency,
		ByDef: make([]AgentDefStats, len(st.ByDef)), ByThread: make([]AgentThreadStats, len(st.ByThread)),
	}
	for i, d := range st.ByDef {
		out.ByDef[i] = AgentDefStats{
			DefKind: d.DefKind, DefName: d.DefName, Total: d.Total, Completed: d.Completed, Failed: d.Failed,
			AvgDurationS: d.AvgDurationS, CostUSD: d.CostUSD, InputTokens: d.InputTokens, OutputTokens: d.OutputTokens,
		}
	}
	for i, t := range st.ByThread {
		out.ByThread[i] = AgentThreadStats{
			ThreadNo: t.ThreadNo, ThreadTitle: t.ThreadTitle,
			Total: t.Total, Active: t.Active, Completed: t.Completed, Failed: t.Failed,
		}
	}
	return &projectAgentStatsOutput{Body: out}, nil
}

const agentFilesCacheTTL = 30 * time.Second

func (a *API) getAgentFiles(ctx context.Context, in *agentInput) (*agentFilesOutput, error) {
	u, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	r, err := core.AgentRunByHandle(ctx, a.e.Core.Pool, u.ID, t.ID, in.Handle)
	if err != nil {
		return nil, fail(err, "没有这个子代理")
	}
	out := AgentRunFiles{Base: t.Branch, Head: r.Branch, Files: []AgentRunDiffFile{}}
	if r.ReadOnly || r.Branch == "" || a.e.GH == nil {
		out.Head = ""
		return &agentFilesOutput{Body: out}, nil
	}
	cacheKey := "agentfiles:" + r.ID + ":" + out.Base + ":" + out.Head
	if a.e.KV != nil {
		if raw, ok, err := a.e.KV.Get(ctx, cacheKey); err == nil && ok {
			var cached AgentRunFiles
			if json.Unmarshal([]byte(raw), &cached) == nil {
				return &agentFilesOutput{Body: cached}, nil
			}
		}
	}
	p, err := a.e.Store.ProjectOf(ctx, u.ID, t.ProjectID)
	if err != nil {
		return nil, fail(err, "没有这个项目")
	}
	repos, err := a.e.GH.ReposOf(ctx, p)
	if err != nil {
		return &agentFilesOutput{Body: out}, nil // no repository configured: empty list
	}
	targets := resolveRunRepos(repos, r.Repos, t.Branch)
	multi := len(targets) > 1
	for _, tgt := range targets {
		diff, trunc, err := a.compareRunRepo(ctx, tgt, r.Branch)
		if err != nil {
			return nil, fail(err, "读取分支改动失败")
		}
		if trunc {
			out.Truncated = true
		}
		for _, f := range diff {
			if len(out.Files) >= ghops.MaxCompareFiles {
				out.Truncated = true
				break
			}
			name := f.Filename
			if multi {
				name = tgt.repo.Slug + ":" + name
			}
			out.Files = append(out.Files, AgentRunDiffFile{
				Filename: name, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions,
			})
		}
	}
	if a.e.KV != nil {
		if raw, err := json.Marshal(out); err == nil {
			_ = a.e.KV.Set(ctx, cacheKey, string(raw), agentFilesCacheTTL)
		}
	}
	return &agentFilesOutput{Body: out}, nil
}

type runRepoTarget struct {
	repo     ghops.Repo
	base     string
	fallback string
}

func resolveRunRepos(repos []ghops.Repo, runRepos []core.RunRepo, threadBranch string) []runRepoTarget {
	if len(runRepos) == 0 {
		out := make([]runRepoTarget, len(repos))
		for i, rp := range repos {
			out[i] = runRepoTarget{repo: rp, base: threadBranch}
		}
		return out
	}
	var out []runRepoTarget
	for _, rr := range runRepos {
		if rp, ok := ghops.Find(repos, rr.Repo); ok {
			base := threadBranch
			if base == "" {
				base = rr.Base
			}
			out = append(out, runRepoTarget{repo: rp, base: base, fallback: rr.Base})
		}
	}
	return out
}

func (a *API) compareRunRepo(ctx context.Context, tgt runRepoTarget, head string) ([]ghops.CompareFile, bool, error) {
	files, trunc, err := a.e.GH.Compare(ctx, tgt.repo, tgt.base, head)
	if isMissingRef(err) && tgt.fallback != "" && tgt.fallback != tgt.base {
		files, trunc, err = a.e.GH.Compare(ctx, tgt.repo, tgt.fallback, head)
	}
	if isMissingRef(err) {
		return nil, false, nil
	}
	return files, trunc, err
}

func isMissingRef(err error) bool {
	return err != nil && (ghops.Status(err) == http.StatusNotFound || gitrelay.IsNoRef(err))
}

func (a *API) listAgents(ctx context.Context, in *agentsInput) (*agentsOutput, error) {
	u, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	f := core.RunFilter{Group: in.Group, Status: splitCSV(in.Status)}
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
	tl, err := core.AgentRunTimeline(ctx, a.e.Core.Pool, r)
	if err != nil {
		return nil, err
	}
	timeline := make([]AgentRunTimelineItem, len(tl))
	for i, x := range tl {
		timeline[i] = AgentRunTimelineItem{At: x.At, Kind: x.Kind, Text: x.Text, Actor: x.Actor}
	}
	d := AgentRunDetail{
		AgentRunView: agentRunView(r, facts[r.ID]), Instruction: r.Instruction, Repos: r.Repos, Inputs: r.Inputs,
		Timeline: timeline,
	}
	if a.runs != nil {
		handle := protocol.AgentHandle(r.Handle)
		g, err := a.runs.Get(ctx, a.e.Core.Pool, t, protocol.GetAgentInput{Handle: &handle})
		if err != nil {
			return nil, fail(err, "没有这个子代理")
		}
		d.OutputTail = deref(g.OutputTail)
	}
	conv, err := core.LoadRunConversation(ctx, a.e.Core.Pool, a.e.Core.Blobs, r, d.OutputTail, time.Now())
	if err != nil {
		return nil, err
	}
	d.EntriesSource, d.Entries = conv.Source, make([]AgentRunEntry, 0, len(conv.Archive)+len(conv.Legacy))
	for _, x := range conv.Archive {
		d.Entries = append(d.Entries, liveEntry(x))
	}
	for _, x := range conv.Legacy {
		d.Entries = append(d.Entries, AgentRunEntry{ID: x.ID, Kind: x.Kind, Role: x.Role, Author: x.Author, Content: x.Content, Tool: x.Tool,
			Category: x.Category, ToolUseID: x.ToolUseID, Summary: x.Summary, Input: x.Input, Output: x.Output, OK: x.OK,
			DurationMS: x.DurationMS, CreatedAt: x.CreatedAt})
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
