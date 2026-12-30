// View objects of the REST API (docs/v2/api.md §2).
//
// Types for the endpoints the Go core already exports come straight from the
// generated OpenAPI file (schema.d.ts). The orchestration views (threads,
// tasks, questions, messages, deliverables, office) are written here from
// api.md until the orchestration routes land in openapi.json; when they do,
// replace each hand-written type with the generated one in this file only.
import type { ForwardedFrom } from "@/lib/forward";
import type { SwitchedMeta } from "@/lib/modelSwitch";
import type { ServerText } from "@/i18n";
import type { Runtime } from "@/lib/runtimes";
import type { components } from "./schema";

type S = components["schemas"];

export type UserView = S["UserView"];
/** One user message in a conversation's turn index (navigation rail, outline). */
export type TurnView = S["TurnView"];
export type ProjectView = S["ProjectView"];
export type ProjectInput = S["ProjectInput"];
export type ProjectUpdate = S["ProjectUpdate"];
export type DeliverySettings = S["Delivery"];
export type MemoryBrief = S["MemoryBrief"];
export type MemoryFileView = S["MemoryFile"];
export type FileEntry = S["FileEntry"];
export type ProjectFiles = S["ProjectFiles"];
export type FsView = S["FsView"];
export type FilesUploaded = S["FilesUploaded"];
/** usage: subscription quota per runtime. The openapi does not mark it nullable, but the server
 * sends null until the node reports (and older servers omit it): both mean "no data yet". */
export type NodeView = Omit<S["NodeView"], "usage"> & { usage?: NodeUsage | null };
export type NodeUsage = S["NodeUsage"];
/** One runtime CLI as the daemon last reported it (node.runtimes); ready: sessions of it may be scheduled there. */
export type NodeRuntime = S["NodeRuntime"];
/** POST /api/nodes/{id}/recheck; stale: the node did not answer in time and clis are the previous report. */
export type NodeRecheck = Omit<S["RecheckOutputBody"], "node"> & { node: NodeView };
export type RuntimeUsage = S["RuntimeUsage"];
/** key: five_hour, weekly, weekly_opus, weekly_sonnet, weekly_model (Claude); primary, secondary (Codex). */
export type UsageWindow = S["UsageWindow"];
/** POST /api/nodes/{id}/usage/refresh; usage is null when the node never reported. */
export type UsageRefresh = Omit<S["UsageRefreshOutputBody"], "usage"> & { usage: NodeUsage | null };
export type NodeSession = Omit<S["NodeSession"], "runtime"> & { runtime?: string };
export type FeedbackView = S["FeedbackView"];
export type JobView = S["JobView"];
export type JobRunView = S["JobRunView"];
export type Enrollment = S["Enrollment"];
export type NewNodeResult = S["NewNodeOutputBody"];
export type RoleView = Omit<S["Role"], "count">;
export type RoleAgent = S["RoleAgent"];
/** The team-wide default of GET/PUT /api/roles; null: each runtime's own default. */
export type RoleDefaults = S["RoleDefaults"];
/** What a runtime supports (builtin_tools reach, its tool names, native skills), from GET/PUT /api/roles. */
export type RuntimeInfo = S["RuntimeInfo"];
/** How the threads that work by a workflow are delivered (older servers leave it out: follow). */
export type FlowDelivery = S["Flow"]["delivery"];
/** What the leads that work by a workflow do about CI (older servers leave it out: the project decides there). */
export type FlowCi = S["Flow"]["ci"];
/** A flow's last step (交付). no_delivery: it has none, the work done is the end (older servers leave it out: every flow has one). */
export type FlowEnd = { delivery?: FlowDelivery; ci?: FlowCi; no_delivery?: boolean };
export type FlowView = Omit<S["Flow"], keyof FlowEnd> & FlowEnd;
export type FlowStep = S["FlowStep"];
export type FlowEdge = S["FlowEdge"];
export type FlowDraft = Omit<S["FlowDraft"], keyof FlowEnd> & FlowEnd;
export type StepMulti = S["StepMulti"];
export type FlowTemplate = Omit<S["Template"], keyof FlowEnd> & FlowEnd;
export type RolesBody = Omit<S["RolesBody"], "roles"> & { roles: RoleView[] | null };
export type Look = S["Look"];
export type SkillView = S["Skill"];
export type SkillFile = S["File"];
export type McpServerView = S["Server"];
export type McpDraft = S["Draft"];
export type GitConnectionView = S["GitConnectionView"];
export type GitRepoView = Omit<S["GitRepoView"], "projects"> & { projects: S["ProjectRef"][] };
export type GitCredentialView = S["GitCredentialView"];
export type GitTestResult = S["GitTestResult"];
export type GitCredentialInput = S["GitCredentialInput"];
export type RepoItem = S["RepoItem"];
export type GitHubAppStatus = S["AppStatusOutputBody"];
export type AdminUserView = S["AdminUserView"];
export type AdminSettings = S["AdminSettings"];
export type AuditEntry = S["AuditEntry"];
export type SessionView = S["SessionView"];
export type APIErrorBody = S["APIError"];
export type ScheduleView = S["Schedule"];
export type ScheduleBody = S["ScheduleBody"];
export type ScheduleRunView = S["Run"];
export type ProjectUsage = S["ProjectUsage"];
export type ForwardView = S["ForwardView"];
/** Remote servers (api.md §3.9.1): never carry a credential. */
/** The server always sends arrays (Go nil slices are filled), though openapi marks them nullable. */
export type ServerView = Omit<S["ServerView"], "projects"> & { projects: S["ProjectRef"][] };
export type ServerAuth = S["ServerAuth"];
/** The used_by list is always an array (Go nil slices are filled). */
export type SshKeyView = Omit<S["SSHKeyView"], "used_by"> & { used_by: S["ServerRef"][] };
export type SshKeyCreated = SshKeyView & { private_key?: string };
export type ServerTestResult = S["ServerTestResult"];
export type GrantableRoleView = S["GrantableRoleView"];
export type ProjectServerView = { server: ServerView; roles: string[] };
export type ProjectServersView = { servers: ProjectServerView[]; available: ServerView[]; roles: GrantableRoleView[] };
export type SshAuditView = S["SSHAudit"];
export type SshAuditPage = { items: SshAuditView[]; next_cursor: string | null };

export type ThreadStatus = "queued" | "running" | "waiting" | "review" | "done" | "failed" | "paused" | "archived";
export type MainTaskStatus = "todo" | "doing" | "done";
export type TaskStatus = "pending" | "claimed" | "running" | "blocked" | "review" | "decision" | "merging" | "done" | "failed" | "cancelled";

export interface EmployeeStatusView {
  state: string;
  substate?: string;
  bubble?: string;
  bubble_kind?: string;
  task_id?: string;
  task_kind?: string;
  tier?: string;
  role?: string;
  since?: string;
  seq?: number;
  cause?: string;
}

export interface EmployeeBrief {
  id: string;
  name: string;
  tier: "coordinator" | "lead" | "member";
  role: string;
  title: string;
  runtime: Runtime;
  /** The role agent (RoleView.agents[].id) the employee runs on; '' when its runtime has no enabled agent in its role copy. */
  agent_id?: string;
  /** The model the employee's sessions run (/model, project setting, its agent's, built-in); '' = the CLI picks. */
  model?: string;
  node: { id: string; name: string; online: boolean } | null;
  look: Look;
  status: EmployeeStatusView | null;
  /** A lead's own thread; for a project member the thread of its current task, else the one it last worked in. */
  thread_no?: number | null;
  /** In a thread's member list: the member's current task is in another thread (thread_no). */
  busy_elsewhere?: boolean;
  /** Project-level member (not coordinator, lead or legacy per-thread member); absent in older data. */
  staff?: boolean;
  /** Position of the role in the team template (office desk rows). */
  sort?: number;
  /** Instance number among the role's employees (dev-2 → 2). */
  instance?: number;
}

export interface MainTaskView {
  id: string;
  pos: number;
  title: string;
  status: MainTaskStatus;
  auto_done: boolean;
  tasks_total: number;
  tasks_done: number;
}

export interface ThreadCounts {
  waiting: number;
  questions_open: number;
  approvals_open: number;
  tasks_total: number;
  tasks_done: number;
  /** Small tasks not finished yet (not done, failed or cancelled); older servers leave it out. */
  tasks_open?: number;
  /** Sub-agent runs not in a final state (queued, starting, running or interrupted); older servers leave it out. */
  runs_open?: number;
  /** Active, enabled schedules targeting the thread's lead; older servers leave it out. */
  schedules_open?: number;
  /** Merge queue entries still running; older servers leave it out. */
  merges_open?: number;
  main_total: number;
  main_done: number;
  /** Deliverables the thread published (older servers leave it out). */
  deliverables?: number;
}

export interface ThreadView {
  id: string;
  project_id: string;
  no: number;
  title: string;
  brief: string;
  status: ThreadStatus;
  queue_position: number | null;
  pause_reason: string;
  branch: string;
  /** Deprecated: bases are per repository (repos). */
  base_branch: string;
  pr_number: number | null;
  pr_url: string | null;
  pr_state: string | null;
  /** Why the last accept failed to merge (Chinese, for the user); null once accepted again, rejected or merged. */
  merge_error: S["ThreadView"]["merge_error"];
  /** Deprecated, for older clients that do not read `delivery`: `delivery.value` (or `pr` when `delivery.value` is `report`). Read `delivery.value` instead. */
  merge_policy: S["ThreadView"]["merge_policy"];
  /** Repositories the thread set a base for, branched or opened a PR in. */
  repos?: ThreadRepoView[];
  summary: string;
  auto_approve: boolean;
  opened_by: string;
  /** The parent thread of a subthread (opened by its lead with open_subthread); null or absent: top level. */
  parent_no?: number | null;
  members: EmployeeBrief[];
  main_tasks: MainTaskView[];
  counts: ThreadCounts;
  lead_last: { text: string; at: string } | null;
  cost_usd_est: number | null;
  created_at: string;
  updated_at: string;
  /** When the thread first ran (null while queued). */
  started_at?: string | null;
  /** When it reached done, failed or archived. */
  finished_at?: string | null;
  /** Latest state change, message or deliverable of the thread. */
  last_activity_at?: string;
  /** The newest deliverable the thread published. */
  latest_deliverable?: DeliverableView | null;
  /** When the user pinned it (null: not pinned); pinned threads sort first in their group. */
  pinned_at?: string | null;
  /** When the reminder the user set will fire (null: none pending). */
  remind_at?: string | null;
  /** When a reminder fired; the thread waits on the user (等你处理) until it is cleared. */
  reminded_at?: string | null;
  /** When the thread's end conditions were met and the platform reminded its lead to finish it (null: not yet; older servers leave it out). */
  finish_ready_at?: string | null;
  /** When the platform reminded the lead to go on: its round ended with the plan open and nothing to wake it (null: not; older servers leave it out). */
  stall_nudged_at?: string | null;
  /** When the lead was still stopped after that reminder: the thread waits on the user to push it (null: not; older servers leave it out). */
  stalled_at?: string | null;
  /** Background tasks (run_in_background) the lead's live session still runs; their end wakes the lead, the platform does not remind it meanwhile (older servers leave it out). */
  lead_background_tasks?: number;
  /** Who handed over the brief and the user's words it came from (null: forwarded, or older threads; older servers leave it out). */
  dispatch?: ThreadDispatch | null;
  /** A session's thread (多仓库会话): its lead is the one employee the user talks to (older servers leave it out). */
  solo?: boolean;
  /** A session's employee's latest agent session: working directory on the node and context use (null for other threads). */
  session?: ThreadSession | null;
  /** Thread lists (GET /threads, /search, /overview) cut brief, summary, lead_last.text and dispatch.source.content to 300 characters and
   * send an ended thread's members without status; true when a text was cut. GET /api/threads/{tid} is complete (older servers omit it). */
  truncated?: boolean;
  /** The thread's state in words, worked out by the server (this and the fields below: older servers leave them out). */
  phase?: ThreadPhase;
  /** When it got its current status. */
  status_since?: string;
  /** What it is for, in one sentence (the title when none was given). */
  goal?: string;
  milestone_id?: string | null;
  /** The workflows its lead works by. */
  flows?: ThreadFlow[] | null;
  /** How it is delivered, and which rule says so. */
  delivery?: ThreadDelivery;
}

export type ThreadPhase = S["ThreadPhase"];
export type ThreadFlow = S["ThreadFlow"];
export type ThreadDelivery = Omit<S["ThreadDelivery"], "ci"> & Pick<FlowEnd, "ci">;

/** ThreadView.session: the live side of a session's employee. */
export type ThreadSession = S["ThreadSession"];

/** How a thread was opened: who handed the brief (ThreadView.brief) to the lead, when, and from which of the user's words (null: none, or deleted). */
export type ThreadDispatch = Omit<S["ThreadDispatch"], "source"> & { source: DispatchSource | null };

/** The user's project-chat message a thread was opened for (attachments: same shape as meta.attachments). */
export type DispatchSource = S["DispatchSource"];

/** One repository of a thread: its base, whether the thread branch exists there, its PR. */
export interface ThreadRepoView {
  repo: string;
  base_branch: string;
  branch_created: boolean;
  pr_number: number | null;
  pr_url: string | null;
  pr_state: string;
}

export interface TaskView {
  id: string;
  thread_no: number;
  main_task_id: string | null;
  assignee: string;
  role: string;
  claimed_by: string;
  kind: string;
  instruction: string;
  status: TaskStatus;
  depends_on: string[];
  parent: string;
  priority: number;
  attempt: number;
  summary: string;
  branch: string;
  head_sha: string;
  created_at: string;
  claimed_at: string | null;
  finished_at: string | null;
  /** #93: the agent and model the task is bound to ('' = any). */
  agent?: string;
  model?: string;
}

export interface QuestionDetail {
  tool_name?: string;
  input?: Record<string, unknown>;
  title?: string;
  description?: string;
  diff?: string;
  source?: string;
  /** Lead review: the lead asked, its verdict and reason. */
  reviewer?: string;
  review?: { by: string; decision: "allow" | "deny" | "ask_user"; reason: string };
  /** Structured questions (ask_user questions[], or Claude's AskUserQuestion: via). */
  questions?: AskItem[];
  /** The user's choices, one per structured question (after answering). */
  answers?: AskAnswer[];
  via?: string;
  /** The user answered in the chat instead of on the card, and the asker closed the card (close_question). */
  answered_in_chat?: boolean;
  /** server_git_access on a standalone repo: the user allows or refuses sending its credential to the server. */
  server_git?: { server: string; repo: string; write: boolean; minutes: number };
  /** request_browser_help: the tab the employee waits in; answered `done` or `skipped` (lib/browser/browsers.ts). */
  browser?: BrowserHelp;
}

/** Which tab the user is asked to help in, and with what: login, captcha, confirm or other. */
export interface BrowserHelp extends BrowserRef {
  what: string;
}
/** A tab in one of the employees' browsers. */
export interface BrowserRef {
  browser_id: string;
  target_id: string;
}

export interface AskOption {
  label: string;
  description?: string;
  recommended?: boolean;
}

export interface AskItem {
  question: string;
  header: string;
  multi_select?: boolean;
  options: AskOption[];
}

export interface AskAnswer {
  question: string;
  header?: string;
  selected: string[];
  other?: string;
}

/** What the answer endpoint takes for one structured question. */
export interface AskChoice {
  selected: string[];
  other?: string;
}

export interface TodoItem {
  content: string;
  status: "pending" | "in_progress" | "completed";
  active_form?: string;
}

export type ConversationBrowsers = Omit<S["ConversationBrowsers"], "browsers"> & { browsers: BrowserView[] | null };
export type BrowserView = Omit<S["BrowserView"], "tabs"> & { tabs: BrowserTab[] | null };
/** asking is null while nobody waits (the schema cannot say so). */
export type BrowserTab = Omit<S["BrowserTabView"], "asking"> & { asking: S["BrowserTabView"]["asking"] | null };
export type BrowserSetup = S["BrowserSetup"];
export type ProjectBrowser = S["ProjectBrowserView"];

export interface QuestionView {
  id: string;
  /** The chat the card belongs to (answering goes through it). */
  conversation_id: string;
  thread_no: number | null;
  asker: string;
  task_id: string | null;
  audience: "lead" | "user";
  kind: "question" | "approval";
  text: string;
  options: string[];
  detail: QuestionDetail;
  blocking: boolean;
  answer: string | null;
  status: "open" | "answered" | "cancelled";
  decided_by: string | null;
  created_at: string;
  answered_at: string | null;
}

/** meta.relay: the other side is the coordinator (no number) or thread #no. */
export interface RelayMeta {
  dir: "in" | "out";
  kind: "message" | "report" | "opened";
  peer: "coordinator" | "thread";
  no?: number;
  title?: string;
  /** report: the subthread's new status. */
  status?: string;
  /** opened, in the project chat: the new subthread. */
  sub_no?: number;
  sub_title?: string;
}

export interface MessageView {
  id: string;
  role: "user" | "leader" | "employee" | "system" | "error";
  author: string;
  /** chat / note / interrupt / event (a system event, meta.event), or a chat card: todos, plan, artifact, resumed, model_switched (#143), image (screenshots an employee uploaded), relay (a message between threads or with the coordinator), browser (the first tab an employee opened). */
  kind: "chat" | "note" | "interrupt" | "event" | "todos" | "plan" | "artifact" | "resumed" | "model_switched" | "image" | "relay" | "browser";
  content: string;
  /** A user message: when the employee's session took it (absent while it waits for delivery). */
  delivered_at?: string | null;
  meta: {
    /** A browser card: the tab it opens. */
    browser?: BrowserRef;
    /** A message sent to the employee's session: its delivery id (session.send / first message). */
    msg_id?: string;
    thread_no?: number;
    /** A relay card: a message sent to (out) or received from (in) another thread or the coordinator, a subthread report, or an opened subthread. */
    relay?: RelayMeta;
    task_id?: string;
    opens_thread?: number;
    request_kind?: string;
    /** A platform note to a thread's lead: the thread looked stalled after a node daemon restart. */
    stalled?: boolean;
    /** The lead's finish(summary), written by the platform as a lead chat message when the thread finishes. */
    final_report?: boolean;
    /** A paragraph the lead / coordinator finished mid-turn (the turn went on); the turn's final text that repeats it clears it. */
    segment?: boolean;
    /** The node's id of that paragraph (session.event segment_id), also on the turn's reply it became: a streamed draft is replaced by the message with its id. */
    segment_id?: string;
    attachments?: AttachmentRef[];
    /** @ references the user put in the message (resolved into context for the employee). */
    refs?: MessageRefChip[];
    /** Chat cards: who the card is about. */
    employee?: string;
    /** kind=model_switched: the lead's / coordinator's model before and after, and how (live: same session; handoff: new session with the transcript). */
    model_switch?: SwitchedMeta;
    todos?: TodoItem[];
    deliverable?: { id: string; kind: string; title: string; url: string; hosted?: boolean; entry?: string; render?: string; version?: number };
    /** A copy in a thread chat of the user's project-chat message (forwarded). */
    forwarded_from?: ForwardedFrom;
    /** The project-chat note of a forward. */
    forwarded_to?: { no: number; count: number; created: boolean; by: "user" | "coordinator"; message_ids: number[] };
    /** kind=image: the title the employee gave the screenshots. */
    title?: string;
    /** A platform line about a schedule an agent set or cancelled (schedule_* tools). */
    schedule_note?: boolean;
    schedule_id?: string;
    /** The line of a schedule just set: the user can undo it from there. */
    schedule_undo?: boolean;
    /** A platform line's message (key + params, web i18n); content is its Chinese. */
    text?: ServerText;
    /** #105: a system event (kind=event): what the platform wrote into the conversation, drawn as one compact line. */
    event?: EventMeta;
    /** A platform post on the user's behalf (scheduled task); kept on system events and on rows from before them. */
    system_post?: boolean;
    schedule_name?: string;
    /** Who a platform message was delivered to. */
    to?: string;
    deliverable_id?: string;
  };
  created_at: string;
  /** Client only: a message the user sent that the server has not confirmed yet (api/pending.ts). */
  local?: { key: string; status: "sending" | "failed"; error?: string };
}

/** meta.event of a system event (server core.SystemEvent). */
export type EventType = "schedule" | "wake" | "thread_status" | "answer" | "task" | "agent" | "check" | "comment" | "brief" | "question" | "permission" | "notice";

export interface EventMeta {
  type: EventType;
  /** One line written where the message was made (never parsed from content). */
  title: string;
  /** thread_status: running / review / done / failed …; task: done / failed / cancelled / blocked / rejected; agent: completed / failed / cancelled / timed_out; schedule / wake: late. */
  status?: string;
  /** The user's words: a deliverable comment, a card answer. */
  quote?: string;
  ref?: EventRef;
  /** Rows backfilled by migration 00730 keep what they were. */
  legacy_role?: string;
  legacy_kind?: string;
  legacy_author?: string;
}

/** What a system event links to. */
export interface EventRef {
  thread_no?: number;
  schedule_id?: string;
  task_id?: string;
  question_id?: string;
  deliverable_id?: string;
  /** agent: the run's handle (a17). */
  agent?: string;
}

/** One @ reference of a sent message (meta.refs). */
export interface MessageRefChip {
  kind: "file" | "thread" | "deliverable" | "memory";
  label: string;
  repo?: string;
  path?: string;
  ref?: string;
  no?: number;
  id?: string;
  name?: string;
}

/** An image attached to a message (meta.attachments); served at /api/attachments/{id}. */
export interface AttachmentRef {
  id: string;
  name: string;
  content_type: string;
  size: number;
  /** Set when the attachment's retention ran out (its bytes are gone; the API answers 410). */
  expired?: boolean;
}

export type AttachmentView = S["AttachmentView"];

export interface MailView {
  id: string;
  sender: string;
  recipient: string;
  body: string;
  created_at: string;
}

export interface ActivityView {
  thread_no?: number | null;
  employee: string;
  text: string;
  /** The line as a message (key + params, web i18n); absent on older lines. */
  msg?: ServerText | null;
  at: string;
}

export interface DeliverableView {
  id: string;
  project_id: string;
  thread_no: number | null;
  kind: string;
  title: string;
  url: string;
  detail: {
    summary?: string;
    state?: string;
    version?: number;
    author?: string;
    /** Files published with publish_file and hosted by the console (GET /api/deliverables/{id}/files). */
    hosted?: boolean;
    entry?: string;
    render?: DeliverableRender;
    files?: number;
    [key: string]: unknown;
  };
  published_by: string;
  created_at: string;
  updated_at: string;
}

export type DeliverableRender = "html" | "markdown" | "image" | "pdf" | "text";

export interface DeliverableFile {
  path: string;
  content_type: string;
  size: number;
  sha256: string;
}

export interface DeliverableVersion {
  version: number;
  files: number;
  size: number;
  published_by: string;
  /** Thread number of the employee who published this version (absent for the user and older versions). */
  publisher_thread_no?: number;
  created_at: string;
}

/** One version of a hosted deliverable with a short-lived signed URL. */
export interface DeliverableFiles {
  deliverable_id: string;
  version: number;
  versions: DeliverableVersion[];
  entry: string;
  render: DeliverableRender;
  files: DeliverableFile[];
  base_url: string;
  entry_url: string;
  expires_at: string;
  /** Files are served from their own origin (AGENT_TEAMS_ARTIFACT_ORIGIN). */
  isolated: boolean;
}

export interface DeliverableComment {
  id: string;
  version: number | null;
  text: string;
  sent_to: string;
  created_at: string;
  /** Files sent with the comment (expired ones carry expired). */
  attachments?: AttachmentRef[] | null;
}

export interface MergeEntryView {
  id: string;
  thread_no: number;
  task_id: string;
  employee: string;
  repo?: string;
  head_branch: string;
  status: string;
  attempts: number;
  error: string;
  created_at: string;
  updated_at: string;
}

export interface CheckView {
  name: string;
  status: string;
  conclusion: string | null;
  url: string;
  summary: string;
}

export interface Page<T> {
  items: T[];
  next_cursor: string | null;
}

export interface CoordinatorView {
  conversation_id: string;
  employee: EmployeeBrief;
  session_state: string;
}

export interface WaitingView {
  questions: QuestionView[];
  reviews: ThreadView[];
  /** Everything that waits on the user, newest first (older servers leave it out). */
  items?: WaitingItem[] | null;
}

// The redesign (thread #175, docs/v2/redesign.md): project home, milestones, observer, inbox.
/** browser: the tab, when it is a request for help in one (the server's field is on its way into the schema, #191). */
export type WaitingItem = S["WaitingItem"] & { browser?: BrowserHelp | null };
export type WaitingList = S["WaitingList"];
export type Milestone = S["Milestone"];
/** The lists of the home, the milestones and the observer are always arrays (Go nil slices are filled), though openapi marks them nullable. */
export type MilestoneList = Omit<S["MilestoneList"], "items"> & { items: Milestone[] };
export type ThreadBatchResult = S["ThreadBatchResult"];
export type BatchAction = S["ThreadBatchInputBody"]["action"];
export type MilestonesBrief = S["MilestonesBrief"];
export type MilestoneInput = S["MilestoneItem"];
export type ProjectHome = {
  project: ProjectView;
  waiting: WaitingItem[];
  milestones: MilestoneList;
  threads: ThreadView[];
  changes: ProjectChanges;
  findings: Finding[];
  recent_deliverables: DeliverableView[];
};
export type FeedEntry = S["FeedEntry"];
export type FeedPage = S["FeedPage"];
export type ProjectChanges = Omit<S["ProjectChanges"], "items"> & { items: FeedEntry[] };
export type ObserverView = Omit<S["Observer"], "findings" | "digests" | "check" | "latest"> & { check: ObserverCheck | null; latest: ObserverCheck | null; findings: Finding[]; digests: ProjectDigest[] };
export type Finding = S["Finding"];
export type ObserverCheck = Omit<S["ObserverCheck"], "items"> & { items: GoalItem[] };
export type GoalItem = Omit<S["GoalItem"], "threads"> & { threads: number[] };
export type ProjectDigest = S["ProjectDigest"];

/** orchapi.NodeBrief (office snapshot, overview). */
export interface NodeBrief {
  id: string;
  name: string;
  online: boolean;
  isolation?: string;
  active_sessions: number;
  parked_sessions: number;
  queued: number;
  slots: number;
}

export interface OverviewView {
  project: ProjectView;
  threads: ThreadView[];
  waiting: WaitingView;
  recent_deliverables: DeliverableView[];
  memory: MemoryBrief[];
  usage_7d: { cost_usd_est: number | null; by_day: { day: string; cost_usd_est: number }[] };
  nodes: NodeBrief[];
}

export interface OfficeEmployeeView extends EmployeeBrief {
  thread_no?: number | null;
}
export type AgentRunUsage = S["AgentRunUsage"];
export type AgentTimelineItem = S["AgentRunTimelineItem"];
export type AgentTimelineKind = AgentTimelineItem["kind"];
export type AgentRunView = S["AgentRunView"];
export type AgentRunDetailView = S["AgentRunDetail"];
export type AgentRunEntryView = S["AgentRunEntry"];
export type AgentChangedFile = S["AgentRunDiffFile"];
export type AgentRunFilesView = S["AgentRunFiles"];
export type ProjectAgentsPage = S["ProjectAgentRunList"];
export type AgentStatsByDef = S["AgentDefStats"];
export type AgentStatsByThread = S["AgentThreadStats"];
export type ProjectAgentStatsView = S["ProjectAgentStats"];

export interface OfficeSnapshot {
  threads: ThreadView[];
  employees: OfficeEmployeeView[];
  nodes: NodeBrief[];
  runs?: AgentRunView[] | null;
  last_event_id: number;
}

export interface EmployeeCard extends EmployeeBrief {
  recent_activity: ActivityView[];
  session: { state: string; node: string | null } | null;
}

export interface ThreadDetail extends ThreadView {
  messages?: MessageView[];
  questions?: QuestionView[];
}

export interface SearchResult {
  threads: ThreadView[];
  messages: (MessageView & { conversation_id?: string })[];
  tasks: TaskView[];
  deliverables: DeliverableView[];
}

// System notifications (thread #135): the user's settings, their push devices and the admin's APNs config.
export type NotificationKind = keyof S["Types"];
export type NotificationTypes = S["Types"];
export type NotificationDND = S["DND"];
export type NotificationSettings = S["Prefs"];
export type MyNotificationsView = S["NotificationSettings"];
export type PushDeviceInput = S["DeviceInput"];
export type PushPlatform = PushDeviceInput["platform"];
export type PushDeviceView = S["DeviceView"];
export type NotificationTestResult = S["TestResult"];
export type PushAdminView = S["PushAdmin"];
export type PushAdminInput = S["PushAdminInput"];

/** The user stream's `notification` frame: show, take back, or only move the unread badge. */
export interface NotificationEventFrame {
  op: "send" | "dismiss" | "badge";
  id?: string;
  tag?: string;
  kind?: NotificationKind | "test";
  title?: string;
  body?: string;
  url?: string;
  project_id?: string;
  thread_no?: number | null;
  unread_total?: number;
}
