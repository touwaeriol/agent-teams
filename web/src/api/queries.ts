// vue-query composables over the API client. Query keys live in `keys` (same arrays as
// web/src/api/queries.ts) so the SSE layer (events.ts) and mutations update exactly the same
// cache entries. Arguments are MaybeRefOrGetter: pass a ref, a getter or a plain value.
import { useInfiniteQuery, useQueries, useQuery, useQueryClient, type InfiniteData, type QueryClient } from "@tanstack/vue-query";
import { computed, toValue, type MaybeRefOrGetter } from "vue";
import { batchById } from "@/lib/batch";
import { service } from "@/lib/browser/service";
import { threadPRs } from "@/lib/present";
import { LIVE_MAX_MS, liveStaleTime, type AnyQuery } from "@/lib/liveCache";
import { apiUrl } from "@/lib/runtimeOrigin";
import { ApiError, client, list, unwrap } from "./client";
import type {
  AdminSettings,
  ConversationBrowsers,
  DeliverableView,
  FeedPage,
  GitCredentialView,
  GitRepoView,
  MessageView,
  MilestoneList,
  NodeSession,
  ObserverView,
  OfficeSnapshot,
  Page,
  ProjectAgentsPage,
  ProjectHome,
  ProjectServersView,
  RolesBody,
  RoleView,
  ServerView,
  SshKeyView,
  SshAuditPage,
  ThreadDetail,
  ThreadView,
  UserView,
} from "./views";

type Arg<T = string> = MaybeRefOrGetter<T>;

export interface ProjectAgentsFilter {
  def_name?: string;
  thread_no?: number;
  status?: string;
  limit?: number;
}

/** Filters of the SSH access log (api.md §3.9.1); empty values do not filter. */
export interface AuditFilter {
  kind?: string;
  employee?: string;
  server_id?: string;
  thread_id?: string;
}

export const keys = {
  me: ["me"] as const,
  projects: ["projects"] as const,
  project: (pid: string) => ["project", pid] as const,
  projectScope: (pid: string) => ["p", pid] as const,
  coordinator: (pid: string) => ["p", pid, "coordinator"] as const,
  threads: (pid: string) => ["p", pid, "threads"] as const,
  waiting: (pid: string) => ["p", pid, "waiting"] as const,
  overview: (pid: string) => ["p", pid, "overview"] as const,
  /** The project's home page in one answer. */
  home: (pid: string) => ["p", pid, "home"] as const,
  milestones: (pid: string) => ["p", pid, "milestones"] as const,
  /** Every thread of one milestone (the home leaves out the ones that ended long ago). */
  milestoneThreads: (pid: string, mid: string) => ["p", pid, "milestones", mid, "threads"] as const,
  archivedThreads: (pid: string) => ["p", pid, "threads", "archived"] as const,
  observer: (pid: string) => ["p", pid, "observer"] as const,
  deliverables: (pid: string, kind = "", q = "", noImages = false) => ["p", pid, "deliverables", kind, q, noImages] as const,
  allDeliverables: (pid: string) => ["p", pid, "deliverables"] as const,
  /** Deliverables looked up by id (ids mentioned in a message); under allDeliverables so events refresh them. */
  deliverablesByIds: (pid: string, ids: string[]) => ["p", pid, "deliverables", "#ids", ids.join(",")] as const,
  /** All of a thread's deliverables (any publisher), under allDeliverables. */
  threadDeliverables: (pid: string, no: number) => ["p", pid, "deliverables", "#thread", no] as const,
  memory: (pid: string) => ["p", pid, "memory"] as const,
  /** Every folder of the project's files (invalidate this to refresh them all). */
  projectFiles: (pid: string) => ["p", pid, "files"] as const,
  projectDir: (pid: string, dir: string) => ["p", pid, "files", dir] as const,
  memoryFile: (pid: string, name: string) => ["p", pid, "memory", name] as const,
  schedules: (pid: string) => ["p", pid, "schedules"] as const,
  /** The schedules that wake one thread, under schedules so its invalidation refreshes them. */
  threadSchedules: (pid: string, no: number) => ["p", pid, "schedules", "#thread", no] as const,
  scheduleRuns: (pid: string, id: string) => ["p", pid, "schedules", id, "runs"] as const,
  usage: (pid: string, days: number) => ["p", pid, "usage", days] as const,
  office: (pid: string) => ["p", pid, "office"] as const,
  projectAllAgents: (pid: string) => ["p", pid, "agents"] as const,
  projectAgents: (pid: string, f: ProjectAgentsFilter = {}) => ["p", pid, "agents", f] as const,
  projectAgentStats: (pid: string, days = 7) => ["p", pid, "agent-stats", days] as const,
  projectAllAgentStats: (pid: string) => ["p", pid, "agent-stats"] as const,
  search: (pid: string, q: string) => ["p", pid, "search", q] as const,
  messages: (cid: string) => ["c", cid, "messages"] as const,
  questions: (cid: string) => ["c", cid, "questions"] as const,
  /** Every user message of a conversation, light (GET /turns); kept current by message events. */
  turns: (cid: string) => ["c", cid, "turns"] as const,
  thread: (tid: string) => ["t", tid] as const,
  /** The id of a project's thread by number, for a thread opened before the list has it. */
  threadNo: (pid: string, no: number) => ["p", pid, "thread-no", no] as const,
  tasks: (tid: string) => ["t", tid, "tasks"] as const,
  /** A thread's sub-agent runs (#119), and one run's detail; agent_run events refetch them. */
  agents: (tid: string) => ["t", tid, "agents"] as const,
  agent: (tid: string, handle: string) => ["t", tid, "agents", handle] as const,
  agentFiles: (tid: string, handle: string) => ["t", tid, "agents", handle, "files"] as const,
  members: (tid: string) => ["t", tid, "members"] as const,
  mail: (tid: string) => ["t", tid, "mail"] as const,
  activity: (tid: string) => ["t", tid, "activity"] as const,
  /** One actor's activity in a thread (a sub-agent's handle); activity events append to it too. */
  actorActivity: (tid: string, actor: string) => ["t", tid, "activity-of", actor] as const,
  mergeQueue: (tid: string) => ["t", tid, "merge-queue"] as const,
  checks: (tid: string, prs: string) => ["t", tid, "checks", prs] as const,
  employee: (id: string) => ["employee", id] as const,
  nodes: ["nodes"] as const,
  nodeGuide: ["node-guide"] as const,
  scheduling: ["me", "scheduling"] as const,
  nodeSessions: (id: string) => ["nodes", id, "sessions"] as const,
  roles: ["roles"] as const,
  rolesYaml: ["roles", "yaml"] as const,
  rolePresets: ["roles", "presets"] as const,
  skills: ["skills"] as const,
  workflows: ["workflows"] as const,
  workflowTemplates: ["workflow-templates"] as const,
  mcpServers: ["mcp-servers"] as const,
  skillFiles: (name: string) => ["skills", name, "files"] as const,
  builtinCommands: ["commands", "builtin"] as const,
  conversationModel: (cid: string) => ["c", cid, "model"] as const,
  sessionControls: (pid: string) => ["p", pid, "session-controls"] as const,
  sessionOptions: (role: string, runtime: string, model: string) => ["session-options", role, runtime, model] as const,
  conversationCommands: (cid: string) => ["c", cid, "commands"] as const,
  contextDetail: (cid: string) => ["c", cid, "context-detail"] as const,
  /** The employees' browsers a conversation can use, with its tabs; `browser` events refetch them. */
  browsers: (cid: string) => ["c", cid, "browsers"] as const,
  projectBrowser: (pid: string) => ["p", pid, "browser"] as const,
  /** The latest project event context of a conversation (written by events.ts, read by the 刷新 button). */
  contextEvent: (cid: string) => ["c", cid, "context-event"] as const,
  /** One version's files; version 0 (the newest) is keyed by the newest version known, so a new version is a new key. */
  deliverableFiles: (id: string, version = 0, newest = 0) => ["deliverable", id, "files", version, version ? 0 : newest] as const,
  deliverableFilesAll: (id: string) => ["deliverable", id, "files"] as const,
  deliverableComments: (id: string) => ["deliverable", id, "comments"] as const,
  connections: ["git"] as const,
  gitRepos: ["git-repos"] as const,
  gitCredentials: ["git-credentials"] as const,
  servers: ["servers"] as const,
  sshKeys: ["ssh-keys"] as const,
  sharedFolder: ["shared-folder"] as const,
  userMemory: ["user-memory"] as const,
  userMemoryFile: (name: string) => ["user-memory", name] as const,
  serverAudit: (id: string, f: AuditFilter = {}) => ["servers", id, "audit", f] as const,
  projectServers: (pid: string) => ["p", pid, "servers"] as const,
  projectServerAudit: (pid: string, f: AuditFilter = {}) => ["p", pid, "server-audit", f] as const,
  repos: (id: string, q = "") => ["git", id, "repos", q] as const,
  branches: (id: string, repo: string) => ["git", id, "branches", repo] as const,
  githubApp: ["github-app"] as const,
  adminUsers: ["admin", "users"] as const,
  adminSettings: ["admin", "settings"] as const,
  audit: ["admin", "audit"] as const,
  feedback: ["admin", "feedback"] as const,
  jobs: ["admin", "jobs"] as const,
  jobRuns: (name: string) => ["admin", "jobs", name, "runs"] as const,
  sessions: ["me", "sessions"] as const,
  myWaiting: ["me", "waiting"] as const,
  myFeed: ["me", "feed"] as const,
};

const path = <P extends Record<string, string>>(p: P) => ({ params: { path: p } });

/** A query whose key and enabled flag follow reactive arguments. */
function useKeyed<T>(
  key: () => readonly unknown[],
  fn: () => Promise<T>,
  extra: { enabled?: () => boolean; staleTime?: number | ((q: AnyQuery) => number); refetchInterval?: number; retry?: boolean } = {},
) {
  return useQuery({
    queryKey: computed(() => key()),
    queryFn: fn,
    enabled: computed(() => (extra.enabled ? extra.enabled() : true)),
    ...(extra.staleTime !== undefined ? { staleTime: extra.staleTime } : {}),
    ...(extra.refetchInterval !== undefined ? { refetchInterval: extra.refetchInterval } : {}),
    ...(extra.retry !== undefined ? { retry: extra.retry } : {}),
  });
}

const has = (v: Arg<string | undefined | null>) => () => Boolean(toValue(v));
const val = (v: Arg<string | undefined | null>) => toValue(v) ?? "";

export const useMe = () =>
  useQuery({ queryKey: keys.me, queryFn: () => unwrap(client.GET("/api/me")), retry: false, staleTime: 60_000 });

/** Signed-in user's id from the query cache without starting a query; undefined when signed out or not loaded. */
export const currentUserId = (qc: QueryClient): string | undefined => qc.getQueryData<UserView | null>(keys.me)?.id;

// Projects, a project and a conversation's model are not in the project stream: the user stream's project frames
// (api/events.ts) and the pages' own changes mark them stale, so they wait LIVE_MAX_MS before a mount refetches them.
export const useProjects = () => useQuery({ queryKey: keys.projects, queryFn: () => list(client.GET("/api/projects")), staleTime: LIVE_MAX_MS });

export const useProject = (pid: Arg) =>
  useKeyed(() => keys.project(val(pid)), () => unwrap(client.GET("/api/projects/{pid}", path({ pid: val(pid) }))), { enabled: has(pid), staleTime: LIVE_MAX_MS });

// Fetchers shared by the hooks below and api/prefetch.ts.
export const fetchCoordinator = (pid: string) => unwrap(client.GET("/api/projects/{pid}/coordinator", path({ pid })));
export const fetchThreads = (pid: string) => unwrap(client.GET("/api/projects/{pid}/threads", path({ pid })));
export const fetchQuestions = (cid: string) => unwrap(client.GET("/api/conversations/{cid}/questions", { params: { path: { cid }, query: { status: "all" } } }));
export const fetchMessages = (cid: string, before?: string) =>
  unwrap(client.GET("/api/conversations/{cid}/messages", { params: { path: { cid }, query: { limit: MESSAGE_PAGE, before } } }));
export const fetchTurns = (cid: string) => unwrap(client.GET("/api/conversations/{cid}/turns", path({ cid }))).then((l) => l ?? []);
export const fetchConversationModel = (cid: string) => unwrap(client.GET("/api/conversations/{cid}/model", path({ cid })));

export const useCoordinator = (pid: Arg) =>
  useKeyed(() => keys.coordinator(val(pid)), () => fetchCoordinator(val(pid)), { enabled: has(pid), staleTime: liveStaleTime });

export const useThreads = (pid: Arg) => useKeyed(() => keys.threads(val(pid)), () => fetchThreads(val(pid)), { enabled: has(pid), staleTime: liveStaleTime });

/** A thread number from an address: a positive integer (anything else names no thread and is not asked for). */
export const isThreadNo = (no: number) => Number.isInteger(no) && no > 0;

/** What an action on a thread makes stale: its row in the project's list and its full view. */
export const threadKeys = (pid: string, tid: string) => [keys.threads(pid), keys.thread(tid)];

/** What waits on the user in a project: its waiting list, project home, my inbox waiting list, and the project list's count (the sidebar badge, #92). */
export const waitingKeys = (pid: string) => [keys.waiting(pid), keys.home(pid), keys.myWaiting, keys.projects];

/**
 * The full view of thread `no` of a project. The list's item (trimmed fields) only fills the first paint: the full view
 * replaces it as soon as it arrives, GET /api/threads/{tid} when the list gave the id, else GET .../threads/{no} beside
 * the list, so a thread opened at its address does not wait for the whole list. It lives in keys.thread(tid), where
 * events keep it current.
 */
export function useThreadByNo(pid: Arg, no: Arg<number>) {
  const qc = useQueryClient();
  const threads = useThreads(pid);
  const listed = computed(() => threads.data.value?.find((t) => t.no === toValue(no)));
  const byNo = useKeyed(
    () => keys.threadNo(val(pid), toValue(no)),
    async () => {
      const t = await unwrap(client.GET("/api/projects/{pid}/threads/{no}", { params: { path: { pid: val(pid), no: toValue(no) } } }));
      qc.setQueryData<ThreadDetail>(keys.thread(t.id), (old) => ({ ...old, ...t }));
      return t.id;
    },
    { enabled: () => has(pid)() && isThreadNo(toValue(no)) && !listed.value, staleTime: Infinity },
  );
  const full = useThread(() => listed.value?.id ?? byNo.data.value);
  const thread = computed<ThreadView | undefined>(() => full.data.value ?? listed.value);
  return {
    thread,
    /** The server said there is no such thread; not that it could not be asked (offline, a 5xx). */
    missing: computed(() => !thread.value && [byNo.error.value, full.error.value].some((e) => e instanceof ApiError && e.status === 404)),
    isLoading: computed(
      () => isThreadNo(toValue(no)) && !full.data.value && !listed.value && (threads.isLoading.value || byNo.isLoading.value || full.isLoading.value),
    ),
  };
}

/** One thread with its messages and questions (also fetched by events.ts after a context event). */
export const fetchThread = (tid: string) => unwrap(client.GET("/api/threads/{tid}", path({ tid })));

export const useThread = (tid: Arg<string | undefined>) =>
  useKeyed(() => keys.thread(val(tid)), () => fetchThread(val(tid)), { enabled: has(tid), staleTime: liveStaleTime });

/** A project's waiting items (GET /api/projects/{pid}/waiting); also for queryClient.fetchQuery outside a component's setup. */
export const fetchWaiting = (pid: string) => unwrap(client.GET("/api/projects/{pid}/waiting", path({ pid })));

export const useWaiting = (pid: Arg) => useKeyed(() => keys.waiting(val(pid)), () => fetchWaiting(val(pid)), { enabled: has(pid), staleTime: liveStaleTime });

/** The waiting items of several projects (待处理), refreshed every half minute: only the open project streams its events. */
export const useWaitingFor = (pids: MaybeRefOrGetter<string[]>) =>
  useQueries({
    queries: computed(() =>
      toValue(pids).map((pid) => ({
        queryKey: keys.waiting(pid),
        queryFn: () => fetchWaiting(pid),
        refetchInterval: 30_000,
      })),
    ),
  });

export const useOverview = (pid: Arg) =>
  useKeyed(() => keys.overview(val(pid)), () => unwrap(client.GET("/api/projects/{pid}/overview", path({ pid: val(pid) }))), { enabled: has(pid) });

/** GET /home; its milestones also fill keys.milestones, which the lists read, so opening the home asks once. */
export async function fetchHome(qc: QueryClient, pid: string): Promise<ProjectHome> {
  const home = (await unwrap(client.GET("/api/projects/{pid}/home", path({ pid })))) as ProjectHome;
  qc.setQueryData<MilestoneList>(keys.milestones(pid), home.milestones);
  return home;
}

export function useHome(pid: Arg) {
  const qc = useQueryClient();
  return useKeyed(() => keys.home(val(pid)), () => fetchHome(qc, val(pid)), { enabled: has(pid) });
}

export const useMilestones = (pid: Arg) =>
  useKeyed(() => keys.milestones(val(pid)), async () => (await unwrap(client.GET("/api/projects/{pid}/milestones", path({ pid: val(pid) })))) as MilestoneList, { enabled: has(pid) });

/** The project's archived threads, asked for only while they are shown. Under keys.threads, so what refreshes the list refreshes them. */
export const useArchivedThreads = (pid: Arg, enabled: Arg<boolean>) =>
  useKeyed(
    () => keys.archivedThreads(val(pid)),
    () => unwrap(client.GET("/api/projects/{pid}/threads", { params: { path: { pid: val(pid) }, query: { status: "archived" } } })),
    { enabled: () => Boolean(toValue(pid)) && toValue(enabled) },
  );

/** `mid` of the threads that belong to no milestone. */
export const NO_MILESTONE = "none";

/** Every thread of a milestone (or of none), archived ones too. */
export const fetchMilestoneThreads = (pid: string, mid: string) =>
  unwrap(client.GET("/api/projects/{pid}/threads", { params: { path: { pid }, query: { milestone_id: mid } } }));

export const useMilestoneThreads = (pid: Arg, mid: Arg, enabled: Arg<boolean>) =>
  useKeyed(
    () => keys.milestoneThreads(val(pid), val(mid)),
    () => fetchMilestoneThreads(val(pid), val(mid)),
    { enabled: () => Boolean(toValue(pid) && toValue(mid)) && toValue(enabled) },
  );

export const useObserver = (pid: Arg) =>
  useKeyed(() => keys.observer(val(pid)), async () => (await unwrap(client.GET("/api/projects/{pid}/observer", path({ pid: val(pid) })))) as ObserverView, { enabled: has(pid) });

export const useTasks = (tid: Arg<string | undefined>) =>
  useKeyed(() => keys.tasks(val(tid)), () => unwrap(client.GET("/api/threads/{tid}/tasks", path({ tid: val(tid) }))), { enabled: has(tid), staleTime: liveStaleTime });

export const useAgents = (tid: Arg<string | undefined>) =>
  useKeyed(() => keys.agents(val(tid)), () => unwrap(client.GET("/api/threads/{tid}/agents", path({ tid: val(tid) }))), { enabled: has(tid), staleTime: liveStaleTime });

export const useAgent = (tid: Arg<string | undefined>, handle: Arg<string | null>) =>
  useKeyed(
    () => keys.agent(val(tid), toValue(handle) ?? ""),
    () => unwrap(client.GET("/api/threads/{tid}/agents/{handle}", path({ tid: val(tid), handle: toValue(handle) ?? "" }))),
    { enabled: () => Boolean(toValue(tid) && toValue(handle)), staleTime: liveStaleTime },
  );

export const useAgentFiles = (tid: Arg<string | undefined>, handle: Arg<string | null>, enabled: Arg<boolean> = true) =>
  useKeyed(
    () => keys.agentFiles(val(tid), toValue(handle) ?? ""),
    () => unwrap(client.GET("/api/threads/{tid}/agents/{handle}/files", path({ tid: val(tid), handle: toValue(handle) ?? "" }))),
    { enabled: () => Boolean(toValue(tid) && toValue(handle)) && toValue(enabled), staleTime: 30_000 },
  );

const cleanAgentsFilter = (f: ProjectAgentsFilter): ProjectAgentsFilter =>
  Object.fromEntries(Object.entries(f).filter(([, v]) => v !== undefined && v !== "")) as ProjectAgentsFilter;

export const useProjectAgents = (pid: Arg, filter: Arg<ProjectAgentsFilter> = {}, enabled: Arg<boolean> = true) =>
  useInfiniteQuery({
    queryKey: computed(() => keys.projectAgents(val(pid), cleanAgentsFilter(toValue(filter)))),
    queryFn: ({ pageParam }: { pageParam: string | undefined }) => {
      const f = cleanAgentsFilter(toValue(filter));
      return unwrap(
        client.GET("/api/projects/{pid}/agents", {
          params: {
            path: { pid: val(pid) },
            query: { def_name: f.def_name, thread_no: f.thread_no, status: f.status, before: pageParam, limit: f.limit ?? 30 },
          },
        }),
      );
    },
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page: ProjectAgentsPage) => page.next_before || undefined,
    enabled: computed(() => Boolean(toValue(pid)) && toValue(enabled)),
    staleTime: liveStaleTime,
  });

export const useProjectAgentStats = (pid: Arg, days: Arg<number> = 7, enabled: Arg<boolean> = true) =>
  useKeyed(
    () => keys.projectAgentStats(val(pid), toValue(days)),
    () => unwrap(client.GET("/api/projects/{pid}/agents/stats", { params: { path: { pid: val(pid) }, query: { days: toValue(days) } } })),
    { enabled: () => Boolean(toValue(pid)) && toValue(enabled), staleTime: liveStaleTime },
  );

export const useMembers = (tid: Arg<string | undefined>) =>
  useKeyed(() => keys.members(val(tid)), () => unwrap(client.GET("/api/threads/{tid}/members", path({ tid: val(tid) }))), { enabled: has(tid), staleTime: liveStaleTime });

export const useActivity = (tid: Arg<string | undefined>, enabled: Arg<boolean> = true) =>
  useKeyed(
    () => keys.activity(val(tid)),
    () => unwrap(client.GET("/api/threads/{tid}/activity", { params: { path: { tid: val(tid) }, query: { limit: 50 } } })),
    { enabled: () => Boolean(toValue(tid)) && toValue(enabled), staleTime: liveStaleTime },
  );

export const useActorActivity = (tid: Arg<string | undefined>, actor: Arg<string>) =>
  useKeyed(
    () => keys.actorActivity(val(tid), toValue(actor)),
    () => unwrap(client.GET("/api/threads/{tid}/activity", { params: { path: { tid: val(tid) }, query: { limit: 20, actor: toValue(actor) } } })),
    { enabled: has(tid), staleTime: liveStaleTime },
  );

export const useMail = (tid: Arg<string | undefined>) =>
  useKeyed(
    () => keys.mail(val(tid)),
    () => unwrap(client.GET("/api/threads/{tid}/mail", { params: { path: { tid: val(tid) }, query: { limit: 50 } } })),
    { enabled: has(tid), staleTime: liveStaleTime },
  );

export const useMergeQueue = (tid: Arg<string | undefined>) =>
  useKeyed(() => keys.mergeQueue(val(tid)), () => unwrap(client.GET("/api/threads/{tid}/merge-queue", path({ tid: val(tid) }))), { enabled: has(tid), staleTime: liveStaleTime });

/** The checks of the thread's PRs, only shown: the server asks GitHub on each call and sends no events, so they are fetched
 * when the page opens, the window is focused again or a PR changes. */
export const useChecks = (thread: () => Pick<ThreadView, "id" | "pr_number" | "pr_url" | "pr_state" | "repos">) =>
  useKeyed(
    () => keys.checks(thread().id, threadPRs(thread()).map((p) => `${p.repo}#${p.number}:${p.state}`).join()),
    () => unwrap(client.GET("/api/threads/{tid}/checks", path({ tid: thread().id }))),
  );

export const useQuestions = (cid: Arg<string | undefined>) =>
  useKeyed(
    () => keys.questions(val(cid)),
    () => fetchQuestions(val(cid)),
    { enabled: has(cid), staleTime: liveStaleTime },
  );

/** null: this console has no browser service (lib/browser/service.ts), or nothing is known yet. */
export function useBrowsers(cid: Arg<string | undefined>) {
  const q = useKeyed(
    () => keys.browsers(val(cid)),
    () => service.ask(async () => (await unwrap(client.GET("/api/conversations/{cid}/browsers", path({ cid: val(cid) })))) as ConversationBrowsers),
    { enabled: () => has(cid)() && service.up.value, staleTime: liveStaleTime },
  );
  return { data: computed(() => (service.up.value ? (q.data.value ?? null) : null)), isLoading: q.isLoading };
}

/** The project's browser settings; null like useBrowsers. */
export function useProjectBrowser(pid: Arg) {
  const q = useKeyed(
    () => keys.projectBrowser(val(pid)),
    () => service.ask(() => unwrap(client.GET("/api/projects/{pid}/browser", path({ pid: val(pid) })))),
    { enabled: () => has(pid)() && service.up.value },
  );
  return { data: computed(() => (service.up.value ? (q.data.value ?? null) : null)), isLoading: q.isLoading };
}

/** The conversation's user turns (rail, outline): fetched once, then new messages are appended by events.ts. */
export const useUserTurns = (cid: Arg<string | undefined>) =>
  useKeyed(() => keys.turns(val(cid)), () => fetchTurns(val(cid)), { enabled: has(cid), staleTime: liveStaleTime });

export const MESSAGE_PAGE = 50;
export type MessagePages = InfiniteData<Page<MessageView>, string | undefined>;
/** Paging of a conversation's messages (useMessages, prefetch). */
export const messagePaging = {
  initialPageParam: undefined as string | undefined,
  getNextPageParam: (page: Page<MessageView>) => page.next_cursor ?? undefined,
};

/** Messages of a conversation, newest page first; each page is in chronological order. */
export const useMessages = (cid: Arg<string | undefined>) =>
  useInfiniteQuery({
    queryKey: computed(() => keys.messages(val(cid))),
    queryFn: ({ pageParam }: { pageParam: string | undefined }) => fetchMessages(val(cid), pageParam),
    ...messagePaging,
    enabled: computed(() => Boolean(toValue(cid))),
    staleTime: liveStaleTime,
  });

/** Flattens message pages (newest page first) into one chronological list. */
export function flattenMessages(data: { pages: Page<MessageView>[] } | undefined): MessageView[] {
  if (!data) return [];
  return [...data.pages].reverse().flatMap((p) => p.items);
}

/**
 * A project's deliverables. noImages asks the server to leave out hosted images published before
 * screenshots stopped being deliverables (lists of deliverables); a lookup by id keeps them.
 */
export const useDeliverables = (pid: Arg, kind: Arg, q: Arg, noImages = false) =>
  useKeyed(
    () => keys.deliverables(val(pid), val(kind), val(q), noImages),
    () =>
      unwrap(
        client.GET("/api/projects/{pid}/deliverables", {
          params: { path: { pid: val(pid) }, query: { kind: val(kind) || undefined, q: val(q) || undefined, no_images: noImages || undefined } },
        }),
      ),
    { enabled: has(pid), staleTime: liveStaleTime },
  );

/** Deliverables by id, one request per project for all the lookups of a tick (each message asks for its own ids). */
const deliverablesById = batchById(
  async (pid: string, ids: string[]) =>
    (
      await unwrap(
        client.GET("/api/projects/{pid}/deliverables", {
          params: { path: { pid }, query: { ids, limit: ids.length } },
          querySerializer: { array: { style: "form", explode: false } },
        }),
      )
    ).items ?? [],
  (d) => d.id,
);

/**
 * The given deliverables of a project (ids mentioned in a message). The server only returns the
 * project's own ones and checks the user owns the project, so a foreign id never yields its title.
 */
export const useDeliverablesByIds = (pid: Arg, ids: MaybeRefOrGetter<string[]>) =>
  useKeyed(
    () => keys.deliverablesByIds(val(pid), toValue(ids)),
    async () => ({ items: await deliverablesById(val(pid), toValue(ids)) }),
    { enabled: () => Boolean(toValue(pid)) && toValue(ids).length > 0, staleTime: 60_000, retry: false },
  );

/** Every deliverable a thread published (lead and members), newest first, without lone images. */
export const useThreadDeliverables = (pid: Arg, no: MaybeRefOrGetter<number>, enabled: Arg<boolean> = true) =>
  useKeyed(
    () => keys.threadDeliverables(val(pid), toValue(no)),
    () =>
      unwrap(
        client.GET("/api/projects/{pid}/deliverables", {
          params: { path: { pid: val(pid) }, query: { thread: toValue(no), no_images: true, limit: 200 } },
        }),
      ),
    { enabled: () => Boolean(toValue(pid)) && toValue(no) > 0 && toValue(enabled), staleTime: liveStaleTime },
  );

export const useSchedules = (pid: Arg, enabled: Arg<boolean> = true) =>
  useKeyed(() => keys.schedules(val(pid)), () => unwrap(client.GET("/api/projects/{pid}/schedules", path({ pid: val(pid) }))), {
    enabled: () => Boolean(toValue(pid)) && toValue(enabled),
    staleTime: liveStaleTime,
  });

/** The schedules that wake thread `no` (its lead or a member on one of its tasks), not the whole project's list. */
export const useThreadSchedules = (pid: Arg, no: Arg<number>) =>
  useKeyed(
    () => keys.threadSchedules(val(pid), toValue(no)),
    () => unwrap(client.GET("/api/projects/{pid}/schedules", { params: { path: { pid: val(pid) }, query: { thread_no: toValue(no) } } })),
    { enabled: has(pid), staleTime: liveStaleTime },
  );

export const useScheduleRuns = (pid: Arg, id: Arg, enabled: Arg<boolean> = true) =>
  useKeyed(() => keys.scheduleRuns(val(pid), val(id)), () => unwrap(client.GET("/api/schedules/{id}/runs", path({ id: val(id) }))), {
    enabled: () => Boolean(toValue(id)) && toValue(enabled),
  });

export const useProjectUsage = (pid: Arg, days: Arg<number>) =>
  useKeyed(
    () => keys.usage(val(pid), toValue(days)),
    () => unwrap(client.GET("/api/projects/{pid}/usage", { params: { path: { pid: val(pid) }, query: { days: toValue(days) } } })),
    { enabled: has(pid) },
  );

export const useMemory = (pid: Arg) =>
  useKeyed(() => keys.memory(val(pid)), () => list(client.GET("/api/projects/{pid}/memory", path({ pid: val(pid) }))), { enabled: has(pid) });

/** My own memory files (every project reads them), MEMORY.md first. */
export const useUserMemory = () => useKeyed(() => keys.userMemory, () => list(client.GET("/api/me/memory")));

/** One of my memory files with its content; `name` empty = nothing to load (a new file). */
export const useUserMemoryFile = (name: Arg) =>
  useKeyed(
    () => keys.userMemoryFile(val(name)),
    () => unwrap(client.GET("/api/me/memory/{name}", { params: { path: { name: val(name) } } })),
    { enabled: has(name) },
  );

/** One folder of the project's files (the project's folder in the user's shared folder); available false with a reason until the folder is on. */
export const useProjectFiles = (pid: Arg, dir: Arg) =>
  useKeyed(
    () => keys.projectDir(val(pid), val(dir)),
    () => unwrap(client.GET("/api/projects/{pid}/files", { params: { path: { pid: val(pid) }, query: { dir: val(dir) } } })),
    // Employees write into .project-files/ too: poll while the page is visible (not in the background).
    { enabled: has(pid), refetchInterval: 15_000 },
  );

/** One memory file with its content; `name` empty = nothing to load (a new file). */
export const useMemoryFile = (pid: Arg, name: Arg) =>
  useKeyed(
    () => keys.memoryFile(val(pid), val(name)),
    () => unwrap(client.GET("/api/projects/{pid}/memory/{name}", { params: { path: { pid: val(pid), name: val(name) } } })),
    { enabled: () => has(pid)() && has(name)() },
  );

export const useOfficeSnapshot = (pid: Arg) =>
  useKeyed(
    () => keys.office(val(pid)),
    () => unwrap(client.GET("/api/projects/{pid}/office", path({ pid: val(pid) }))) as unknown as Promise<OfficeSnapshot>,
    {
      enabled: has(pid),
      staleTime: Infinity,
    },
  );

export const useEmployee = (id: Arg<string | null>) =>
  useKeyed(() => keys.employee(val(id)), () => unwrap(client.GET("/api/employees/{id}", path({ id: val(id) }))), { enabled: has(id) });

export const useSearch = (pid: Arg, q: Arg) =>
  useKeyed(
    () => keys.search(val(pid), val(q)),
    () => unwrap(client.GET("/api/projects/{pid}/search", { params: { path: { pid: val(pid) }, query: { q: val(q) } } })),
    { enabled: () => val(q).trim().length > 0 },
  );

/** Node events (online, upgrade, runtimes, folder) refetch the list; the poll is a backstop, faster where load and quota show. */
export const useNodes = (refetchInterval = 60_000) =>
  useQuery({ queryKey: keys.nodes, queryFn: () => list(client.GET("/api/nodes")), refetchInterval });

/** The Docker guide link on the node registration address (GET /api/nodes/guide). */
export const useNodeGuide = () =>
  useQuery({ queryKey: keys.nodeGuide, queryFn: () => unwrap(client.GET("/api/nodes/guide")), staleTime: 300_000 });

/** The user's node scheduling thresholds (GET /api/me/scheduling). */
export const useScheduling = () => useQuery({ queryKey: keys.scheduling, queryFn: () => unwrap(client.GET("/api/me/scheduling")) });

export const useNodeSessions = (id: Arg) =>
  useKeyed(() => keys.nodeSessions(val(id)), () => list(client.GET("/api/nodes/{id}/sessions", path({ id: val(id) }))) as Promise<NodeSession[]>);

export const useRoles = () => useQuery({ queryKey: keys.roles, queryFn: () => unwrap(client.GET("/api/roles")) as Promise<RolesBody> });
/** What each runtime supports (builtin tools, native skills): the capability table that comes with the roles. */
export const useRuntimeCaps = () => {
  const roles = useRoles();
  return computed(() => roles.data.value?.runtimes ?? []);
};

export const useRolesYaml = (enabled: Arg<boolean>) =>
  useKeyed(() => keys.rolesYaml, () => unwrap(client.GET("/api/roles/yaml")), { enabled: () => toValue(enabled) });

export const useBuiltinCommands = () => useQuery({ queryKey: keys.builtinCommands, queryFn: () => unwrap(client.GET("/api/commands")), staleTime: 60_000 });
/** Every conversation's /model state (the models shown in the chat boxes): stale after a role or project model change. */
export const conversationModels = { predicate: (q: { queryKey: readonly unknown[] }) => q.queryKey[0] === "c" && q.queryKey[2] === "model" };
export const useConversationModel = (cid: Arg) =>
  useKeyed(() => keys.conversationModel(val(cid)), () => fetchConversationModel(val(cid)), { enabled: has(cid), staleTime: LIVE_MAX_MS });
/** A session's permission mode, model and effort (refetched on session_controls events). */
export const useSessionControls = (pid: Arg) =>
  useKeyed(() => keys.sessionControls(val(pid)), () => unwrap(client.GET("/api/projects/{pid}/session-controls", path({ pid: val(pid) }))), { enabled: has(pid) });
/** What a new session made from a role (and model) can start with. */
export const useSessionOptions = (role: Arg, runtime: Arg, model: Arg) =>
  useKeyed(
    () => keys.sessionOptions(val(role), val(runtime), val(model)),
    () =>
      unwrap(
        client.GET("/api/session-options", {
          params: { query: { role: val(role), ...(val(runtime) ? { runtime: val(runtime) } : {}), ...(val(model) ? { model: val(model) } : {}) } },
        }),
      ),
    { enabled: has(role), staleTime: 60_000 },
  );
/** A session's context breakdown (Claude only; 404 for other conversations, so no retry). */
export const useContextDetail = (cid: Arg, enabled: () => boolean = () => true) =>
  useKeyed(() => keys.contextDetail(val(cid)), () => unwrap(client.GET("/api/conversations/{cid}/context/detail", path({ cid: val(cid) }))), {
    enabled: () => has(cid)() && enabled(),
    retry: false,
  });
export const useRolePresets = () => useQuery({ queryKey: keys.rolePresets, queryFn: () => unwrap(client.GET("/api/roles/presets")) as Promise<{ roles: RoleView[] | null }>, staleTime: 300_000 });

export const useMcpServers = () => useQuery({ queryKey: keys.mcpServers, queryFn: () => unwrap(client.GET("/api/mcp-servers")) });
export const useSkillFiles = (name: MaybeRefOrGetter<string>) =>
  useQuery({
    queryKey: computed(() => keys.skillFiles(toValue(name))),
    queryFn: () => unwrap(client.GET("/api/skill-files", { params: { query: { name: toValue(name) } } })),
    enabled: computed(() => !!toValue(name)),
  });
export const useWorkflows = () => useQuery({ queryKey: keys.workflows, queryFn: () => unwrap(client.GET("/api/workflows")) });
export const useWorkflowTemplates = () => useQuery({ queryKey: keys.workflowTemplates, queryFn: () => unwrap(client.GET("/api/workflow-templates")), staleTime: 300_000 });
export const useSkills = () => useQuery({ queryKey: keys.skills, queryFn: () => unwrap(client.GET("/api/skills")) });

/**
 * A deliverable's files at a version (0: the newest, refetched as soon as the item says a newer one
 * was published). Signed URLs expire after two hours: refetch well before that.
 */
export const useDeliverableFiles = (item: Arg<DeliverableView>, version: Arg<number> = 0, enabled: Arg<boolean> = true) => {
  const id = () => toValue(item).id;
  return useKeyed(
    () => keys.deliverableFiles(id(), toValue(version), Number(toValue(item).detail.version) || 0),
    async () => {
      const res = await unwrap(client.GET("/api/deliverables/{id}/files", { params: { path: { id: id() }, query: { version: toValue(version) || undefined } } }));
      return { ...res, base_url: apiUrl(res.base_url), entry_url: apiUrl(res.entry_url) };
    },
    { enabled: () => toValue(enabled) && Boolean(id()), staleTime: 30 * 60_000, refetchInterval: 60 * 60_000 },
  );
};

export const useDeliverableComments = (id: Arg) =>
  useKeyed(() => keys.deliverableComments(val(id)), () => unwrap(client.GET("/api/deliverables/{id}/comments", path({ id: val(id) }))), { enabled: has(id) });

let folderChangingSince = 0;

/**
 * How often to read the shared folder: every 2 s for the first two minutes of a change (no volume
 * yet, provisioning, deleting), then every 30 s; every minute after a failure (the console retries
 * on its own every 10 minutes); not at all otherwise.
 */
export function folderPoll(d: { configured: boolean; volume?: { state: string } } | undefined, now = Date.now()): number | false {
  const state = d?.volume?.state;
  const changing = d?.configured && (!state || state === "provisioning" || state === "deleting");
  if (!changing) {
    folderChangingSince = 0;
    return d?.configured && state === "error" ? 60_000 : false;
  }
  folderChangingSince ||= now;
  return now - folderChangingSince < 120_000 ? 2000 : 30_000;
}

export const useSharedFolder = (enabled: Arg<boolean> = true) =>
  useQuery({
    queryKey: keys.sharedFolder,
    enabled: computed(() => toValue(enabled)),
    queryFn: () => unwrap(client.GET("/api/storage/fs")),
    refetchInterval: (q) => folderPoll(q.state.data),
  });

export const useServers = () => useQuery({ queryKey: keys.servers, queryFn: () => list(client.GET("/api/servers")) as Promise<ServerView[]> });

/** My SSH keys (servers pick one); public keys and fingerprints only. */
export const useSshKeys = () => useQuery({ queryKey: keys.sshKeys, queryFn: () => list(client.GET("/api/ssh-keys")) as Promise<SshKeyView[]> });

export const useProjectServers = (pid: Arg) =>
  useKeyed(() => keys.projectServers(val(pid)), () => unwrap(client.GET("/api/projects/{pid}/servers", path({ pid: val(pid) }))) as Promise<ProjectServersView>, { enabled: has(pid) });

const AUDIT_PAGE = 50;
const clean = (f: AuditFilter) => Object.fromEntries(Object.entries(f).filter(([, v]) => v)) as AuditFilter;

/** The access log of one server, newest first, paged by cursor. */
export const useServerAudit = (id: Arg, filter: Arg<AuditFilter> = {}) =>
  useInfiniteQuery({
    queryKey: computed(() => keys.serverAudit(val(id), clean(toValue(filter)))),
    queryFn: ({ pageParam }: { pageParam: string | undefined }) => {
      const f = clean(toValue(filter));
      return unwrap(client.GET("/api/servers/{id}/audit", { params: { path: { id: val(id) }, query: { kind: f.kind, employee: f.employee, cursor: pageParam, limit: AUDIT_PAGE } } })) as Promise<SshAuditPage>;
    },
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page: SshAuditPage) => page.next_cursor ?? undefined,
    enabled: computed(() => Boolean(toValue(id))),
  });

/** The access log of a project's servers, newest first, paged by cursor. */
export const useProjectServerAudit = (pid: Arg, filter: Arg<AuditFilter> = {}) =>
  useInfiniteQuery({
    queryKey: computed(() => keys.projectServerAudit(val(pid), clean(toValue(filter)))),
    queryFn: ({ pageParam }: { pageParam: string | undefined }) => {
      const f = clean(toValue(filter));
      return unwrap(
        client.GET("/api/projects/{pid}/server-audit", {
          params: { path: { pid: val(pid) }, query: { kind: f.kind, employee: f.employee, server_id: f.server_id, thread_id: f.thread_id, cursor: pageParam, limit: AUDIT_PAGE } },
        }),
      ) as Promise<SshAuditPage>;
    },
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page: SshAuditPage) => page.next_cursor ?? undefined,
    enabled: computed(() => Boolean(toValue(pid))),
  });

export const useConnections = () => useQuery({ queryKey: keys.connections, queryFn: () => list(client.GET("/api/git/connections")) });

/** Standalone Git repositories and their credentials (git-repos.md). */
export const useGitRepos = () =>
  useQuery({ queryKey: keys.gitRepos, queryFn: async () => ((await list(client.GET("/api/git/repos"))) as GitRepoView[]).map((r) => ({ ...r, projects: r.projects ?? [] })) });
export const useGitCredentials = () => useQuery({ queryKey: keys.gitCredentials, queryFn: () => list(client.GET("/api/git/credentials")) as Promise<GitCredentialView[]> });

export const useRepos = (id: Arg, q: Arg = "") =>
  useKeyed(
    () => keys.repos(val(id), val(q)),
    () => unwrap(client.GET("/api/git/connections/{id}/repos", { params: { path: { id: val(id) }, query: { q: val(q) || undefined, limit: 100 } } })),
    { enabled: has(id) },
  );

export const useBranches = (id: Arg, repo: Arg) =>
  useKeyed(
    () => keys.branches(val(id), val(repo)),
    () => list(client.GET("/api/git/connections/{id}/branches", { params: { path: { id: val(id) }, query: { repo: val(repo) } } })),
    { enabled: () => Boolean(toValue(id) && toValue(repo)), retry: false },
  );

/** Branches of a standalone Git repository (git-repos.md), asked of its host. */
export const useGitRepoBranches = (id: Arg) =>
  useKeyed(
    () => ["git", "repo", val(id), "branches"] as const,
    () => list(client.GET("/api/git/repos/{id}/branches", { params: { path: { id: val(id) } } })),
    { enabled: () => Boolean(toValue(id)), retry: false },
  );

export const useGitHubApp = () => useQuery({ queryKey: keys.githubApp, queryFn: () => unwrap(client.GET("/api/git/github-app")) });

export const useAdminUsers = () => useQuery({ queryKey: keys.adminUsers, queryFn: () => list(client.GET("/api/admin/users")) });

export const useAdminSettings = () => useQuery({ queryKey: keys.adminSettings, queryFn: () => unwrap(client.GET("/api/admin/settings")) as Promise<AdminSettings> });

export const useAudit = () =>
  useQuery({ queryKey: keys.audit, queryFn: () => unwrap(client.GET("/api/admin/audit", { params: { query: { limit: 50 } } })) });

/** The background jobs; refreshed every 5 s while the page is open (runs start and end on their own). */
export const useAdminJobs = () => useQuery({ queryKey: keys.jobs, queryFn: () => list(client.GET("/api/admin/jobs")), refetchInterval: 5_000 });

export const useJobRuns = (name: Arg<string | undefined | null>) =>
  useKeyed(
    () => keys.jobRuns(val(name)),
    () => list(client.GET("/api/admin/jobs/{name}/runs", { params: { path: { name: val(name) }, query: { limit: 50 } } })),
    { enabled: has(name), refetchInterval: 5_000 },
  );

export const useFeedback = () => useQuery({ queryKey: keys.feedback, queryFn: () => list(client.GET("/api/admin/feedback")) });

export const useSessions = () => useQuery({ queryKey: keys.sessions, queryFn: () => list(client.GET("/api/me/sessions")) });

export const fetchMyWaiting = () => unwrap(client.GET("/api/me/waiting"));

/** Everything waiting on me across unarchived projects (GET /api/me/waiting). */
export const useMyWaiting = () =>
  useQuery({ queryKey: keys.myWaiting, queryFn: fetchMyWaiting, staleTime: liveStaleTime, refetchInterval: 30_000 });

export const FEED_PAGE = 50;

/** 动态 across my projects, newest first, paged by cursor (GET /api/me/feed). */
export const useMyFeed = (enabled: Arg<boolean> = true) =>
  useInfiniteQuery({
    queryKey: keys.myFeed,
    queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
      unwrap(client.GET("/api/me/feed", { params: { query: { before: pageParam, limit: FEED_PAGE } } })),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page: FeedPage) => page.next_cursor ?? undefined,
    enabled: computed(() => toValue(enabled)),
    staleTime: liveStaleTime,
  });
