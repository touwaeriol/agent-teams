// SSE frames (api.md §1) written straight into the vue-query cache, so every
// page that shows a thread, message, task or question updates in place.
import type { QueryClient, QueryKey } from "@tanstack/vue-query";
import { service } from "@/lib/browser/service";
import type { Notice } from "@/lib/inAppToasts";
import { liveWrite, streamReset } from "@/lib/liveCache";
import { isWorking } from "@/lib/live";
import { dropDraftsOf, settleDraft, takeDelta, type MessageDelta } from "@/lib/liveDeltas";
import { byPinThenNo } from "@/lib/threadList";
import { withMessage } from "@/lib/turns";
import { fetchThread, keys, type MessagePages } from "./queries";
import type {
  ActivityView,
  CoordinatorView,
  DeliverableView,
  EmployeeBrief,
  EmployeeStatusView,
  MailView,
  MainTaskView,
  MergeEntryView,
  MessageView,
  OfficeSnapshot,
  Page,
  QuestionView,
  TaskView,
  ThreadDetail,
  ThreadView,
  TurnView,
} from "./views";

export const PROJECT_EVENTS = [
  "message",
  "message_delta",
  "thread",
  "main_task",
  "task",
  "agent_run",
  "question",
  "mail",
  "activity",
  "status",
  "deliverable",
  "merge",
  "memory",
  "session_controls",
  "conversation_model",
  "node",
  "context",
  "schedule",
  "milestones",
  "observer",
  "browser",
  "reset",
] as const;
export type ProjectEventType = (typeof PROJECT_EVENTS)[number];

export const USER_EVENTS = ["project", "feed", "node", "memory", "notice", "notification", "reset"] as const;

export interface StatusFrame {
  seq: number;
  at: string;
  employee: { id: string; name?: string; thread_no?: number | null } | string;
  status: EmployeeStatusView;
}

export const STATUS_LOG_LIMIT = 500;

/** Inserts or replaces by id, keeping order (new items go last). */
export function upsert<T extends { id: string }>(list: T[] | undefined, item: T): T[] {
  const items = list ?? [];
  const i = items.findIndex((x) => x.id === item.id);
  if (i < 0) return [...items, item];
  const next = items.slice();
  next[i] = item;
  return next;
}

/** Appends a message to the newest page; one already there is replaced in place (a chat card that was updated, a message delivered). */
export function appendMessage(data: MessagePages | undefined, message: MessageView): MessagePages | undefined {
  if (!data || data.pages.length === 0) return data;
  const old = data.pages.flatMap((p) => p.items).find((m) => m.id === message.id);
  if (old && old.content === message.content && old.delivered_at === message.delivered_at && JSON.stringify(old.meta) === JSON.stringify(message.meta))
    return data;
  if (old)
    return { ...data, pages: data.pages.map((p) => ({ ...p, items: p.items.map((m) => (m.id === message.id ? message : m)) })) };
  const [first, ...rest] = data.pages;
  return { ...data, pages: [{ ...first, items: [...first.items, message] }, ...rest] };
}

function appendPaged<T extends object>(page: Page<T> | undefined, item: T): Page<T> | undefined {
  if (!page) return page;
  const id = (x: object) => ("id" in x ? (x as { id: unknown }).id : undefined);
  if (id(item) !== undefined && page.items.some((x) => id(x) === id(item))) return page;
  return { ...page, items: [...page.items, item] };
}

/** Thread no of the project: from its list, or the full view of a thread opened before the list arrived (useThreadByNo). */
function threadOf(qc: QueryClient, pid: string, no: number | null | undefined): ThreadView | undefined {
  if (no === null || no === undefined) return undefined;
  const listed = qc.getQueryData<ThreadView[]>(keys.threads(pid))?.find((t) => t.no === no);
  const tid = listed ? undefined : qc.getQueryData<string>(keys.threadNo(pid, no));
  return listed ?? (tid ? qc.getQueryData<ThreadDetail>(keys.thread(tid)) : undefined);
}

/** The conversation a thread number belongs to: the thread (cid = tid) or the coordinator. */
function conversationOf(qc: QueryClient, pid: string, no: number | null | undefined): string | undefined {
  if (no === null || no === undefined) return qc.getQueryData<CoordinatorView>(keys.coordinator(pid))?.conversation_id;
  return threadOf(qc, pid, no)?.id;
}

/** Rewrites one thread in the project list and in its own query (live events, optimistic updates). */
export function patchThread(qc: QueryClient, pid: string, tid: string, patch: (t: ThreadView) => ThreadView) {
  liveWrite<ThreadView[]>(qc, keys.threads(pid), (list) => list?.map((t) => (t.id === tid ? patch(t) : t)));
  liveWrite<ThreadDetail>(qc, keys.thread(tid), (t) => (t ? { ...t, ...patch(t) } : t));
}

function onMessage(qc: QueryClient, _pid: string, d: { conversation_id: string; message: MessageView }) {
  settleDraft(d.conversation_id, d.message.meta?.segment_id);
  liveWrite<MessagePages>(qc, keys.messages(d.conversation_id), (data) => appendMessage(data, d.message));
  liveWrite<TurnView[]>(qc, keys.turns(d.conversation_id), (list) => withMessage(list, d.message));
}

/** A coordinator's or lead's words as they are written: a draft at the end of its chat (lib/liveDeltas.ts). */
function onMessageDelta(qc: QueryClient, pid: string, d: MessageDelta) {
  const cid = d.thread_id ?? conversationOf(qc, pid, null);
  if (cid) takeDelta(cid, d);
}

/** A deleted thread leaves every list; its own queries are dropped. */
export function onThreadDeleted(qc: QueryClient, pid: string, d: { id: string; no: number }) {
  liveWrite<ThreadView[]>(qc, keys.threads(pid), (list) => list?.filter((t) => t.id !== d.id));
  liveWrite<OfficeSnapshot>(qc, keys.office(pid), (s) => (s ? { ...s, threads: s.threads.filter((t) => t.id !== d.id) } : s));
  qc.removeQueries({ queryKey: keys.thread(d.id) });
  qc.invalidateQueries({ queryKey: keys.waiting(pid) });
  qc.invalidateQueries({ queryKey: keys.myWaiting });
  qc.invalidateQueries({ queryKey: keys.overview(pid) });
  qc.invalidateQueries({ queryKey: keys.home(pid) });
  qc.invalidateQueries({ queryKey: keys.milestones(pid) });
  qc.invalidateQueries({ queryKey: keys.allDeliverables(pid) });
}

function onThread(qc: QueryClient, pid: string, d: { thread?: ThreadView; deleted?: { id: string; no: number } }) {
  if (d.deleted) return onThreadDeleted(qc, pid, d.deleted);
  if (!d.thread) return;
  const thread = d.thread;
  liveWrite<ThreadView[]>(qc, keys.threads(pid), (list) => list && [...upsert(list, thread)].sort(byPinThenNo));
  liveWrite<ThreadDetail>(qc, keys.thread(thread.id), (t) => (t ? { ...t, ...thread } : t));
  liveWrite<OfficeSnapshot>(qc, keys.office(pid), (s) => (s ? { ...s, threads: upsert(s.threads, thread) } : s));
  refreshWaiting(qc, pid);
}

function onMainTask(qc: QueryClient, pid: string, d: { thread_no: number; main_tasks: MainTaskView[] }) {
  const t = threadOf(qc, pid, d.thread_no);
  if (t) patchThread(qc, pid, t.id, (x) => ({ ...x, main_tasks: d.main_tasks }));
}

const later = new WeakMap<QueryClient, Map<string, ReturnType<typeof setTimeout>>>();

/** Runs fn once at the end of a window of ms per (client, id): a burst of calls is one run (trailing). */
export function throttled(qc: QueryClient, id: string, ms: number, fn: () => void): void {
  let due = later.get(qc);
  if (!due) later.set(qc, (due = new Map()));
  if (due.has(id)) return;
  const pending = due;
  pending.set(
    id,
    setTimeout(() => {
      pending.delete(id);
      fn();
    }, ms),
  );
}

/** Invalidates key at the end of the current window of ms (one is already due: nothing). */
export function invalidateSoon(qc: QueryClient, key: QueryKey, ms: number): void {
  throttled(qc, JSON.stringify(key), ms, () => qc.invalidateQueries({ queryKey: key }));
}

/** At most one office snapshot refetch per project in this window (trailing): a burst of task events is one fetch. */
export const OFFICE_REFRESH_MS = 750;
/** The same for the waiting list, the overview and the home, which thread and question events make stale. */
export const WAITING_REFRESH_MS = 400;

/** Refetches the project's office snapshot (and open history/stats tabs) at the end of the current window. */
export function refreshOffice(qc: QueryClient, pid: string) {
  invalidateSoon(qc, keys.office(pid), OFFICE_REFRESH_MS);
  invalidateSoon(qc, keys.projectAllAgents(pid), OFFICE_REFRESH_MS);
  invalidateSoon(qc, keys.projectAllAgentStats(pid), OFFICE_REFRESH_MS);
}

const refreshHome = (qc: QueryClient, pid: string) => invalidateSoon(qc, keys.home(pid), WAITING_REFRESH_MS);

/** Refetches what thread and question events make stale but do not carry: the waiting list, milestones, the overview and the home. */
function refreshWaiting(qc: QueryClient, pid: string) {
  invalidateSoon(qc, keys.waiting(pid), WAITING_REFRESH_MS);
  invalidateSoon(qc, keys.myWaiting, WAITING_REFRESH_MS);
  invalidateSoon(qc, keys.milestones(pid), WAITING_REFRESH_MS);
  refreshHome(qc, pid);
  invalidateSoon(qc, keys.overview(pid), WAITING_REFRESH_MS);
}

/**
 * A task changed: its thread's task list, the thread's counts in the project list and its own
 * query (the frame carries them; tasks_open decides 进行中 vs 等你处理), and the office (the board
 * shows the project queue). Older servers send no counts: those stay until the next thread frame.
 */
function onTask(qc: QueryClient, pid: string, d: { thread_no: number; task: TaskView; counts?: ThreadView["counts"] }) {
  const t = threadOf(qc, pid, d.thread_no);
  if (t) liveWrite<TaskView[]>(qc, keys.tasks(t.id), (list) => (list ? upsert(list, d.task) : list));
  if (t && d.counts) {
    const counts = d.counts;
    patchThread(qc, pid, t.id, (x) => ({ ...x, counts: { ...x.counts, ...counts } }));
  }
  refreshOffice(qc, pid);
}

/** An open run detail follows tool calls and output at most this often (activity and agent_run bursts). */
export const AGENT_DETAIL_REFRESH_MS = 400;

/** Refetches one run's detail (an open session pane) at the end of the current window; its files stay. */
export function refreshAgentDetail(qc: QueryClient, tid: string, handle: string) {
  const key = keys.agent(tid, handle);
  throttled(qc, JSON.stringify(key), AGENT_DETAIL_REFRESH_MS, () => qc.invalidateQueries({ queryKey: key, exact: true }));
}

/** A sub-agent run changed status (#119): refetch the thread's panel and that run. */
function onAgentRun(qc: QueryClient, pid: string, d: { thread_id: string; handle: string }) {
  void qc.invalidateQueries({ queryKey: keys.agents(d.thread_id) });
  refreshOffice(qc, pid);
}

function onQuestion(qc: QueryClient, pid: string, d: { thread_no?: number | null; question: QuestionView }) {
  const cid = conversationOf(qc, pid, d.thread_no ?? d.question.thread_no);
  if (cid) liveWrite<QuestionView[]>(qc, keys.questions(cid), (list) => (list ? upsert(list, d.question) : list));
  const t = threadOf(qc, pid, d.thread_no ?? d.question.thread_no);
  if (t) liveWrite<ThreadDetail>(qc, keys.thread(t.id), (x) => (x?.questions ? { ...x, questions: upsert(x.questions, d.question) } : x));
  invalidateSoon(qc, keys.waiting(pid), WAITING_REFRESH_MS);
  invalidateSoon(qc, keys.myWaiting, WAITING_REFRESH_MS);
  refreshHome(qc, pid);
}

/** Milestones were split, edited, confirmed or done: their lists, and the progress on the projects' cards. */
function onMilestones(qc: QueryClient, pid: string) {
  invalidateSoon(qc, keys.milestones(pid), WAITING_REFRESH_MS);
  refreshWaiting(qc, pid);
  invalidateSoon(qc, keys.projects, WAITING_REFRESH_MS);
}

function onObserver(qc: QueryClient, pid: string) {
  invalidateSoon(qc, keys.observer(pid), WAITING_REFRESH_MS);
  refreshHome(qc, pid);
}

/** A burst of page loads and employees' steps is one fetch. */
export const BROWSER_REFRESH_MS = 400;

/** A browser, its tabs or the project's settings changed. The project's browser is in every task: without a conversation all of them are stale. */
function onBrowser(qc: QueryClient, pid: string, d: { conversation_id?: string } | undefined) {
  service.heard();
  invalidateSoon(qc, keys.projectBrowser(pid), BROWSER_REFRESH_MS);
  if (d?.conversation_id) return invalidateSoon(qc, keys.browsers(d.conversation_id), BROWSER_REFRESH_MS);
  throttled(qc, "browsers", BROWSER_REFRESH_MS, () => qc.invalidateQueries({ predicate: ({ queryKey: [scope, , kind] }) => scope === "c" && kind === "browsers" }));
}

function onMail(qc: QueryClient, pid: string, d: { thread_no: number; mail: MailView }) {
  const t = threadOf(qc, pid, d.thread_no);
  if (t) liveWrite<Page<MailView>>(qc, keys.mail(t.id), (p) => appendPaged(p, d.mail));
}

function onActivity(qc: QueryClient, pid: string, d: ActivityView) {
  const t = threadOf(qc, pid, d.thread_no);
  if (t) liveWrite<Page<ActivityView>>(qc, keys.activity(t.id), (p) => appendPaged(p, d));
  if (t) liveWrite<Page<ActivityView>>(qc, keys.actorActivity(t.id, d.employee), (p) => appendPaged(p, d));
  // A sub-agent's tool call or output: its open detail (office pane, run drawer) scrolls on.
  if (t && qc.getQueryData(keys.agent(t.id, d.employee)) !== undefined) refreshAgentDetail(qc, t.id, d.employee);
}

function employeeId(frame: StatusFrame): string {
  return typeof frame.employee === "string" ? frame.employee : frame.employee.id;
}

/**
 * A member of thread no after a status frame: its status and, when the frame names its thread,
 * where it works (busy_elsewhere: it holds a task in another thread).
 */
export function memberAfter(m: EmployeeBrief, d: StatusFrame, no: number): EmployeeBrief {
  if (m.id !== employeeId(d)) return m;
  const at = typeof d.employee === "string" ? undefined : d.employee.thread_no;
  if (at === undefined) return { ...m, status: d.status };
  return { ...m, status: d.status, thread_no: at, busy_elsewhere: !!d.status.task_id && at !== null && at !== no };
}

function onStatus(qc: QueryClient, pid: string, d: StatusFrame) {
  const id = employeeId(d);
  if (!isWorking(d)) dropDraftsOf(id);
  for (const t of qc.getQueryData<ThreadView[]>(keys.threads(pid)) ?? []) {
    if (!t.members.some((m) => m.id === id)) continue;
    const after = (m: EmployeeBrief) => memberAfter(m, d, t.no);
    patchThread(qc, pid, t.id, (x) => ({ ...x, members: x.members.map(after) }));
    liveWrite<ThreadView["members"]>(qc, keys.members(t.id), (list) => list?.map(after));
  }
  // The coordinator chat's progress line and stop button read the coordinator view.
  liveWrite<CoordinatorView>(qc, keys.coordinator(pid), (c) => (c ? coordinatorAfterStatus(c, d) : c));
  // The office draws leads and the coordinator from its snapshot: bubbles and typing follow each frame.
  liveWrite<OfficeSnapshot>(qc, keys.office(pid), (s) => (s ? officeAfterStatus(s, d) : s));
  liveWrite<StatusFrame[]>(qc, statusLogKey(pid), (log) => [...(log ?? []), d].slice(-STATUS_LOG_LIMIT));
}

/** The coordinator view after a status frame: its status when the frame is the coordinator's. */
export function coordinatorAfterStatus(c: CoordinatorView, d: StatusFrame): CoordinatorView {
  return c.employee.id === employeeId(d) ? { ...c, employee: { ...c.employee, status: d.status } } : c;
}

/** The office snapshot after a status frame: that employee's status (and thread, when the frame names it). */
export function officeAfterStatus(s: OfficeSnapshot, d: StatusFrame): OfficeSnapshot {
  const id = employeeId(d);
  if (!s.employees.some((e) => e.id === id)) return s;
  const at = typeof d.employee === "string" ? undefined : d.employee.thread_no;
  return {
    ...s,
    employees: s.employees.map((e) => (e.id !== id ? e : at === undefined ? { ...e, status: d.status } : { ...e, status: d.status, thread_no: at })),
  };
}

export const statusLogKey = (pid: string) => ["p", pid, "status-log"] as const;

function onMerge(qc: QueryClient, pid: string, d: { thread_no: number; entry: MergeEntryView }) {
  const t = threadOf(qc, pid, d.thread_no);
  if (t) liveWrite<MergeEntryView[]>(qc, keys.mergeQueue(t.id), (list) => (list ? upsert(list, d.entry) : list));
  refreshOffice(qc, pid);
}

/** A memory file was written or deleted: refetch the list, the open files and the overview box. */
function onMemory(qc: QueryClient, pid: string, _d: { op: "write" | "delete"; name: string }) {
  qc.invalidateQueries({ queryKey: keys.memory(pid) });
  qc.invalidateQueries({ queryKey: keys.overview(pid) });
}

function onSessionControls(qc: QueryClient, pid: string, _d: { thread_id: string; applied: boolean; error?: string }) {
  qc.invalidateQueries({ queryKey: keys.sessionControls(pid) });
}

/** A lead's or coordinator's model changed (a switch, its node's answer, a session that ended): refetch that conversation's model. */
function onConversationModel(qc: QueryClient, _pid: string, d: { conversation_id?: string }) {
  if (d?.conversation_id) qc.invalidateQueries({ queryKey: keys.conversationModel(d.conversation_id) });
}

type DeliverableList = { items?: DeliverableView[] | null };

/** Hosted lone images: lists asked with no_images leave them out. */
const loneImage = (d: DeliverableView) => d.detail?.hosted === true && d.detail?.render === "image";

/** Replaces the deliverable in place, or puts a new one first (lists are newest first). */
function upsertNewest(page: DeliverableList | undefined, d: DeliverableView): DeliverableList | undefined {
  if (!page) return page;
  const items = page.items ?? [];
  return { ...page, items: items.some((x) => x.id === d.id) ? upsert(items, d) : [d, ...items] };
}

/**
 * Whether a cached deliverable list (under keys.allDeliverables) takes d as it is: true / false, or
 * "refetch" when it filters by a search the page cannot evaluate. Keys: [p, pid, deliverables, kind | #ids | #thread, …].
 */
function listTakes(key: QueryKey, d: DeliverableView): boolean | "refetch" {
  const [, , , kind, arg, noImages] = key;
  if (kind === "#ids") return String(arg).split(",").includes(d.id);
  if (kind === "#thread") return arg === d.thread_no && !loneImage(d);
  if (arg) return "refetch";
  return (!kind || kind === d.kind) && !(noImages && loneImage(d));
}

/** The library's 已使用 (storage_bytes) comes with the unfiltered lists: refetched at most this often. */
export const STORAGE_REFRESH_MS = 2000;

const isMainList = (key: QueryKey) => !key[3] && !key[4];

/** What a deliverable frame does to one cached list: drop the id, take the item, or refetch (a search). */
function changeList(qc: QueryClient, key: QueryKey, item: DeliverableView, deleted: boolean) {
  if (deleted) return liveWrite<DeliverableList>(qc, key, (page) => page && { ...page, items: (page.items ?? []).filter((x) => x.id !== item.id) });
  const takes = listTakes(key, item);
  if (takes === "refetch") return qc.invalidateQueries({ queryKey: key, exact: true });
  if (takes) liveWrite<DeliverableList>(qc, key, (page) => upsertNewest(page, item));
}

/**
 * A deliverable was published, changed or deleted ({deliverable: {id}, op: "delete"}): written into
 * (or dropped from) every cached list it belongs in, and its files refetch (a missed frame is covered by
 * the newest version in the files' key); the unfiltered lists also refetch their 已使用.
 */
function onDeliverable(qc: QueryClient, pid: string, d: { deliverable?: DeliverableView; op?: "delete" }) {
  const item = d?.deliverable;
  if (!item?.id) return qc.invalidateQueries({ queryKey: keys.allDeliverables(pid) });
  qc.invalidateQueries({ queryKey: keys.deliverableFilesAll(item.id) });
  for (const [key] of qc.getQueriesData({ queryKey: keys.allDeliverables(pid) })) {
    changeList(qc, key, item, d.op === "delete");
    if (isMainList(key)) invalidateSoon(qc, key, STORAGE_REFRESH_MS);
  }
  invalidateSoon(qc, keys.overview(pid), WAITING_REFRESH_MS);
  refreshHome(qc, pid);
}

/** A schedule was created, changed, ended or deleted (by an agent, a run or the page): refetch the list. */
function onSchedule(qc: QueryClient, pid: string) {
  qc.invalidateQueries({ queryKey: keys.schedules(pid) });
}

function onNode(qc: QueryClient, pid: string) {
  qc.invalidateQueries({ queryKey: keys.nodes });
  refreshOffice(qc, pid);
}

function onReset(qc: QueryClient, pid: string) {
  streamReset(pid);
  qc.invalidateQueries({ queryKey: keys.projectScope(pid) });
  qc.invalidateQueries({ queryKey: ["t"] });
  qc.invalidateQueries({ queryKey: ["c"] });
}

/** Project event context (api.md §1.1): a session's context breakdown was stored, or a refresh failed. */
export interface ContextEvent {
  thread_no: number;
  conversation_id: string;
  session_id: string;
  reason: "turn" | "refresh";
  refresh_id?: string;
  error?: string;
  /** Absent when nothing was stored (an error, or a refresh older than the stored breakdown). */
  updated_at?: string;
}

/** A burst of stored breakdowns for one session is one thread fetch. */
export const CONTEXT_REFRESH_MS = 1000;

/** Fetches the thread again and copies its session (context_used/max) into the project list. */
function refreshSession(qc: QueryClient, pid: string, tid: string) {
  throttled(qc, `session:${tid}`, CONTEXT_REFRESH_MS, () =>
    qc
      .fetchQuery({ queryKey: keys.thread(tid), queryFn: () => fetchThread(tid), staleTime: 0 })
      .then((t) => patchThread(qc, pid, tid, (x) => ({ ...x, session: t.session })))
      .catch(() => undefined),
  );
}

function onContext(qc: QueryClient, pid: string, d: ContextEvent) {
  if (!d?.conversation_id) return;
  liveWrite<ContextEvent>(qc, keys.contextEvent(d.conversation_id), () => d);
  qc.invalidateQueries({ queryKey: keys.contextDetail(d.conversation_id) });
  // A stored breakdown also rewrote the session's totals (context_used/max), which the bar above the
  // categories reads from the thread: refetch that one thread, not the whole list.
  if (d.updated_at) refreshSession(qc, pid, d.conversation_id);
}

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Handler = (qc: QueryClient, pid: string, data: any) => void;

const HANDLERS: Partial<Record<ProjectEventType, Handler>> = {
  message: onMessage,
  message_delta: onMessageDelta,
  thread: onThread,
  main_task: onMainTask,
  task: onTask,
  agent_run: onAgentRun,
  question: onQuestion,
  mail: onMail,
  activity: onActivity,
  status: onStatus,
  deliverable: onDeliverable,
  merge: onMerge,
  memory: onMemory,
  session_controls: onSessionControls,
  conversation_model: onConversationModel,
  node: onNode,
  context: onContext,
  schedule: onSchedule,
  milestones: onMilestones,
  observer: onObserver,
  browser: onBrowser,
  reset: onReset,
};

/** Applies one project SSE frame to the cache. Unknown types are ignored. */
export function applyProjectEvent(qc: QueryClient, pid: string, type: string, data: unknown): void {
  HANDLERS[type as ProjectEventType]?.(qc, pid, data);
}

/** A user "project" frame saying only that a project's waiting count may have changed (#92): no count, refetch the list. */
const isWaitingSignal = (type: string, data: unknown) => type === "project" && (data as { op?: string } | undefined)?.op === "waiting";

/** Applies one user SSE frame (`/api/events`). Returns the notice to show, if any. */
export function applyUserEvent(qc: QueryClient, type: string, data: unknown): Notice | undefined {
  const pid = (data as { project_id?: string | null } | undefined)?.project_id;
  if (pid) refreshHome(qc, pid);
  if (isWaitingSignal(type, data)) {
    invalidateSoon(qc, keys.projects, WAITING_REFRESH_MS);
    invalidateSoon(qc, keys.myWaiting, WAITING_REFRESH_MS);
    if (pid) invalidateSoon(qc, keys.waiting(pid), WAITING_REFRESH_MS);
    return undefined;
  }
  if (type === "feed" || type === "reset") invalidateSoon(qc, keys.myFeed, WAITING_REFRESH_MS);
  if (type === "project" || type === "reset") {
    qc.invalidateQueries({ queryKey: keys.projects });
    invalidateSoon(qc, keys.myWaiting, WAITING_REFRESH_MS);
  }
  if (type === "project" && pid) qc.invalidateQueries({ queryKey: keys.project(pid) });
  if (type === "reset") qc.invalidateQueries({ queryKey: ["project"] });
  if (type === "node" || type === "reset") qc.invalidateQueries({ queryKey: keys.nodes });
  if (type === "memory" || type === "reset") qc.invalidateQueries({ queryKey: keys.userMemory });
  if (type === "notice") return data as Notice;
  return undefined;
}
