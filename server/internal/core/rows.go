package core

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Thread is a row of at_threads.
type Thread struct {
	ID          string
	ProjectID   string
	UserID      string
	No          int
	Title       string
	Brief       string
	Status      string
	PauseReason string
	Branch      string
	BaseBranch  string
	PRNumber    *int    `gorm:"column:pr_number"`
	PRURL       *string `gorm:"column:pr_url"`
	PRState     string  `gorm:"column:pr_state"`
	MergeError  *string `gorm:"column:merge_error"`
	Summary     string
	AutoApprove bool
	OpenedBy    string
	// ParentID is the thread whose lead opened this one with open_subthread (nil: top level).
	ParentID *string `gorm:"column:parent_id"`
	// SourceMessageID is the user's project-chat message the thread was opened for (nil: none).
	SourceMessageID *int64 `gorm:"column:source_message_id"`
	// ForwardedBrief: the brief is forwarded user messages (their copies are in the conversation).
	ForwardedBrief bool
	RolesSnapshot  []store.Role `gorm:"serializer:jsonb"`
	// OnlyRoles are the member roles the lead may assign to (empty: all; NULL in the table).
	OnlyRoles    []string `gorm:"serializer:jsonb"`
	WaitingCount int
	CreatedAt    time.Time
	UpdatedAt    time.Time
	StartedAt    *time.Time
	FinishedAt   *time.Time
	PinnedAt     *time.Time
	RemindAt     *time.Time
	RemindedAt   *time.Time
	// DonePendingAt: an explicit end (the lead's finish, the user's accepted merge) waits for the
	// end of the lead's current turn; cleared when that turn ends, whether the thread ended or not.
	DonePendingAt *time.Time
	// FinishNudgedAt: the end conditions hold and the lead was reminded to call finish (nil: they
	// do not hold, or no reminder yet).
	FinishNudgedAt *time.Time
	// FinishEscalatedAt: the lead stayed idle after the reminder and the coordinator was told.
	FinishEscalatedAt *time.Time
	// StallNudgedAt: the lead stopped with the plan open and nothing to wake it, and was reminded
	// to go on (nil: not stalled, or no reminder yet).
	StallNudgedAt *time.Time
	// StalledAt: still stalled after the reminder; the coordinator was told and the thread waits
	// on the user.
	StalledAt *time.Time
	// BriefAttachments are the attachments of a session's first message, delivered with it when
	// the thread starts ([] = none; at_threads.brief_attachments, #58 D6).
	BriefAttachments []AttachmentRef `gorm:"serializer:jsonb"`
	MilestoneID      *string
	Goal             string // one sentence; '' = the title says it
	// StatusSince is when Status was last changed (nil: not since 01010).
	StatusSince *time.Time
	// Flows are the workflows the lead works by; Delivery is the user's choice for this thread
	// ('' = none), see DeliveryOfThread.
	Flows    []ThreadFlow `gorm:"serializer:jsonb"`
	Delivery string
}

// TableName maps Thread to at_threads.
func (Thread) TableName() string { return "at_threads" }

const threadCols = `id, project_id, user_id, no, title, brief, status, pause_reason, branch, base_branch, pr_number,
	pr_url, pr_state, merge_error, summary, auto_approve, opened_by, parent_id, source_message_id, forwarded_brief, roles_snapshot, only_roles, waiting_count, created_at, updated_at,
	started_at, finished_at, pinned_at, remind_at, reminded_at, done_pending_at, finish_nudged_at, finish_escalated_at, brief_attachments`

// Active reports whether the thread's sessions should be live.
func (t Thread) Active() bool {
	return t.Status == "running" || t.Status == "waiting" || t.Status == "review"
}

// Employee is a row of at_employees.
type Employee struct {
	ID        string
	ProjectID string
	ThreadID  *string
	Name      string
	Tier      string
	Role      string
	RoleID    *string
	Runtime   string
	// AgentID is the role agent (store.RoleAgent) the employee's latest session runs on; '' or an
	// id the role no longer has resolves to the first enabled agent of Runtime (Agent).
	AgentID    string
	NodeID     *string
	InstanceNo int
	Look       store.Look `gorm:"serializer:jsonb"`
	Spec       store.Role `gorm:"serializer:jsonb"`
	Model      string     // picked with /model (a lead or coordinator: its switch); ahead of the role model
	// SessionMode / SessionEffort: picked by the user of a session (Spec.Solo) for its employee
	// (a session.set_mode permission mode; an effort level); '' = the initial mode / the role
	// effort. A reopened session keeps them; the role is left alone.
	SessionMode   string
	SessionEffort string
	// PinAgent is the role agent a coordinator or lead runs on (#143, kept until the next switch
	// #151; nil = the role's enabled agents by load).
	PinAgent  *AgentPin `gorm:"column:pin_agent"`
	Active    bool
	CreatedAt time.Time
	// CurrentThreadID is the thread a run works in (Subject), or the thread a tool call acts in;
	// never stored (at_employees.current_thread_id is left from shared members' task days).
	CurrentThreadID *string `gorm:"-"`
	// Bound is the agent and model a run's spawn binds it to (Subject), never stored.
	Bound TaskBinding `gorm:"-"`
	// Run is set on the in-memory subject of a sub-agent run (AgentRun.Subject): no at_employees
	// row stands behind it, ID is the run id (docs/v2/subagents.md §3).
	Run *AgentRun `gorm:"-"`
}

// IsRun reports the subject of a sub-agent run rather than an employee.
func (e Employee) IsRun() bool { return e.Run != nil }

// TaskBinding is a bound agent and model (a run: spawn_agent agent, model; ” = not bound).
type TaskBinding struct{ Agent, Model string }

// Set reports whether the binding restricts anything.
func (b TaskBinding) Set() bool { return b.Agent != "" || b.Model != "" }

// String names the binding for messages: "codex", "模型 gpt-5.5", "codex · 模型 gpt-5.5".
func (b TaskBinding) String() string {
	parts := make([]string, 0, 2)
	if b.Agent != "" {
		parts = append(parts, b.Agent)
	}
	if b.Model != "" {
		parts = append(parts, "模型 "+b.Model)
	}
	return strings.Join(parts, " · ")
}

// Solo reports whether the thread is a session's (多仓库会话): its lead is the one writing
// employee the user talks to directly (store.Role.Solo in the role snapshot).
func (t Thread) Solo() bool {
	for _, r := range t.RolesSnapshot {
		if r.Tier == "lead" && r.Solo {
			return true
		}
	}
	return false
}

// Agent is the role agent the employee runs on (store.Role.Agent of its spec); false when its
// runtime has no enabled agent in the spec.
func (e Employee) Agent() (store.RoleAgent, bool) { return e.spec().Agent(e.AgentID, e.Runtime) }

// Agents are the enabled role agents the employee's sessions may run on.
// A task binding (Bound) narrows them to the agents it allows (store.MatchAgents).
func (e Employee) Agents() []store.RoleAgent {
	return store.MatchAgents(e.spec().EnabledAgents(), e.Bound.Agent, e.Bound.Model)
}

// spec is the employee's role copy; one from before roles had several runtimes runs the
// employee's runtime (with the copy's model). A pin (#143) narrows the agents to the pinned one.
func (e Employee) spec() store.Role {
	s := e.Spec
	if len(s.Agents) == 0 && len(s.Runtimes) == 0 {
		s.Runtime = e.Runtime
	}
	if e.PinAgent != nil {
		s.Agents = []store.RoleAgent{e.PinAgent.Pinned(s)}
	}
	return s
}

// ProjectMember reports whether the employee is project staff (a member shared by every thread).
func (e Employee) ProjectMember() bool { return e.ThreadID == nil && e.Tier == "member" && !e.IsRun() }

// WorkThreadID is the thread the employee works in: its own thread (lead, legacy member, run) or
// the thread a tool call acts in; nil for the coordinator and a project member.
func (e Employee) WorkThreadID() *string {
	if e.ThreadID != nil {
		return e.ThreadID
	}
	return e.CurrentThreadID
}

// TableName maps Employee to at_employees.
func (Employee) TableName() string { return "at_employees" }

const employeeCols = `id, project_id, thread_id, name, tier, role, role_id, runtime, agent_id, node_id, instance_no, look, spec,
	model, session_mode, session_effort, pin_agent, active, created_at`

// AgentSession is a row of at_agent_sessions (one logical session).
type AgentSession struct {
	ID             string
	EmployeeID     string  // '' for a run's session
	RunID          *string // the sub-agent run that owns the session (nil: an employee's)
	NodeID         *string
	Runtime        string
	SDKSessionID   *string `gorm:"column:sdk_session_id"`
	CodexThreadID  *string
	Cwd            string
	Branch         string
	State          string
	OpenGen        int
	PermissionMode string
	Init           json.RawMessage
	LastEventNo    int64
	OpenedAt       time.Time
	LastActiveAt   *time.Time
	ClosedAt       *time.Time
	CloseReason    string
	// ThreadID is the thread whose worktree the session was opened in (nil: coordinator).
	ThreadID *string
	// InTurn: a turn runs in the session (between turn_started and turn_ended).
	InTurn bool
	// BackgroundTasks: background tasks the session's live process still runs (session.state).
	BackgroundTasks int
	// ContextUsed / ContextMax: the context the session used at its last turn end and the window
	// the runtime measured it against (tokens; nil until a context_usage daemon reports them).
	ContextUsed *int
	ContextMax  *int
	// TasksDone counts the task briefs that reached the session (clear_after_tasks, §5).
	TasksDone int
	// Controls: what a session's employee runs in besides PermissionMode, and the switch on its way.
	Controls SessionControls `gorm:"serializer:jsonb"`
}

// SessionControls is at_agent_sessions.controls (sessions, #53): the model and effort the live
// session runs (as its node last reported them), the switch sent and not answered yet, and the
// last switch that failed.
type SessionControls struct {
	Model   string          `json:"model,omitempty"`
	Effort  string          `json:"effort,omitempty"`
	Pending *ControlsSwitch `json:"pending,omitempty"`
	Error   string          `json:"error,omitempty"`
	// Tools: the platform tools its last session.open carried (nil: opened before this was kept).
	Tools []string `json:"tools,omitempty"`
}

// ControlsSwitch is a session.set_mode sent with a request_id (” fields: unchanged).
type ControlsSwitch struct {
	RequestID      string `json:"request_id"`
	PermissionMode string `json:"permission_mode,omitempty"`
	Model          string `json:"model,omitempty"`
	Effort         string `json:"effort,omitempty"`
	ClearEffort    bool   `json:"clear_effort,omitempty"` // the new model dropped the effort picked before
	PrevEffort     string `json:"prev_effort,omitempty"`  // the session's effort before ClearEffort dropped it (restored when no answer comes)
	// PrevChoiceEffort is the employee's session_effort before the switch ("": it followed the
	// default), put back as it was when no answer comes.
	PrevChoiceEffort string    `json:"prev_choice_effort,omitempty"`
	At               time.Time `json:"at"`
}

// TableName maps AgentSession to at_agent_sessions.
func (AgentSession) TableName() string { return "at_agent_sessions" }

const sessionCols = `id, employee_id, node_id, runtime, sdk_session_id, codex_thread_id, cwd, branch, state, open_gen,
	permission_mode, init, last_event_no, opened_at, last_active_at, closed_at, close_reason, thread_id, in_turn,
	context_used, context_max, tasks_done, controls, background_tasks`

// Task is a row of at_tasks.
type Task struct {
	ConversationID string
	ID             string
	ThreadID       *string
	MainTaskID     *string
	Assignee       string
	Role           string
	ClaimedBy      string
	Kind           string
	Instruction    string
	DependsOn      []string `gorm:"serializer:jsonb"`
	Status         string
	Parent         string
	Priority       int
	Attempt        int
	Summary        string
	Branch         string
	HeadSHA        string            `gorm:"column:head_sha"`
	Pushed         map[string]string `gorm:"serializer:jsonb"` // repo → head sha of the member branch pushed for this task
	Nudges         int
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ClaimedAt      *time.Time
	FinishedAt     *time.Time
	// Sync is what the pre-task worktree sync did, per repository; SyncPending counts jobs still out.
	Sync        map[string]TaskSync `gorm:"serializer:jsonb"`
	SyncPending int
	SyncRound   string
	// Handoff is the member's note for whoever built on the task (retired task rows, read-only).
	Handoff      string
	HandoffAsked bool
	// Merged is what the task's merge added to the thread branch, per repository.
	Merged map[string]TaskMerge `gorm:"serializer:jsonb"`
	// ReviewScope is, per repository, what the task added by itself (its sync head to its push),
	// for the review of a branch that carries upstream tasks ('{}' until computed).
	ReviewScope map[string]TaskMerge `gorm:"serializer:jsonb"`
	// ReservedFor keeps rework for the member who did the task until ReservedUntil; ReadyAt is
	// when the task's dependencies were met (shared-members.md §4).
	ReservedFor   string
	ReservedUntil *time.Time
	ReadyAt       *time.Time
	// Downstream counts the unfinished tasks that depend on this one, directly or through others
	// (the critical-path tie-break of the queue, shared-members.md §4.1).
	Downstream int
	// DepWait is when DependsOn unlock the task: DepWaitSubmitted or DepWaitDone.
	DepWait string
	// CompactID: the claimed task waits for session.compacted of this id; WaitSince is when its
	// current wait (compaction, then the pre-task sync) began (shared-members.md §5).
	CompactID string
	WaitSince *time.Time
	// Progress is the member's latest report_progress (part of the task anchor).
	Progress string
	// Compactions during the task, the context at its start and end (tokens), and whether the
	// lead was told the task is long (§5.2).
	Compactions int
	CtxStart    *int
	CtxEnd      *int
	SplitHinted bool
	// Attachments the task carried (retired task rows, read-only; #58).
	Attachments []AttachmentRef `gorm:"serializer:jsonb"`
	// Agent and Model bind the task to one agent of its role (a role agent id or a runtime) and a
	// model for its session ('' = any / the usual order, #93).
	Agent string
	Model string
}

// Binding is the agent and model the task binds its session to.
func (t Task) Binding() TaskBinding { return TaskBinding{Agent: t.Agent, Model: t.Model} }

// TaskSync is one repository's pre-task sync result (Error when the job failed).
type TaskSync struct {
	Action    string   `json:"action,omitempty"`
	HeadSHA   string   `json:"head_sha,omitempty"`
	Conflicts []string `json:"conflicts,omitempty"`
	Error     string   `json:"error,omitempty"`
	// Upstreams: what the sync did with each upstream commit it was asked to merge (soft dependencies).
	Upstreams []UpstreamSync `json:"upstreams,omitempty"`
}

// UpstreamSync is one upstream commit's merge in a pre-task sync: merged, current, absent or conflict.
type UpstreamSync struct {
	SHA       string   `json:"sha"`
	Action    string   `json:"action"`
	Conflicts []string `json:"conflicts,omitempty"`
}

// TaskMerge is the range a task's merge added to the thread branch in one repository.
type TaskMerge struct {
	Base  string   `json:"base"`
	Head  string   `json:"head"`
	Files []string `json:"files"`
}

// TableName maps Task to at_tasks.
func (Task) TableName() string { return "at_tasks" }

const taskCols = `conversation_id, id, thread_id, main_task_id, assignee, role, claimed_by, kind, instruction,
	depends_on, status, parent, priority, attempt, summary, branch, head_sha, pushed, nudges, created_by, created_at,
	updated_at, claimed_at, finished_at, sync, sync_pending, sync_round, handoff, handoff_asked, merged,
	reserved_for, reserved_until, ready_at, compact_id, wait_since, progress, compactions, ctx_start, ctx_end, split_hinted, downstream`

// Finished reports whether the task reached a final state.
func (t Task) Finished() bool { return finalStatus(t.Status) }

// MergeFix reports a fix task the merge queue created for a task whose merge failed (its parent).
func (t Task) MergeFix() bool { return t.Kind == "fix" && t.CreatedBy == "platform" && t.Parent != "" }

// finalStatus reports whether a task status is final (done, failed, cancelled).
func finalStatus(status string) bool {
	return status == "done" || status == "failed" || status == "cancelled"
}

// Submitted reports whether a task of this status was handed in (submittedSQL): it unlocks the
// dependents that wait for submitted.
func Submitted(status string) bool {
	return status == "review" || status == "decision" || status == "merging" || status == "done"
}

// What a task's dependencies must reach before it may start (Task.DepWait): submitted (handed in,
// a soft dependency: the task starts on their pushed commits) or done (merged).
const (
	DepWaitSubmitted = "submitted"
	DepWaitDone      = "done"
)

// MainTask is a row of at_main_tasks.
type MainTask struct {
	ID        string
	ThreadID  string
	Pos       int
	Title     string
	Status    string
	AutoDone  bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName maps MainTask to at_main_tasks.
func (MainTask) TableName() string { return "at_main_tasks" }

const mainTaskCols = `id, thread_id, pos, title, status, auto_done, created_at, updated_at`

// Question is a row of at_questions (questions and approval cards).
type Question struct {
	ConversationID string
	ID             string
	Asker          string
	TaskID         *string
	Audience       string
	Kind           string
	Text           string
	Options        []string       `gorm:"serializer:jsonb"`
	Detail         map[string]any `gorm:"serializer:jsonb"`
	Answer         *string
	Status         string
	CreatedAt      time.Time
	AnsweredAt     *time.Time
	ThreadID       *string
	ProjectID      *string
	SessionID      *string
	ApprovalID     *string
	CallID         *string
	Blocking       bool
	DecidedBy      string
}

// TableName maps Question to at_questions.
func (Question) TableName() string { return "at_questions" }

const questionCols = `conversation_id, id, asker, task_id, audience, kind, text, options, detail, answer, status,
	created_at, answered_at, thread_id, project_id, session_id, approval_id, call_id, blocking, decided_by`

// Message is a row of at_messages.
type Message struct {
	ID             int64
	ConversationID string
	Role           string
	Content        string
	CreatedAt      time.Time `gorm:"autoCreateTime:false;default:now()"`
	Author         string
	Kind           string
	DeliveredAt    *time.Time
	Meta           map[string]any `gorm:"serializer:jsonb"`
}

// TableName maps Message to at_messages.
func (Message) TableName() string { return "at_messages" }

const messageCols = `id, conversation_id, role, content, created_at, author, kind, delivered_at, meta`

// Mail is a row of at_mail (employee-to-employee messages).
type Mail struct {
	ConversationID string
	ID             int64
	Sender         string
	Recipient      string
	Body           string
	CreatedAt      time.Time
	ReadBy         []string `gorm:"serializer:jsonb"`
}

// TableName maps Mail to at_mail.
func (Mail) TableName() string { return "at_mail" }

const mailCols = `conversation_id, id, sender, recipient, body, created_at, read_by`

// Deliverable is a row of at_deliverables.
type Deliverable struct {
	ID          string
	ProjectID   string
	ThreadID    *string
	Kind        string
	Title       string
	URL         string         `gorm:"column:url"`
	Detail      map[string]any `gorm:"serializer:jsonb"`
	PublishedBy string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName maps Deliverable to at_deliverables.
func (Deliverable) TableName() string { return "at_deliverables" }

const deliverableCols = `d.id, d.project_id, d.thread_id, d.kind, d.title, d.url, d.detail, d.published_by, d.created_at,
	d.updated_at`

// MergeEntry is a row of at_merge_queue.
type MergeEntry struct {
	ID          string
	ThreadID    string
	TaskID      *string
	Employee    string
	Handle      *string // merge_branch's mg<n> (nil: a task queue entry)
	Target      string  `gorm:"column:target_branch"` // merge_branch: the branch it merges into
	Repo        string
	HeadBranch  string
	HeadSHA     string `gorm:"column:head_sha"`
	TrialBranch string
	TrialSHA    string `gorm:"column:trial_sha"`
	BaseSHA     string `gorm:"column:base_sha"` // the thread branch before the merge
	Status      string
	Attempts    int
	Error       string
	Position    int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName maps MergeEntry to at_merge_queue.
func (MergeEntry) TableName() string { return "at_merge_queue" }

const mergeCols = `id, thread_id, task_id, employee, repo, head_branch, head_sha, trial_branch, trial_sha, base_sha, status, attempts,
	error, position, created_at, updated_at`
