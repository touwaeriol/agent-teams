// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import { keys } from "@/api/queries";
import type { ProjectView, ThreadView, UserView } from "@/api/views";
import { rememberBoard, resetBoardMemory } from "@/components/shell/lastBoard";
import { lastProject } from "@/components/shell/lastProject";
import ProjectSidebar from "@/components/shell/ProjectSidebar.vue";
import { sidebarGroups, sidebarThreads, targetProjectId } from "@/components/shell/projects";
import { rememberVisit, resetRecentMemory, visitedAt } from "@/lib/recentNav";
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

beforeEach(() => {
  localStorage.clear();
  resetRecentMemory();
  resetBoardMemory();
  lastProject.value = null;
});

afterEach(() => {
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
    rememberVisit("u1", "/projects/p2/threads/4");
    rememberVisit("u1", "/projects/archP/threads/1");
    rememberVisit("u1", "/projects/p2/threads/3");

    const warm = sidebarThreads({ projects, q: "", recents: [
      { pid: "p2", no: 3, at: 300 },
      { pid: "p2", no: 4, at: 290 },
      { pid: "archP", no: 1, at: 280 },
      ...Array.from({ length: 12 }, (_, i) => ({ pid: "p1", no: i + 1, at: 100 + i })),
    ], threadsOf: (pid) => cache[pid] });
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
  async function mountSidebar(path = "/projects/p1", cachedThreads: Record<string, ThreadView[]> = {}) {
    const projects = [
      proj("p1", { name: "agent team", pinned: true, waiting: 2 }),
      proj("p2", { name: "sup2api", pinned: false }),
      proj("s1", { name: "修复登录跳转", kind: "session" }),
      proj("pArch", { name: "old-proj", archived: true }),
    ];
    const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
    qc.setQueryData(keys.me, ME);
    qc.setQueryData(keys.projects, projects);
    for (const [pid, list] of Object.entries(cachedThreads)) qc.setQueryData(keys.threads(pid), list);

    const fetchSpy = vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response("[]", { status: 200 }));
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/:p(.*)*", component: { template: "<div />" } }],
    });
    await router.push(path);

    const w = mount(ProjectSidebar, {
      props: { me: ME },
      global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] },
      attachTo: document.body,
    });
    await flushPromises();
    return { w, router, qc, fetchSpy };
  }

  it("renders the 5 sections, restores boardLink on project rows, folds pinned/archived, and emits navigate", async () => {
    rememberBoard("u1", "/projects/p2/threads/9");
    rememberVisit("u1", "/projects/p1/threads/12");
    const { w } = await mountSidebar("/projects/p1", {
      p1: [thread(12, { title: "员工通信与审批", status: "review" })],
    });

    // 1. Header + Inbox badge + Search button
    expect(w.text()).toContain("Agent Teams");
    expect(w.get("[data-testid=sidebar-inbox-badge]").text()).toBe("2");

    // 2. Four main entries
    const links = w.findAll("a").map((a) => a.attributes("href"));
    expect(links).toContain("/projects");
    expect(links).toContain("/sessions/s1");
    expect(links).toContain("/projects/p1/deliverables");
    expect(w.text()).toContain("定时任务");

    // 3. Three groups + useBoardLink on p2 + archived folded
    const p2Link = w.findAll("a").find((a) => a.text().includes("sup2api"))!;
    expect(p2Link.attributes("href")).toBe("/projects/p2/threads/9");

    expect(w.text()).not.toContain("old-proj");
    await w.findAll("button").find((b) => b.text().includes("已归档"))!.trigger("click");
    expect(w.text()).toContain("old-proj");

    // Collapsible 已置顶 persisted in localStorage
    expect(w.findAll("a").some((a) => a.attributes("href") === "/projects/p1")).toBe(true);
    const pinBtn = w.findAll("button").find((b) => b.text() === "已置顶")!;
    await pinBtn.trigger("click");
    expect(localStorage.getItem("at:pinned-projects-folded:u1")).toBe("1");
    expect(w.findAll("a").some((a) => a.attributes("href") === "/projects/p1")).toBe(false);

    // 4. Recent threads with ThreadMark
    const rec = w.get("[data-testid=sidebar-recent-threads]");
    expect(rec.text()).toContain("#12 员工通信与审批");
    expect(rec.find("[data-mark=wait]").exists()).toBe(true);

    // 5. Bottom avatar (/me) and "+ 新建会话" (/sessions/new), and clicking emits navigate
    const meLink = w.get("a[aria-label=我的]");
    expect(meLink.attributes("href")).toBe("/me");
    const newSession = w.findAll("a").find((a) => a.text().includes("新建会话"))!;
    expect(newSession.attributes("href")).toBe("/sessions/new");

    await newSession.trigger("click");
    expect(w.emitted("navigate")?.length).toBeGreaterThanOrEqual(1);
  });

  it("searches cached threads with filterThreads without firing any network requests (D4)", async () => {
    const { w, fetchSpy } = await mountSidebar("/projects/p1", {
      p1: [thread(12, { title: "移动端抽屉改造" }), thread(15, { title: "数据库索引优化" })],
      // p2 intentionally has NO cached threads in QueryClient
    });
    fetchSpy.mockClear();

    await w.get("button[aria-label=搜索]").trigger("click");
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
  });
});
