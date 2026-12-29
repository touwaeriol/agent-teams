package core

import (
	"context"
	"database/sql"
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
// waits for one and does not hold it. interrupted stays only while its thread is halted
// (RunsHalted: a cut turn resumes in the same transaction), so it holds none either.
var RunBusy = []string{RunStarting, RunRunning}

// RunOpen lists the statuses not final: the busy ones plus queued and interrupted (Blocker, ThreadEnded).
var RunOpen = append([]string{RunQueued, RunInterrupted}, RunBusy...)

// RunsHalted reports a thread status in which its runs do not work (paused, or queued after a
// resume): Pause interrupts them, Kick leaves their queued ones and deliveries to them are held.
func RunsHalted(threadStatus string) bool { return slices.Contains(haltedStatuses, threadStatus) }

var haltedStatuses = []string{"paused", "queued"}

// haltedThreads is the ids of the halted threads (RunsHalted), for a NOT IN.
func haltedThreads(ctx context.Context, q DB) *gorm.DB {
	return threads(ctx, q).Select("id").Where("status IN ?", haltedStatuses)
}

// runMoves is the run state machine: the statuses each status may move to.
var runMoves = map[string][]string{
	RunQueued:      {RunStarting, RunFailed, RunCancelled},
	RunStarting:    {RunRunning, RunInterrupted, RunQueued, RunFailed, RunCancelled, RunTimedOut},
	RunRunning:     {RunInterrupted, RunCompleted, RunFailed, RunCancelled, RunTimedOut},
	RunInterrupted: {RunRunning, RunStarting, RunFailed, RunCancelled, RunTimedOut},
	RunCompleted:   {RunRunning, RunStarting}, // message_agent reworks in the same context
}

// runOpenSQL is RunOpen as an SQL list literal, so a count matches the partial index
// at_agent_runs_active (a bound array would not prove its predicate).
var runOpenSQL = "('" + strings.Join(RunOpen, "','") + "')"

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
	ThreadID     string // '' for the observer's
	ProjectID    string
	UserID       string
	Handle       string // a<n>, unique in the thread; ObserverHandle
	ParentKind   string // RunParentLead | RunParentObserver
	ParentID     string // the lead's employee id, or the observer's check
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
	WaitID       string // the wait_agents set holding its result back (00810); '' = none
	// TranscriptKey is the object of its archived conversation (01000), kept until
	// TranscriptExpiresAt (blobgc then deletes it and clears both).
	TranscriptKey       *string
	TranscriptExpiresAt *time.Time
	// AvoidNode is never stored: a node the session layer must not (re)open the run on (out of quota).
	AvoidNode  string `gorm:"-"`
	CreatedAt  time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time
	UpdatedAt  time.Time
}

// Who a run works for: a thread's lead (spawn_agent), or the project's observer, whose run belongs to
// no thread (at_agent_runs_parent) and hands its result to its check.
const (
	RunParentLead     = "lead"
	RunParentObserver = "observer"
)

// ObserverHandle names the observer's run and its session.
const ObserverHandle = "observer"

// Observer reports the observer's run: it has no thread, no lead and no conversation.
func (r AgentRun) Observer() bool { return r.ParentKind == RunParentObserver }

// Observer reports the subject of the observer's run.
func (e Employee) Observer() bool { return e.IsRun() && e.Run.Observer() }

// Run definition kinds (spawn_agent agent = an employee name or a role name).
const (
	RunDefEmployee = "employee"
	RunDefRole     = "role"
)

// NewAgentRun is what InsertAgentRun stores.
type NewAgentRun struct {
	ThreadID, ProjectID, UserID string // ThreadID '' = the observer's run (ParentID its check, always ReadOnly)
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

// EmitAgentRun tells the pages that the run changed (agent_run: its status moved, it was warned,
// its conversation was archived); they refetch its list and detail.
func (tx *Tx) EmitAgentRun(ctx context.Context, run AgentRun) error {
	if run.Observer() {
		return tx.EmitObserver(ctx, run.ProjectID)
	}
	_, err := tx.Emit(ctx, run.ProjectID, &run.ThreadID, EvAgentRun, "",
		map[string]any{"thread_id": run.ThreadID, "handle": run.Handle, "status": run.Status, "run_id": run.ID})
	return err
}

func agentRuns(ctx context.Context, q DB) *gorm.DB { return q.Gorm(ctx).Table("at_agent_runs") }

// InsertAgentRun allocates the thread's next a<n> and stores the run as queued.
func InsertAgentRun(ctx context.Context, tx *Tx, n NewAgentRun) (AgentRun, error) {
	handle, parent := ObserverHandle, RunParentObserver
	if n.ThreadID != "" {
		var err error
		if handle, err = nextLocalIDIn(ctx, tx, "at_agent_runs", "thread_id", "handle", "a", n.ThreadID); err != nil {
			return AgentRun{}, err
		}
		parent = RunParentLead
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
	row := map[string]any{"id": id, "thread_id": nilIfEmpty(n.ThreadID), "project_id": n.ProjectID, "user_id": n.UserID,
		"handle": handle, "parent_kind": parent, "parent_id": n.ParentID, "def_kind": n.DefKind, "def_name": n.DefName,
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
// at_employees by id checks IsRun first. The session's abilities follow the role: a read-only run
// only has no branch of its own (r.ReadOnly), it is not a read-only session.
func (r AgentRun) Subject() Employee {
	spec := r.Spec.Role
	thread := nilIfEmpty(r.ThreadID)
	return Employee{ID: r.ID, ProjectID: r.ProjectID, ThreadID: thread, Name: r.Handle, Tier: "member",
		Role: spec.Role, Runtime: r.Spec.Runtime, AgentID: r.Spec.AgentID, NodeID: r.NodeID, Spec: spec,
		Model: r.Spec.Model, Active: true, CurrentThreadID: thread, Run: &r,
		Bound: TaskBinding{Agent: r.Spec.AgentID, Model: r.Spec.Model}} // node choice stays among the spawn's agent and model
}

// QueuedRuns lists a project's queued runs, oldest first (the order they start in); a halted
// thread's wait for its Resume.
func QueuedRuns(ctx context.Context, q DB, userID, projectID string) ([]AgentRun, error) {
	return find[AgentRun](agentRuns(ctx, q).Where("project_id = ? AND user_id = ? AND status = ?", projectID, userID, RunQueued).
		Where("thread_id IS NULL OR thread_id NOT IN (?)", haltedThreads(ctx, q)).Order("created_at, id"))
}

// QueuedRunProjects lists the projects with queued runs: the user's, or everyone's for userID "".
func QueuedRunProjects(ctx context.Context, q DB, userID string) ([]string, error) {
	g := agentRuns(ctx, q).Where("status = ?", RunQueued)
	if userID != "" {
		g = g.Where("user_id = ?", userID)
	}
	var ids []string
	return ids, g.Distinct().Pluck("project_id", &ids).Error
}

// UndeliveredRuns locks a thread's final runs whose result has not reached the lead yet, in
// finishing order; rows another transaction holds are skipped (it delivers them).
func UndeliveredRuns(ctx context.Context, tx *Tx, userID, threadID string) ([]AgentRun, error) {
	return find[AgentRun](undelivered(agentRuns(ctx, tx).Clauses(SkipLocked)).
		Where("thread_id = ? AND user_id = ?", threadID, userID).Order("finished_at, id"))
}

// RunsUndelivered reports a thread with a final run whose result has not reached the lead yet:
// not sent, or its message not taken by the lead's session (session.delivered) yet.
func RunsUndelivered(ctx context.Context, q DB, userID, threadID string) (bool, error) {
	n, err := count(undelivered(agentRuns(ctx, q)).Where("thread_id = ? AND user_id = ?", threadID, userID))
	if err != nil || n > 0 {
		return n > 0, err
	}
	n, err = count(q.Gorm(ctx).Table("at_messages").Where("conversation_id = ? AND delivered_at IS NULL AND meta->'run_ids' IS NOT NULL", threadID))
	return n > 0, err
}

// undelivered narrows runs to the final ones whose result has not reached the lead yet (the
// observer's has no lead to reach).
func undelivered(g *gorm.DB) *gorm.DB {
	return g.Where("thread_id IS NOT NULL AND delivered_at IS NULL AND status NOT IN ?", RunOpen)
}

// RunThread names a thread by its owner.
type RunThread struct{ UserID, ThreadID string }

// UndeliveredRunThreads lists every thread with a final run whose result is undelivered (start-up).
func UndeliveredRunThreads(ctx context.Context, q DB) ([]RunThread, error) {
	var out []RunThread
	err := undelivered(agentRuns(ctx, q)).Select("DISTINCT user_id, thread_id").Scan(&out).Error
	return out, err
}

// RunWaiting reports that a run's ended turn is a wait, not its delivery: a wake-up it scheduled,
// a blocking card it asked or a tool call of its session (sessionID) still waiting for its result.
func RunWaiting(ctx context.Context, q DB, r AgentRun, sessionID string) (bool, error) {
	var ok bool
	err := store.QueryRow(ctx, q, `SELECT EXISTS (SELECT 1 FROM at_schedules WHERE run_id = $1 AND status = 'active' AND enabled)
		OR EXISTS (SELECT 1 FROM at_questions WHERE conversation_id = $2 AND asker = $3 AND blocking AND status = 'open')
		OR EXISTS (SELECT 1 FROM at_tool_calls WHERE session_id = $4 AND status IN ('running', 'waiting'))`,
		r.ID, r.ThreadID, r.Handle, sessionID).Scan(&ok)
	return ok, err
}

// SetRunWait puts the thread's runs with these handles in the wait set waitID.
func SetRunWait(ctx context.Context, tx *Tx, userID, threadID, waitID string, handles []string) error {
	return agentRuns(ctx, tx).Where("thread_id = ? AND user_id = ? AND handle IN ?", threadID, userID, handles).
		Update("wait_id", waitID).Error
}

// WaitOpen reports a wait set with a run still active.
func WaitOpen(ctx context.Context, q DB, threadID, waitID string) (bool, error) {
	n, err := count(agentRuns(ctx, q).Where("thread_id = ? AND wait_id = ? AND status IN ?", threadID, waitID, RunOpen))
	return n > 0, err
}

// MarkRunWarned stamps warned_at: the lead was told the run passed its timeout.
func MarkRunWarned(ctx context.Context, tx *Tx, r AgentRun) error {
	return agentRuns(ctx, tx).Where("id = ? AND user_id = ?", r.ID, r.UserID).Update("warned_at", gorm.Expr("now()")).Error
}

// AppendRunInstruction adds text to a queued run's instruction (a message before it started).
func AppendRunInstruction(ctx context.Context, tx *Tx, r AgentRun, text string) error {
	return agentRuns(ctx, tx).Where("id = ? AND user_id = ?", r.ID, r.UserID).
		Update("instruction", gorm.Expr("instruction || ?", text)).Error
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

// BranchMerge names a merge_branch (mg<n>) of a thread; WaitedForCI: 2.2.4 left it waiting for GitHub CI.
type BranchMerge struct {
	ThreadID, Handle string
	WaitedForCI      bool
}

// FailInterruptedMerges ends the merge_branch rows still merging at control-plane start: the
// process that was merging them (after its tool call) is gone, and a merging row would hold the
// thread's end for ever. So do those 2.2.4 left waiting for CI (ci_running): nothing waits for it any more.
// The control plane runs as one instance.
func FailInterruptedMerges(ctx context.Context, tx *Tx) ([]BranchMerge, error) {
	const noCI = "the platform no longer waits for GitHub CI"
	var out []BranchMerge
	err := tx.Gorm(ctx).Raw(`WITH ended AS (UPDATE at_merge_queue SET status = 'failed',
			error = CASE status WHEN 'ci_running' THEN @noCI ELSE 'interrupted by a control-plane restart' END,
			updated_at = now() WHERE handle IS NOT NULL AND status IN ('merging', 'ci_running') RETURNING thread_id, handle, error)
		SELECT thread_id, handle, bool_or(error = @noCI) AS waited_for_ci FROM ended GROUP BY thread_id, handle ORDER BY thread_id, handle`,
		sql.Named("noCI", noCI)).Scan(&out).Error
	return out, err
}

// OpenBranchMerges lists the thread's merge_branch calls still merging (their handles, oldest first): the thread
// cannot finish under them.
func OpenBranchMerges(ctx context.Context, q DB, threadID string) ([]string, error) {
	var out []string
	err := q.Gorm(ctx).Table("at_merge_queue").Where("thread_id = ? AND handle IS NOT NULL AND status = 'merging'", threadID).
		Order("created_at").Pluck("handle", &out).Error
	return out, err
}

// EndRunSchedules cancels the wake-ups a run set for itself (it ended).
func EndRunSchedules(ctx context.Context, tx *Tx, runID string) error {
	return endSchedules(ctx, tx, `run_id = ?`, runID)
}
