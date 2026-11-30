// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { nextTick } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { keys } from "@/api/queries";
import type { NodeView, ProjectView, ThreadView, UserView } from "@/api/views";
import { rememberBoard, resetBoardMemory } from "@/components/shell/lastBoard";
import { lastProject } from "@/components/shell/lastProject";
import ProjectSidebar from "@/components/shell/ProjectSidebar.vue";
import { sidebarGroups, sidebarThreads, targetProjectId } from "@/components/shell/projects";
import { recentThreads, rememberVisit, resetRecentMemory, visitedAt } from "@/lib/recentNav";
import Me from "@/pages/Me.vue";
import { thread } from "./fixtures";

function proj(id: string, patch: Partial<ProjectView> = {}): ProjectView {
  return {
    id,
    name: id,
    description: "",
    icon: "",
    kind: "project",
    repos: [],
    pinned: false,
    archived: false,
    waiting: 0,
    created_at: "2026-11-01T00:00:00Z",
    updated_at: "2026-11-01T00:00:00Z",
    ...patch,
  } as ProjectView;
}

const ME: UserView = { id: "u1", email: "alice@example.com", display_name: "Alice", role: "admin" } as UserView;
const ME2: UserView = { id: "u2", email: "bob@example.com", display_name: "Bob", role: "user" } as UserView;
const cleanups: (() => void)[] = [];

beforeEach(() => {
  localStorage.clear();
  resetRecentMemory();
  resetBoardMemory();
  lastProject.value = null;
});

afterEach(() => {
  cleanups.splice(0).forEach((fn) => fn());
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("sidebarGroups", () => {
  it("splits into 已置顶 / 项目 / 普通会话, keeps sessions out of projects, and folds archived", () => {
    const list = [
      proj("pin1", { pinned: true, updated_at: "2026-11-01T00:00:00Z" }),
      proj("pin2", { pinned: true, updated_at: "2026-11-10T00:00:00Z" }),
      proj("pOld", { updated_at: "2026-11-02T00:00:00Z" }),
      proj("pNew", { updated_at: "2026-11-20T00:00:00Z" }),
      proj("pVisited", { updated_at: "2026-11-01T00:00:00Z" }),
      proj("sOld", { kind: "session", updated_at: "2026-11-03T00:00:00Z" }),
      proj("sVisited", { kind: "session", updated_at: "2026-11-01T00:00:00Z" }),
      proj("arch", { archived: true }),
    ];

    rememberVisit("u1", "/projects/pin1");
    rememberVisit("u1", "/projects/pVisited");
    rememberVisit("u1", "/sessions/sVisited");

    const res = sidebarGroups(list, "", visitedAt("u1"));
    expect(res.groups.map((g) => [g.id, g.title, g.items.map((x) => x.id)])).toEqual([
      ["pinned", "已置顶", ["pin1", "pin2"]],
      ["projects", "项目", ["pVisited", "pNew", "pOld"]],
      ["sessions", "普通会话", ["sVisited", "sOld"]],
    ]);
    expect(res.archived.map((x) => x.id)).toEqual(["arch"]);
  });

  it("omits empty groups and filters by matchesProject", () => {
    const list = [proj("alpha", { description: "billing" }), proj("s1", { kind: "session", name: "fix auth" })];
    expect(sidebarGroups(list, "billing").groups.map((g) => g.id)).toEqual(["projects"]);
    expect(sidebarGroups(list, "auth").groups.map((g) => g.id)).toEqual(["sessions"]);
    expect(sidebarGroups(list, "nope").groups).toEqual([]);
  });
});

describe("sidebarThreads & targetProjectId", () => {
  it("caps recent threads at 10, drops deleted/archived ones, and falls back on cold start only", () => {
    const projects = [proj("p1", { name: "Agent Team" }), proj("p2", { name: "Sup2API" }), proj("archP", { archived: true })];
    const cache: Record<string, ThreadView[]> = {
      p1: Array.from({ length: 12 }, (_, i) => thread(i + 1, { title: `T${i + 1}`, updated_at: `2026-11-${String(i + 1).padStart(2, "0")}T00:00:00Z` })),
      p2: [thread(3, { title: "Multi-node", status: "running" }), thread(4, { title: "Gone", status: "archived" })],
    };

    // Cold start: no recent records -> falls back to top 10 active from p1/p2
    const cold = sidebarThreads({ projects, q: "", recents: [], fallbackPid: "p1", threadsOf: (pid) => cache[pid] });
    expect(cold).toHaveLength(10);
    expect(cold[0]).toMatchObject({ pid: "p1", no: 12, projectName: "Agent Team" });

    // With explicit visit records: shows only visited valid threads (drops archived p2#4 and archived project archP#1)
    for (let no = 1; no <= 12; no++) rememberVisit("u1", `/projects/p1/threads/${no}`);
    rememberVisit("u1", "/projects/archP/threads/1");
    rememberVisit("u1", "/projects/p2/threads/4");
    rememberVisit("u1", "/projects/p2/threads/3");

    const warm = sidebarThreads({ projects, q: "", recents: recentThreads("u1"), threadsOf: (pid) => cache[pid] });
    expect(warm).toHaveLength(10);
    expect(warm[0]).toMatchObject({ pid: "p2", no: 3, projectName: "Sup2API" });
    expect(warm.some((x) => x.pid === "p2" && x.no === 4)).toBe(false);
    expect(warm.some((x) => x.pid === "archP")).toBe(false);
  });

  it("picks current, lastProject, or most recently visited non-session project", () => {
    const list = [proj("p1"), proj("p2"), proj("s1", { kind: "session" })];
    rememberVisit("u1", "/projects/p2");
    expect(targetProjectId(list, "p1", "/projects/p2", visitedAt("u1"))).toBe("p1");
    expect(targetProjectId(list, "s1", "/projects/p1", visitedAt("u1"))).toBe("p1");
    expect(targetProjectId(list, "", null, visitedAt("u1"))).toBe("p2");
  });
});

describe("ProjectSidebar component", () => {
  async function mountSidebar(opts: {
    path?: string;
    me?: UserView;
    projects?: ProjectView[];
    nodes?: NodeView[];
    cachedThreads?: Record<string, ThreadView[]>;
    qc?: QueryClient;
  } = {}) {
    const projects = opts.projects ?? [
      proj("p1", { name: "agent team", pinned: true, waiting: 2 }),
      proj("p2", { name: "sup2api", pinned: false }),
      proj("s1", { name: "修复登录跳转", kind: "session" }),
      proj("pArch", { name: "old-proj", archived: true }),
    ];
    const nodes = opts.nodes ?? ([{ id: "n1", name: "rc-erio", online: true, active_sessions: 1, max_active_sessions: 4, queued: 0, capacity: {} }] as NodeView[]);
    const qc = opts.qc ?? new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
    qc.setQueryData(keys.me, opts.me ?? ME);
    if (!qc.getQueryData(keys.projects)) qc.setQueryData(keys.projects, projects);
    if (!qc.getQueryData(keys.nodes)) qc.setQueryData(keys.nodes, nodes);
    for (const [pid, list] of Object.entries(opts.cachedThreads ?? {})) qc.setQueryData(keys.threads(pid), list);

    const fetchSpy = vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response("[]", { status: 200 }));
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/:p(.*)*", component: { template: "<div />" } }],
    });
    await router.push(opts.path ?? "/projects/p1");

    const w = mount(ProjectSidebar, {
      props: { me: opts.me ?? ME },
      global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] },
      attachTo: document.body,
    });
    cleanups.push(() => w.unmount());
    await flushPromises();
    return { w, router, qc, fetchSpy };
  }

  it("renders the 5 sections, toggles sessions-only filter, restores boardLink, folds pinned/archived, and renders footer", async () => {
    rememberBoard("u1", "/projects/p2/threads/9");
    rememberVisit("u1", "/projects/p1/threads/12");
    const { w } = await mountSidebar({
      cachedThreads: { p1: [thread(12, { title: "员工通信与审批", status: "review" })] },
    });

    // 1. Header + Inbox badge + Search button
    expect(w.text()).toContain("Agent Teams");
    expect(w.get("[data-testid=sidebar-inbox-badge]").text()).toBe("2");

    // 2. Four main entries: 项目 / 普通会话 (filter toggle) / 资料库 / 定时任务
    const links = w.findAll("a").map((a) => a.attributes("href"));
    expect(links).toContain("/projects");
    expect(links).toContain("/projects/p1/deliverables");
    const schedulesBtn = w.findAll("button").find((b) => b.text() === "定时任务")!;
    expect(schedulesBtn.attributes("aria-pressed")).toBeUndefined();

    // Clicking 普通会话 toggles the sessions-only filter without emitting navigate
    const sessionToggle = w.findAll("button").find((b) => b.text() === "普通会话")!;
    expect(sessionToggle.attributes("aria-pressed")).toBe("false");
    expect(sessionToggle.classes()).not.toContain("font-medium");
    await sessionToggle.trigger("click");
    expect(sessionToggle.attributes("aria-pressed")).toBe("true");
    expect(sessionToggle.classes()).toContain("font-medium");
    expect(w.emitted("navigate")).toBeUndefined();
    expect(w.findAll("a").some((a) => a.attributes("href") === "/projects/p1")).toBe(false);
    expect(w.findAll("a").some((a) => a.attributes("href") === "/sessions/s1")).toBe(true);
    expect(w.find("[data-testid=sidebar-recent-threads]").exists()).toBe(false);

    // Clicking 普通会话 again restores all groups and recent threads
    await sessionToggle.trigger("click");
    expect(sessionToggle.attributes("aria-pressed")).toBe("false");
    expect(w.findAll("a").some((a) => a.attributes("href") === "/projects/p1")).toBe(true);

    // 3. Three groups + useBoardLink on p2 + archived folded
    const p2Link = w.findAll("a").find((a) => a.text().includes("sup2api"))!;
    expect(p2Link.attributes("href")).toBe("/projects/p2/threads/9");

    expect(w.text()).not.toContain("old-proj");
    await w.findAll("button").find((b) => b.text().includes("已归档"))!.trigger("click");
    expect(w.text()).toContain("old-proj");

    // Collapsible 已置顶 persisted in localStorage
    const pinBtn = w.findAll("button").find((b) => b.text() === "已置顶")!;
    await pinBtn.trigger("click");
    expect(localStorage.getItem("at:pinned-projects-folded:u1")).toBe("1");
    expect(w.findAll("a").some((a) => a.attributes("href") === "/projects/p1")).toBe(false);

    // 4. Recent threads with ThreadMark
    const rec = w.get("[data-testid=sidebar-recent-threads]");
    expect(rec.text()).toContain("#12 员工通信与审批");
    expect(rec.find("[data-mark=wait]").exists()).toBe(true);

    // 5. Footer: desktop node status + settings gear + avatar (/me) + "+ 新建会话" (/sessions/new)
    expect(w.text()).toContain("节点 1 / 1 在线");
    expect(w.get("a[aria-label=设置]").attributes("href")).toBe("/settings/team");
    expect(w.get("a[aria-label=我的]").attributes("href")).toBe("/me");
    const newSession = w.findAll("a").find((a) => a.text().includes("新建会话"))!;
    expect(newSession.attributes("href")).toBe("/sessions/new");

    await newSession.trigger("click");
    expect(w.emitted("navigate")?.length).toBeGreaterThanOrEqual(1);
  });

  it("does not prune recent threads against stale or invalidated caches, and prunes once fresh data arrives", async () => {
    vi.spyOn(Date, "now").mockReturnValue(5_000);
    const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
    // Old cached lists captured at t=1000 BEFORE the user visited p1#99 and pNew#5
    qc.setQueryData(keys.projects, [proj("p1", { name: "agent team" })], { updatedAt: 1_000 });
    qc.setQueryData(keys.nodes, [], { updatedAt: 1_000 });
    qc.setQueryData(keys.threads("p1"), [thread(12, { title: "旧串" })], { updatedAt: 1_000 });

    rememberVisit("u1", "/projects/p1/threads/99");
    rememberVisit("u1", "/projects/pNew/threads/5");

    const { qc: mountedQc } = await mountSidebar({ qc });
    expect(recentThreads("u1").map((t) => `${t.pid}#${t.no}`)).toEqual(["pNew#5", "p1#99"]);

    // Invalidated cache (like restoreCache from IndexedDB while refetch is still in flight) never prunes either
    const p1Query = mountedQc.getQueryCache().find({ queryKey: keys.threads("p1"), exact: true })!;
    p1Query.setState({ data: [thread(12)], dataUpdatedAt: 6_000, isInvalidated: true });
    await nextTick();
    expect(recentThreads("u1").map((t) => `${t.pid}#${t.no}`)).toEqual(["pNew#5", "p1#99"]);

    // Fresh non-invalidated p1 thread list arrives at t=7000 and still lacks #99 -> p1#99 is pruned, pNew#5 stays
    mountedQc.setQueryData(keys.threads("p1"), [thread(12)], { updatedAt: 7_000 });
    await nextTick();
    expect(recentThreads("u1").map((t) => `${t.pid}#${t.no}`)).toEqual(["pNew#5"]);

    // Fresh non-invalidated projects list arrives at t=8000 without pNew -> pNew#5 is pruned too
    mountedQc.setQueryData(keys.projects, [proj("p1", { name: "agent team" })], { updatedAt: 8_000 });
    await nextTick();
    expect(recentThreads("u1")).toEqual([]);
  });

  it("isolates folded state, session filter and recent items when switching users", async () => {
    localStorage.setItem("at:pinned-projects-folded:u1", "1");
    rememberVisit("u1", "/projects/p1/threads/12");
    rememberVisit("u2", "/projects/p2/threads/3");

    const { w } = await mountSidebar({
      me: ME,
      cachedThreads: {
        p1: [thread(12, { title: "Alice 的讨论串" })],
        p2: [thread(3, { title: "Bob 的讨论串", project_id: "p2" })],
      },
    });

    // u1 starts with pinned folded and Alice's recent thread
    expect(w.findAll("a").some((a) => a.attributes("href") === "/projects/p1")).toBe(false);
    expect(w.get("[data-testid=sidebar-recent-threads]").text()).toContain("#12 Alice 的讨论串");

    const sessionToggle = w.findAll("button").find((b) => b.text() === "普通会话")!;
    await sessionToggle.trigger("click");
    expect(sessionToggle.attributes("aria-pressed")).toBe("true");

    // Switch to u2 -> pinned unfolds, sessionsOnly resets, and Bob's recent thread shows
    await w.setProps({ me: ME2 });
    await nextTick();
    expect(sessionToggle.attributes("aria-pressed")).toBe("false");
    expect(w.findAll("a").some((a) => a.attributes("href") === "/projects/p1")).toBe(true);
    expect(w.get("[data-testid=sidebar-recent-threads]").text()).toContain("#3 Bob 的讨论串");
    expect(w.get("[data-testid=sidebar-recent-threads]").text()).not.toContain("#12");
  });

  it("searches cached threads with filterThreads without firing any network requests (D4), and toggles search off cleanly", async () => {
    const { w, fetchSpy } = await mountSidebar({
      cachedThreads: {
        p1: [thread(12, { title: "移动端抽屉改造" }), thread(15, { title: "数据库索引优化" })],
        // p2 intentionally has NO cached threads in QueryClient
      },
    });
    fetchSpy.mockClear();

    const searchBtn = w.get("button[aria-label=搜索]");
    await searchBtn.trigger("click");
    const input = w.get("input");
    await input.setValue("#12");
    await flushPromises();

    expect(w.get("[data-testid=sidebar-recent-threads]").text()).toContain("#12 移动端抽屉改造");
    expect(w.get("[data-testid=sidebar-recent-threads]").text()).not.toContain("#15");
    expect(fetchSpy).not.toHaveBeenCalled();

    await input.setValue("sup2api");
    await flushPromises();
    expect(w.text()).toContain("sup2api");
    expect(fetchSpy).not.toHaveBeenCalled();

    // Toggling search button again closes search and clears query
    await searchBtn.trigger("click");
    expect(w.find("input").exists()).toBe(false);
    expect(w.get("[data-testid=sidebar-recent-threads]").text()).toContain("#15 数据库索引优化");
  });

  it("ignores sessionsOnly filter while searching so projects and threads are still found, and keeps exact-active links without font-medium", async () => {
    const { w } = await mountSidebar({
      path: "/projects",
      cachedThreads: { p1: [thread(12, { title: "移动端抽屉改造" })] },
    });

    // Exact-active SideLink (/projects) has bg-accent without font-medium
    const projectsEntry = w.findAll("a").find((a) => a.attributes("href") === "/projects")!;
    expect(projectsEntry.classes()).toContain("bg-accent");
    expect(projectsEntry.classes()).not.toContain("font-medium");

    // Enable sessionsOnly: projects and recent threads are hidden
    const sessionToggle = w.findAll("button").find((b) => b.text() === "普通会话")!;
    await sessionToggle.trigger("click");
    expect(w.text()).not.toContain("sup2api");
    expect(w.find("[data-testid=sidebar-recent-threads]").exists()).toBe(false);

    // Typing a query ignores sessionsOnly and finds matching projects and cached threads
    await w.get("button[aria-label=搜索]").trigger("click");
    const input = w.get("input");
    await input.setValue("sup2api");
    await flushPromises();
    expect(w.text()).toContain("sup2api");

    await input.setValue("#12");
    await flushPromises();
    expect(w.get("[data-testid=sidebar-recent-threads]").text()).toContain("#12 移动端抽屉改造");

    // Closing search returns to the active sessionsOnly filter
    await w.get("button[aria-label=关闭]").trigger("click");
    expect(w.text()).not.toContain("sup2api");
    expect(w.findAll("a").some((a) => a.attributes("href") === "/sessions/s1")).toBe(true);
  });
});

describe("Me page shortcuts", () => {
  it("exposes LanguageMenu and SwitchServerButton on the account card", async () => {
    vi.spyOn(window.navigator, "userAgent", "get").mockReturnValue("Mozilla/5.0 Mobile AgentTeamsApp/0.1.0");
    const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
    qc.setQueryData(keys.me, ME);
    qc.setQueryData(keys.nodes, []);
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { template: "<div />" } }] });
    await router.push("/me");

    const w = mount(Me, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] }, attachTo: document.body });
    cleanups.push(() => w.unmount());
    await flushPromises();
    expect(w.find("button[aria-label=界面语言]").exists()).toBe(true);
    expect(w.find("button[aria-label=更换服务器]").exists()).toBe(true);
  });
});
