// @vitest-environment jsdom
// #81 K4 on whole pages: the session page's phone header (back · title · 会话信息 and ⋯), the overview's
// ‹ back and pin, the new-session header, the back button while a session or thread loads or is not found, and the
// node status that the phone thread menu keeps (the wide header shows it as an icon).
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h } from "vue";
import { createMemoryHistory, createRouter, RouterView } from "vue-router";
import { keys } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import MobileThreadBar from "@/components/app/thread/MobileThreadBar.vue";
import NewSession from "@/pages/NewSession.vue";
import Overview from "@/pages/Overview.vue";
import SessionPage from "@/pages/SessionPage.vue";
import ThreadPage from "@/pages/ThreadPage.vue";
import { resizeWindow, thread } from "./fixtures";

const session = { id: "s1", kind: "session", name: "修复登录跳转", archived: false, pinned: false, waiting: 0, repos: [], title_source: "generated" } as unknown as ProjectView;
const project = { id: "p1", kind: "project", name: "agent team", archived: false, pinned: false, waiting: 0, repos: [], work_mode: "clone" } as unknown as ProjectView;
const never = () => new Promise(() => {});

function phone() {
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("max-width"), addEventListener() {}, removeEventListener() {} }));
  resizeWindow(390);
}

/** Mounts the page at `path`. Data comes from `seed` (the query cache); `fetched` answers a request (undefined: 404), by default never, so the seeded cache stays. */
async function open(path: string, route: string, page: unknown, seed: (qc: QueryClient) => void = () => {}, fetched: (url: string) => unknown = never) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const body = await fetched(input instanceof Request ? input.url : String(input));
    return body === undefined ? new Response("{}", { status: 404 }) : new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
  });
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  seed(qc);
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: route, component: page as never }, { path: "/:p(.*)*", component: { render: () => null } }] });
  await router.push(path);
  const stubs = { ChatViewport: true, ThreadChat: true, LeadComposer: true, WakeupButton: true, SessionWorkspace: true, ThreadDetail: true, NewSessionControls: true, SessionRepos: true, NewSessionOptions: true };
  const w = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[], stubs } });
  await flushPromises();
  return { w, router };
}

const hasBackButton = (w: { get: (s: string) => { find: (s: string) => { exists: () => boolean } } }) => w.get("[data-mobile-topbar]").find("[data-back-button]").exists();

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

describe("session page on a phone", () => {
  const seed = (qc: QueryClient) => {
    qc.setQueryData(keys.project("s1"), session);
    qc.setQueryData(keys.threads("s1"), [thread(1, { id: "c1", project_id: "s1", title: "修复登录跳转" })]);
  };

  it("is back · the title · 会话信息 and ⋯, with no wide header", async () => {
    phone();
    const { w } = await open("/sessions/s1", "/sessions/:pid", SessionPage, seed);
    const bar = w.get("[data-mobile-topbar]");
    const labels = bar.findAll("button[aria-label]").map((b) => b.attributes("aria-label"));
    expect(labels[0]).toBe("项目"); // back to the project list
    expect(labels).toContain("显示会话信息");
    expect(bar.text()).toContain("修复登录跳转");
    expect(w.find('[data-testid="session-status"]').exists()).toBe(false); // the wide header's status pill
  });

  it("keeps the back button while loading and when the session is not found", async () => {
    phone();
    const loading = await open("/sessions/s1", "/sessions/:pid", SessionPage);
    expect(hasBackButton(loading.w)).toBe(true);
    const missing = await open("/sessions/s9", "/sessions/:pid", SessionPage, () => {}, () => undefined);
    expect(missing.w.text()).toContain("找不到这个会话");
    expect(hasBackButton(missing.w)).toBe(true);
  });
});

describe("thread page states on a phone", () => {
  it("keeps the back button when the thread is not found", async () => {
    phone();
    const { w } = await open("/projects/p1/threads/9", "/projects/:pid/threads/:no", ThreadPage, (qc) => qc.setQueryData(keys.threads("p1"), []), (url) => (url.includes("/threads") ? undefined : never()));
    expect(w.text()).toContain("找不到任务 #9");
    expect(hasBackButton(w)).toBe(true);
  });
});

describe("project home on a phone", () => {
  const home = (pinned: boolean) => ({ project: { ...project, pinned }, threads: [], waiting: [], findings: [], recent_deliverables: [], changes: { seen_at: null, items: [] }, milestones: { items: [], state: "none", rev: "" } });

  it("goes back to the project list and pins from the right", async () => {
    phone();
    let patched = false;
    const { w, router } = await open("/projects/p1/overview", "/projects/:pid/overview", Overview, (qc) => qc.setQueryData(keys.home("p1"), home(false)), (url) => {
      if (!/\/api\/projects\/p1$/.test(url)) return never();
      patched = true;
      return { ...project, pinned: true };
    });
    const bar = w.get("[data-mobile-topbar]");
    expect(hasBackButton(w)).toBe(true);
    const pin = bar.get("[data-overview-pin]");
    expect(pin.attributes("aria-pressed")).toBe("false");
    await pin.trigger("click");
    await flushPromises();
    expect(patched).toBe(true);
    await bar.get("[data-back-button]").trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/projects");
  });

  it("shows a pinned project's pin pressed", async () => {
    phone();
    const { w } = await open("/projects/p1/overview", "/projects/:pid/overview", Overview, (qc) => qc.setQueryData(keys.home("p1"), home(true)));
    expect(w.get("[data-overview-pin]").attributes("aria-pressed")).toBe("true");
  });
});

describe("new session on a phone", () => {
  it("has the top bar with back and 新建会话", async () => {
    phone();
    const { w } = await open("/sessions/new", "/sessions/new", NewSession);
    expect(hasBackButton(w)).toBe(true);
    expect(w.get("[data-mobile-topbar] h1").text()).toBe("新建会话");
  });
});

describe("phone thread menu", () => {
  it("keeps the node status as a read-only line at the top", async () => {
    phone();
    const t = thread(12, { id: "t12", title: "员工通信", members: [{ name: "dev-1", node: { id: "n1", name: "cvp", online: true } } as never] });
    const qc = new QueryClient();
    qc.setQueryData(keys.project("p1"), project);
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const w = mount(MobileThreadBar, { props: { thread: t }, attachTo: document.body, global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] } });
    await w.get('button[aria-label="任务 #12 的操作"]').trigger("click");
    await vi.waitFor(() => expect(document.querySelector("[data-menu-node]")).not.toBeNull());
    const line = document.querySelector("[data-menu-node]")!;
    expect(line.textContent).toContain("节点：cvp 在线");
    expect(line.getAttribute("role")).toBe("none");
    expect(line.querySelector('[data-node="online"]')).not.toBeNull();
    w.unmount();
  });
});
