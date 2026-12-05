package core

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Sub-agent run statuses (docs/v2/subagents.md §2). The last four are final.
const (
	RunQueued      = "queued"
	RunStarting    = "starting"
	RunRunning     = "running"
	RunInterrupted = "interrupted"
	RunCompleted   = "completed"
	RunFailed      = "failed"
	RunCancelled   = "cancelled"
	RunTimedOut    = "timed_out"
)

// RunBusy lists the statuses that hold a concurrency slot (ActiveRunCounts, Kick): a queued run
// waits for one and does not hold it.
var RunBusy = []string{RunStarting, RunRunning, RunInterrupted}

// RunOpen lists the statuses not final: the busy ones plus queued (Blocker, ThreadEnded).
var RunOpen = append([]string{RunQueued}, RunBusy...)

// runMoves is the run state machine: the statuses each status may move to.
var runMoves = map[string][]string{
	RunQueued:      {RunStarting, RunFailed, RunCancelled},
	RunStarting:    {RunRunning, RunInterrupted, RunQueued, RunFailed, RunCancelled, RunTimedOut},
	RunRunning:     {RunInterrupted, RunCompleted, RunFailed, RunCancelled, RunTimedOut},
	RunInterrupted: {RunRunning, RunStarting, RunFailed, RunCancelled, RunTimedOut},
	RunCompleted:   {RunRunning, RunStarting}, // message_agent reworks in the same context
}

// RunFinal reports a final status (completed, failed, cancelled, timed_out).
func RunFinal(status string) bool { return status != "" && !slices.Contains(RunOpen, status) }

// RunCanMove reports whether a run in status from may move to status to.
func RunCanMove(from, to string) bool { return slices.Contains(runMoves[from], to) }

// RunSpec is the definition a run was spawned from, frozen at spawn: later edits of the employee
// or role do not reach a running run.
type RunSpec struct {
	Role    store.Role `json:"role"`            // the role's spec (prompt, tools, models, agents)
	Runtime string     `json:"runtime"`         // claude | codex | antigravity
	AgentID string     `json:"agent_id"`        // the role agent (#70); '' = first enabled of Runtime
	Model   string     `json:"model,omitempty"` // spawn_agent model, else the definition's
}

// RunRepo is one repository a run checks out: base is a branch or sha, BaseSHA what it resolved to.
type RunRepo struct {
	Repo    string `json:"repo"`
	Base    string `json:"base"`
	BaseSHA string `json:"base_sha,omitempty"`
}

// RunInputs is spawn_agent's structured input.
type RunInputs struct {
	Files        []string `json:"files,omitempty"`
	Deliverables []string `json:"deliverables,omitempty"`
	FromAgents   []string `json:"from_agents,omitempty"`
}

// AgentRun is a row of at_agent_runs: one independent run of an employee or role definition.
type AgentRun struct {
	ID           string
	ThreadID     string
	ProjectID    string
	UserID       string
	Handle       string // a<n>, unique in the thread
	ParentKind   string // lead
	ParentID     string // the lead's employee id
	DefKind      string // employee | role
	DefName      string
	Spec         RunSpec `gorm:"serializer:jsonb"`
	NodeID       *string
	SessionID    *string
	Title        string
	Instruction  string
	Inputs       RunInputs       `gorm:"serializer:jsonb"`
	Attachments  []AttachmentRef `gorm:"serializer:jsonb"`
	Repos        []RunRepo       `gorm:"serializer:jsonb"`
	ReadOnly     bool
	Branch       string // thread/<no>/agent/a<n>; '' for a read-only run
	Status       string
	QueueReason  string
	Result       json.RawMessage // protocol.AgentResult once final
	DeliveredAt  *time.Time
	OutputSchema json.RawMessage
	GroupTag     string
	TimeoutMin   int
	TimeoutAt    *time.Time
	WarnedAt     *time.Time
	Attempts     int
	ErrorKind    string
	Progress     string
	Usage        json.RawMessage
	CreatedAt    time.Time
	StartedAt    *time.Time
	FinishedAt   *time.Time
	UpdatedAt    time.Time
}

// Run definition kinds (spawn_agent agent = an employee name or a role name).
const (
	RunDefEmployee = "employee"
	RunDefRole     = "role"
)

// NewAgentRun is what InsertAgentRun stores.
type NewAgentRun struct {
	ThreadID, ProjectID, UserID string
	ParentID                    string // the lead's employee id
	DefKind, DefName            string
	Spec                        RunSpec
	Title, Instruction          string
	Inputs                      RunInputs
	Attachments                 []AttachmentRef
	Repos                       []RunRepo
	ReadOnly                    bool
	OutputSchema                json.RawMessage
	GroupTag                    string
	TimeoutMin                  int    // 0 = 120
	BranchPrefix                string // thread/<no>/agent/: the branch is BranchPrefix + handle unless ReadOnly
}

func agentRuns(ctx context.Context, q DB) *gorm.DB { return q.Gorm(ctx).Table("at_agent_runs") }

// InsertAgentRun allocates the thread's next a<n> and stores the run as queued.
func InsertAgentRun(ctx context.Context, tx *Tx, n NewAgentRun) (AgentRun, error) {
	handle, err := nextLocalIDIn(ctx, tx, "at_agent_runs", "thread_id", "handle", "a", n.ThreadID)
	if err != nil {
		return AgentRun{}, err
	}
	branch := ""
	if !n.ReadOnly {
		branch = n.BranchPrefix + handle
	}
	if n.TimeoutMin == 0 {
		n.TimeoutMin = 120
	}
	if n.Attachments == nil {
		n.Attachments = []AttachmentRef{}
	}
	if n.Repos == nil {
		n.Repos = []RunRepo{}
	}
	id := NewID("ar")
	row := map[string]any{"id": id, "thread_id": n.ThreadID, "project_id": n.ProjectID, "user_id": n.UserID,
		"handle": handle, "parent_kind": "lead", "parent_id": n.ParentID, "def_kind": n.DefKind, "def_name": n.DefName,
		"spec": jsonb(n.Spec), "title": n.Title, "instruction": n.Instruction, "inputs": jsonb(n.Inputs),
		"attachments": jsonb(n.Attachments), "repos": jsonb(n.Repos), "read_only": n.ReadOnly, "branch": branch,
		"status": RunQueued, "group_tag": n.GroupTag, "timeout_min": n.TimeoutMin}
	if len(n.OutputSchema) > 0 {
		row["output_schema"] = string(n.OutputSchema)
	}
	if err := agentRuns(ctx, tx).Create(row).Error; err != nil {
		return AgentRun{}, err
	}
	return take[AgentRun](agentRuns(ctx, tx).Where("id = ?", id))
}

// jsonb marshals v for a JSONB column of a map Create.
func jsonb(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// AgentRunByID loads one of the user's runs.
func AgentRunByID(ctx context.Context, q DB, userID, id string) (AgentRun, error) {
	return take[AgentRun](agentRuns(ctx, q).Where("id = ? AND user_id = ?", id, userID))
}

// AgentRunByHandle loads a run of the user's thread by its handle (a<n>).
func AgentRunByHandle(ctx context.Context, q DB, userID, threadID, handle string) (AgentRun, error) {
	return take[AgentRun](agentRuns(ctx, q).Where("thread_id = ? AND handle = ? AND user_id = ?", threadID, handle, userID))
}

// LockAgentRun loads one of the user's runs FOR UPDATE.
func LockAgentRun(ctx context.Context, tx *Tx, userID, id string) (AgentRun, error) {
	return take[AgentRun](agentRuns(ctx, tx).Clauses(ForUpdate).Where("id = ? AND user_id = ?", id, userID))
}

// RunFilter narrows ListAgentRuns (” / nil = any).
type RunFilter struct {
	Status []string
	Group  string
}

// ListAgentRuns lists a thread's runs in handle order (a1, a2, … a10).
func ListAgentRuns(ctx context.Context, q DB, userID, threadID string, f RunFilter) ([]AgentRun, error) {
	g := agentRuns(ctx, q).Where("thread_id = ? AND user_id = ?", threadID, userID)
	if len(f.Status) > 0 {
		g = g.Where("status IN ?", f.Status)
	}
	if f.Group != "" {
		g = g.Where("group_tag = ?", f.Group)
	}
	return find[AgentRun](g.Order("substring(handle from 2)::int"))
}

// ActiveRunCounts counts the runs holding a slot (RunBusy) in the project and in one of its threads.
func ActiveRunCounts(ctx context.Context, q DB, userID, projectID, threadID string) (project, thread int, err error) {
	err = agentRuns(ctx, q).Where("project_id = ? AND user_id = ? AND status IN ?", projectID, userID, RunBusy).
		Select("count(*), count(*) FILTER (WHERE thread_id = ?)", threadID).Row().Scan(&project, &thread)
	return project, thread, err
}

// RunChange is what SetAgentRunStatus writes besides the status (nil = unchanged).
type RunChange struct {
	NodeID      *string
	SessionID   *string
	QueueReason *string
	Result      json.RawMessage
	ErrorKind   *string
	Progress    *string
	TimeoutAt   *time.Time
	Attempt     bool // count one more platform retry
}

// SetAgentRunStatus moves a run along the state machine and writes ch: started_at on the first
// start, finished_at on a final status, timeout_at cleared back in queued (the caller sets it with
// ch.TimeoutAt on starting, so queueing time never counts); leaving completed (rework) clears
// finished_at and delivered_at so the next result is delivered again. ErrConflict when the move is
// not allowed or the run changed status meanwhile.
func SetAgentRunStatus(ctx context.Context, tx *Tx, r AgentRun, to string, ch RunChange) (AgentRun, error) {
	if r.Status != to && !RunCanMove(r.Status, to) {
		return r, ErrConflict
	}
	set := map[string]any{"status": to, "updated_at": gorm.Expr("now()")}
	for col, v := range map[string]*string{"node_id": ch.NodeID, "session_id": ch.SessionID,
		"queue_reason": ch.QueueReason, "error_kind": ch.ErrorKind, "progress": ch.Progress} {
		if v != nil {
			set[col] = *v
		}
	}
	if len(ch.Result) > 0 {
		set["result"] = string(ch.Result)
	}
	if ch.TimeoutAt != nil {
		set["timeout_at"] = *ch.TimeoutAt
	}
	if ch.Attempt {
		set["attempts"] = gorm.Expr("attempts + 1")
	}
	switch {
	case to == RunQueued:
		set["timeout_at"] = nil // the timeout runs from the start: a queued run cannot time out
	case to == RunStarting || to == RunRunning:
		set["started_at"] = gorm.Expr("COALESCE(started_at, now())")
		if RunFinal(r.Status) {
			set["finished_at"], set["delivered_at"] = nil, nil
		}
	case RunFinal(to):
		set["finished_at"] = gorm.Expr("now()")
	}
	res := agentRuns(ctx, tx).Where("id = ? AND user_id = ? AND status = ?", r.ID, r.UserID, r.Status).Updates(set)
	if res.Error != nil {
		return r, res.Error
	}
	if res.RowsAffected == 0 {
		return r, ErrConflict // the run moved on meanwhile
	}
	return take[AgentRun](agentRuns(ctx, tx).Where("id = ?", r.ID))
}

// MarkAgentRunDelivered stamps delivered_at once the result message is in the lead's conversation.
func MarkAgentRunDelivered(ctx context.Context, tx *Tx, r AgentRun) error {
	return agentRuns(ctx, tx).Where("id = ? AND user_id = ? AND delivered_at IS NULL", r.ID, r.UserID).
		Update("delivered_at", gorm.Expr("now()")).Error
}

// Subject is the in-memory employee a run's session runs as, so the session layer (spec, prompt,
// node choice) takes runs and employees alike; it is never stored. Code that reads or writes
// at_employees by id checks IsRun first.
func (r AgentRun) Subject() Employee {
	spec := r.Spec.Role
	spec.ReadOnly = &r.ReadOnly
	thread := r.ThreadID
	return Employee{ID: r.ID, ProjectID: r.ProjectID, ThreadID: &thread, Name: r.Handle, Tier: "member",
		Role: spec.Role, Runtime: r.Spec.Runtime, AgentID: r.Spec.AgentID, NodeID: r.NodeID, Spec: spec,
		Model: r.Spec.Model, Active: true, CurrentThreadID: &thread, Run: &r,
		Bound: TaskBinding{Agent: r.Spec.AgentID, Model: r.Spec.Model}} // node choice stays among the spawn's agent and model
}

// SetAgentRunPlace records the node and session a run's session (re)opened on.
func SetAgentRunPlace(ctx context.Context, tx *Tx, runID, nodeID, sessionID string) error {
	return agentRuns(ctx, tx).Where("id = ?", runID).
		Updates(map[string]any{"node_id": nodeID, "session_id": sessionID, "updated_at": gorm.Expr("now()")}).Error
}

// RunHeldMeta is the message meta key of a delivery kept for a run while its turn runs: what is
// sent once the turn ends (deliveries to a run are serial, docs/v2/subagents.md §4.1).
const RunHeldMeta = "run_held"

// RunHeld is the delivery a held message carries.
type RunHeld struct {
	Text        string          `json:"text"`
	Kind        string          `json:"kind,omitempty"`
	Attachments []AttachmentRef `json:"attachments,omitempty"`
}

// HeldRunMessage is the oldest held delivery of a run.
type HeldRunMessage struct {
	ID    int64
	MsgID string
	Held  RunHeld
}

// NextHeldRunMessage is the run's oldest held delivery in its thread; ErrNotFound when none.
func NextHeldRunMessage(ctx context.Context, q DB, threadID, runID string) (HeldRunMessage, error) {
	var rows []struct {
		ID    int64
		MsgID string
		Held  []byte
	}
	err := q.Gorm(ctx).Raw(`SELECT id, meta->>'msg_id' AS msg_id, meta->'`+RunHeldMeta+`' AS held FROM at_messages
		WHERE conversation_id = ? AND meta->>'run_id' = ? AND meta->'`+RunHeldMeta+`' IS NOT NULL ORDER BY id LIMIT 1`,
		threadID, runID).Scan(&rows).Error
	if err != nil {
		return HeldRunMessage{}, err
	}
	if len(rows) == 0 {
		return HeldRunMessage{}, ErrNotFound
	}
	m := HeldRunMessage{ID: rows[0].ID, MsgID: rows[0].MsgID}
	return m, json.Unmarshal(rows[0].Held, &m.Held)
}

// ReleaseHeldRunMessage marks a held delivery as sent.
func ReleaseHeldRunMessage(ctx context.Context, tx *Tx, id int64) error {
	return tx.Gorm(ctx).Exec(`UPDATE at_messages SET meta = meta - '`+RunHeldMeta+`' WHERE id = ?`, id).Error
}

// SubjectOf is who a session belongs to: its employee, or its run's Subject.
func SubjectOf(ctx context.Context, q DB, s AgentSession) (Employee, error) {
	if s.RunID == nil {
		return EmployeeByID(ctx, q, s.EmployeeID)
	}
	r, err := take[AgentRun](agentRuns(ctx, q).Where("id = ?", *s.RunID))
	return r.Subject(), err
}

// IsEmployeeID tells an employee id from a run id (ar_…) or none: engines keyed by employee
// (status) skip the others.
func IsEmployeeID(id string) bool { return id != "" && !strings.HasPrefix(id, "ar_") }
