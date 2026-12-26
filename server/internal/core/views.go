package core

import (
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The views below are the JSON objects of api.md §2, shared by REST and SSE.

// NodeRef is the node part of EmployeeBrief.
type NodeRef struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
}

// EmployeeStatusView is an employee's current state (office).
type EmployeeStatusView struct {
	State      string    `json:"state"`
	Substate   string    `json:"substate"`
	Bubble     string    `json:"bubble"`
	BubbleKind string    `json:"bubble_kind"`
	TaskID     string    `json:"task_id"`
	TaskKind   string    `json:"task_kind"`
	Tier       string    `json:"tier"`
	Role       string    `json:"role"`
	Since      time.Time `json:"since"`
	Seq        int64     `json:"seq"`
}

// EmployeeBrief is an employee in lists.
type EmployeeBrief struct {
	ID       string              `json:"id"`
	Name     string              `json:"name"`
	Tier     string              `json:"tier"`
	Role     string              `json:"role"`
	Title    string              `json:"title"`
	Runtime  string              `json:"runtime"`
	AgentID  string              `json:"agent_id" doc:"The role agent (RoleView.agents[].id) the employee's latest session runs, or the one its next session starts on; '' when its runtime has no enabled agent in its role copy any more"`
	Model    string              `json:"model" doc:"The model the employee's sessions run: /model (members, sessions) or the switch / project pick (coordinator, leads), else its agent's model, else the runtime's built-in default ('' = the CLI picks, Codex)"`
	ThreadNo *int                `json:"thread_no" doc:"The employee's thread: a lead's own; for a project member the thread of its current task, else the thread it last worked in (null: none)"`
	Sort     int                 `json:"sort" doc:"Position of the employee's role in the team template (office desk rows)"`
	Instance int                 `json:"instance" doc:"Instance number among the role's employees (dev-2 → 2)"`
	Node     *NodeRef            `json:"node"`
	Look     store.Look          `json:"look"`
	Status   *EmployeeStatusView `json:"status"`
	// BusyElsewhere is set in a thread's member list only.
	BusyElsewhere bool `json:"busy_elsewhere" doc:"In a thread's member list: the member's claimed or running task is in another thread (thread_no names it); false elsewhere"`
	Staff         bool `json:"staff" doc:"Counts towards the project's headcount (编制): a project-level member, not the coordinator, a lead or a pre-shared-members per-thread member"`
}

// MainTaskView is a step of the thread plan.
type MainTaskView struct {
	ID         string `json:"id"`
	Pos        int    `json:"pos"`
	Title      string `json:"title"`
	Status     string `json:"status" enum:"todo,doing,done"`
	AutoDone   bool   `json:"auto_done"`
	TasksTotal int    `json:"tasks_total"`
	TasksDone  int    `json:"tasks_done"`
}

// ThreadCounts are the thread's badges.
type ThreadCounts struct {
	Waiting       int `json:"waiting"`
	QuestionsOpen int `json:"questions_open"`
	ApprovalsOpen int `json:"approvals_open"`
	TasksTotal    int `json:"tasks_total"`
	TasksDone     int `json:"tasks_done"`
	TasksOpen     int `json:"tasks_open" doc:"Small tasks not finished yet (not done, failed or cancelled): queued for a member, being worked on, or in review"`
	RunsOpen      int `json:"runs_open" doc:"Sub-agent runs not in a final state (queued, starting, running or interrupted)"`
	SchedulesOpen int `json:"schedules_open" doc:"Active, enabled schedules targeting the thread's lead"`
	MergesOpen    int `json:"merges_open" doc:"Merge queue entries still running or waiting on CI (queued, merging or ci_running)"`
	MainTotal     int `json:"main_total"`
	MainDone      int `json:"main_done"`
	Deliverables  int `json:"deliverables" doc:"Deliverables the thread published"`
	// MergePolicy is the project's (pr | auto | manual), read with the counts for ThreadView.MergePolicy and DeliveryOfThread.
	MergePolicy string `json:"-"`
	// AIRequests counts unanswered notify_user requests in the thread, read with the counts for PhaseOf.
	AIRequests int `json:"-"`
}

// LeadLast is the lead's latest reply.
type LeadLast struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// ThreadView is a thread with its plan, members and counters.
type ThreadView struct {
	ID            string           `json:"id"`
	ProjectID     string           `json:"project_id"`
	No            int              `json:"no"`
	Title         string           `json:"title"`
	Brief         string           `json:"brief"`
	Status        string           `json:"status" enum:"queued,running,waiting,review,done,failed,paused,archived"`
	QueuePosition *int             `json:"queue_position"`
	PauseReason   string           `json:"pause_reason"`
	Branch        string           `json:"branch"`
	BaseBranch    string           `json:"base_branch" doc:"Deprecated: bases are per repository (repos)"`
	Repos         []ThreadRepoView `json:"repos" doc:"Repositories the thread set a base for, branched or opened a PR in"`
	PRNumber      *int             `json:"pr_number"`
	PRURL         *string          `json:"pr_url"`
	PRState       string           `json:"pr_state"`
	MergeError    *string          `json:"merge_error" doc:"Why accepting could not merge the PRs (checks, conflict, permission); null when none. Cleared on accept, reject and merge"`
	MergePolicy   string           `json:"merge_policy" enum:"pr,auto,manual" doc:"Deprecated, for clients that do not know delivery: delivery.value, or the project's merge_policy when that is report"`
	Summary       string           `json:"summary"`
	AutoApprove   bool             `json:"auto_approve"`
	OpenedBy      string           `json:"opened_by" doc:"coordinator | user | lead (a subthread opened with open_subthread)"`
	ParentNo      *int             `json:"parent_no" doc:"The parent thread of a subthread (null: top level)"`
	Members       []EmployeeBrief  `json:"members"`
	MainTasks     []MainTaskView   `json:"main_tasks"`
	Counts        ThreadCounts     `json:"counts"`
	LeadLast      *LeadLast        `json:"lead_last"`
	CostUSDEst    *float64         `json:"cost_usd_est"`
	CreatedAt     time.Time        `json:"created_at"`
	UpdatedAt     time.Time        `json:"updated_at"`
	StartedAt     *time.Time       `json:"started_at" doc:"When the thread first ran (null while queued)"`
	FinishedAt    *time.Time       `json:"finished_at" doc:"When it reached done, failed or archived"`
	PinnedAt      *time.Time       `json:"pinned_at" doc:"When the user pinned it (null: not pinned); pinned threads sort first"`
	RemindAt      *time.Time       `json:"remind_at" doc:"When the reminder the user set will fire (null: none pending)"`
	RemindedAt    *time.Time       `json:"reminded_at" doc:"When a reminder fired; the thread waits on the user until it is cleared"`
	FinishReadyAt *time.Time       `json:"finish_ready_at" doc:"When the thread's end conditions held and its lead was reminded to write the final report and call finish (null: not ready). The platform never ends a thread by itself"`
	StallNudgedAt *time.Time       `json:"stall_nudged_at" doc:"When the platform reminded the lead to go on: its turn ended with the plan open and nothing to wake it (null: not stalled, or not reminded yet)"`
	StalledAt     *time.Time       `json:"stalled_at" doc:"When the lead was still stalled after that reminder: the thread waits on the user to push it (null: not)"`
	// LastActivityAt is the latest of a state change, a message in the thread and a deliverable it published.
	LastActivityAt    time.Time        `json:"last_activity_at" doc:"Latest state change, message or deliverable of the thread"`
	LatestDeliverable *DeliverableView `json:"latest_deliverable" doc:"The newest deliverable the thread published (null: none)"`
	Dispatch          *ThreadDispatch  `json:"dispatch" doc:"How the thread was handed over (the text itself is brief): who opened it, when, and the user's message it was opened for. Null when the brief is empty or is forwarded user messages (their copies are in the conversation)"`
	Solo              bool             `json:"solo" doc:"The thread is a session's (多仓库会话): its lead is the one employee the user talks to directly"`
	Truncated         bool             `json:"truncated" doc:"Thread lists (GET /threads, /search, /overview) cut brief, summary, lead_last.text and dispatch.source.content to 300 characters and leave out the members' status of an ended thread; true when a text was cut. GET /api/threads/{tid} is always complete (false)"`
	Session           *ThreadSession   `json:"session" doc:"A session's (solo) employee's latest agent session on its node: working directory and context use. Null for other threads and before the employee's first session"`

	Phase       ThreadPhase    `json:"phase" doc:"The thread's state in words: the one place it is worked out"`
	StatusSince time.Time      `json:"status_since" doc:"When the thread got its current status"`
	Goal        string         `json:"goal" doc:"What the thread is for, in one sentence (the title when none was given)"`
	MilestoneID *string        `json:"milestone_id"`
	Flows       []ThreadFlow   `json:"flows" doc:"The workflows its lead works by, as they were when it recorded them"`
	Delivery    ThreadDelivery `json:"delivery"`

	LeadBackgroundTasks int `json:"lead_background_tasks" doc:"Background tasks (run_in_background shells and agents) the lead's live session still runs; its runtime wakes the lead when one ends, so the platform does not remind it meanwhile. 0 for other runtimes and older daemons"`
}

// ThreadSession is the live side of a session's employee (ThreadView.session).
type ThreadSession struct {
	NodeID      *string `json:"node_id" doc:"Node the session runs (ran) on"`
	Runtime     string  `json:"runtime"`
	AgentID     string  `json:"agent_id,omitempty" doc:"The role agent the session's employee runs on (EmployeeBrief.agent_id)"`
	State       string  `json:"state" doc:"The agent session's state (opening, idle, busy, parked, closed…)"`
	Cwd         string  `json:"cwd" doc:"The employee's working directory on the node (every repository is a subdirectory): absolute when the node reported its root, else relative to the daemon root"`
	ContextUsed *int    `json:"context_used" doc:"Tokens of context the session used at its last turn end (null: the runtime reports none, e.g. Antigravity, or no turn ended yet)"`
	ContextMax  *int    `json:"context_max" doc:"The context window ContextUsed is measured against (tokens, as the runtime reports it)"`
}

// ThreadDispatch is the hand-over that opened a thread (coordinator or user → lead).
type ThreadDispatch struct {
	OpenedBy string          `json:"opened_by" doc:"coordinator or user"`
	At       time.Time       `json:"at" doc:"When the thread was opened"`
	Source   *DispatchSource `json:"source" doc:"The user's project-chat message the thread was opened for (null: none, or deleted)"`
}

// DispatchSource is the user's own message behind a thread.
type DispatchSource struct {
	MessageID   int64           `json:"message_id"`
	Content     string          `json:"content"`
	Attachments []AttachmentRef `json:"attachments" doc:"Same shape as a message's meta.attachments"`
	CreatedAt   time.Time       `json:"created_at"`
}

// TaskView is a small task.
type TaskView struct {
	ID          string     `json:"id"`
	ThreadNo    int        `json:"thread_no"`
	MainTaskID  *string    `json:"main_task_id"`
	Assignee    string     `json:"assignee"`
	Role        string     `json:"role"`
	ClaimedBy   string     `json:"claimed_by"`
	Kind        string     `json:"kind"`
	Instruction string     `json:"instruction"`
	Status      string     `json:"status"`
	DependsOn   []string   `json:"depends_on"`
	DepWait     string     `json:"dep_wait" enum:"submitted,done" doc:"When depends_on unlock the task: submitted (soft) or done (hard)"`
	Parent      string     `json:"parent"`
	Priority    int        `json:"priority"`
	Attempt     int        `json:"attempt"`
	Summary     string     `json:"summary"`
	Branch      string     `json:"branch"`
	HeadSHA     string     `json:"head_sha"`
	CreatedAt   time.Time  `json:"created_at"`
	ClaimedAt   *time.Time `json:"claimed_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	// Agent, Model: the binding of the task ('' = none, #93).
	Agent string `json:"agent"`
	Model string `json:"model"`
}

// TaskViewOf renders a task.
func TaskViewOf(t Task, threadNo int) TaskView {
	return TaskView{ID: t.ID, ThreadNo: threadNo, MainTaskID: t.MainTaskID, Assignee: t.Assignee, Role: t.Role,
		ClaimedBy: t.ClaimedBy, Kind: t.Kind, Instruction: t.Instruction, Status: t.Status, DependsOn: t.DependsOn, DepWait: t.DepWait,
		Parent: t.Parent, Priority: t.Priority, Attempt: t.Attempt, Summary: t.Summary, Branch: t.Branch,
		HeadSHA: t.HeadSHA, CreatedAt: t.CreatedAt, ClaimedAt: t.ClaimedAt, FinishedAt: t.FinishedAt,
		Agent: t.Agent, Model: t.Model}
}

// QuestionView is a question or approval card.
type QuestionView struct {
	ID             string         `json:"id"`
	ConversationID string         `json:"conversation_id"`
	ThreadNo       *int           `json:"thread_no"`
	Asker          string         `json:"asker"`
	TaskID         *string        `json:"task_id"`
	Audience       string         `json:"audience" enum:"lead,user"`
	Kind           string         `json:"kind" enum:"question,approval"`
	Text           string         `json:"text"`
	Options        []string       `json:"options"`
	Detail         map[string]any `json:"detail"`
	Blocking       bool           `json:"blocking"`
	Answer         *string        `json:"answer"`
	Status         string         `json:"status"`
	DecidedBy      string         `json:"decided_by"`
	CreatedAt      time.Time      `json:"created_at"`
	AnsweredAt     *time.Time     `json:"answered_at"`
}

// QuestionViewOf renders a question.
func QuestionViewOf(q Question, threadNo *int) QuestionView {
	return QuestionView{ID: q.ID, ConversationID: q.ConversationID, ThreadNo: threadNo, Asker: q.Asker, TaskID: q.TaskID,
		Audience: q.Audience, Kind: q.Kind, Text: q.Text, Options: q.Options, Detail: q.Detail, Blocking: q.Blocking,
		Answer: q.Answer, Status: q.Status, DecidedBy: q.DecidedBy, CreatedAt: q.CreatedAt, AnsweredAt: q.AnsweredAt}
}

// MessageView is a conversation message.
type MessageView struct {
	ID          int64          `json:"id"`
	Role        string         `json:"role"`
	Author      string         `json:"author"`
	Kind        string         `json:"kind" doc:"chat | note | interrupt | event (a system event, #105) | a chat card (todos, plan, artifact, resumed, image, relay)."`
	Content     string         `json:"content"`
	Meta        map[string]any `json:"meta" doc:"Free-form. A system event (kind event) has meta.event = {type: schedule|wake|thread_status|answer|task|check|comment|brief|question|permission|notice, title, status?, quote?, ref?: {thread_no, schedule_id, task_id, question_id, deliverable_id}} (core.SystemEvent); content keeps the full text."`
	CreatedAt   time.Time      `json:"created_at"`
	DeliveredAt *time.Time     `json:"delivered_at,omitempty" doc:"A user message: when the employee's session took it (absent while it waits for delivery)."`
}

// MessageViewOf renders a message.
func MessageViewOf(m Message) MessageView {
	return MessageView{ID: m.ID, Role: m.Role, Author: m.Author, Kind: m.Kind, Content: m.Content, Meta: m.Meta,
		CreatedAt: m.CreatedAt, DeliveredAt: m.DeliveredAt}
}

// MailView is an employee-to-employee message.
type MailView struct {
	ID        int64     `json:"id"`
	Sender    string    `json:"sender"`
	Recipient string    `json:"recipient"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// MailViewOf renders mail.
func MailViewOf(m Mail) MailView {
	return MailView{ID: m.ID, Sender: m.Sender, Recipient: m.Recipient, Body: m.Body, CreatedAt: m.CreatedAt}
}

// DeliverableView is a deliverable card.
type DeliverableView struct {
	ID          string         `json:"id"`
	ProjectID   string         `json:"project_id"`
	ThreadNo    *int           `json:"thread_no"`
	Kind        string         `json:"kind"`
	Title       string         `json:"title"`
	URL         string         `json:"url"`
	Detail      map[string]any `json:"detail"`
	PublishedBy string         `json:"published_by"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// MergeEntryView is a merge queue entry.
type MergeEntryView struct {
	ID         string    `json:"id"`
	ThreadNo   int       `json:"thread_no"`
	TaskID     *string   `json:"task_id"`
	Employee   string    `json:"employee"`
	Repo       string    `json:"repo"`
	HeadBranch string    `json:"head_branch"`
	Status     string    `json:"status"`
	Attempts   int       `json:"attempts"`
	Error      string    `json:"error"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// MergeViewOf renders a merge entry.
func MergeViewOf(m MergeEntry, threadNo int) MergeEntryView {
	return MergeEntryView{ID: m.ID, ThreadNo: threadNo, TaskID: m.TaskID, Employee: m.Employee, Repo: m.Repo, HeadBranch: m.HeadBranch,
		Status: m.Status, Attempts: m.Attempts, Error: m.Error, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
}

// CheckView is one CI check.
type CheckView struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"url"`
	Summary    string `json:"summary"`
}
