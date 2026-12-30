// @vitest-environment jsdom
// 项目设置 on Vue: the grouped dialog, the phone's list and its pages, old addresses, 通知和确认, 岗位, and that a refused
// change goes back; 新建项目's draft and what follows creating; the one-time 开启通知 card.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, type Component } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { keys, useProject } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import EnablePush from "@/components/app/EnablePush.vue";
import { service } from "@/lib/browser/service";
import { flushDrafts, resetDraftMemory } from "@/lib/persist";
import { sectionOf, SETTINGS_GROUPS } from "@/lib/projectSettings";
import { permission } from "@/lib/pushDevice";
import { askForPush, pushPromptWaits } from "@/lib/pushPrompt";
import { toast } from "@/lib/toast";
import NewProject from "@/pages/NewProject.vue";
import GeneralSection from "@/pages/projectSettings/GeneralSection.vue";
import NotifySection from "@/pages/projectSettings/NotifySection.vue";
import ProjectSettingsDialog from "@/pages/projectSettings/ProjectSettingsDialog.vue";
import RolesSection from "@/pages/projectSettings/RolesSection.vue";

type Route = [method: string, path: RegExp, body: unknown, status?: number];

const project = {
  id: "p1", kind: "project", name: "Agent", icon: "", description: "", goal: "旧目标", context: "", archived: false, repos: [], work_mode: "worktree", merge_policy: "pr",
  auto_approve: false, auto_resume: false, agent_runs_per_thread: 8, observer: false, digest: true, roles_disabled: ["gone"], workflows_enabled: [], workflows_disabled: [],
  coordinator_pick: { agent: "", model: "", effort: "" }, lead_pick: { agent: "", model: "", effort: "" },
  delivery: { lead_review_timeout_s: 120, notify_on_ask: true, merge_method: "squash" },
} as unknown as ProjectView;
const settings = {
  enabled: true, types: { question: true, approval: true, acceptance: true, ai_request: true, milestone_done: true, observer_drift: true },
  digest: { enabled: true, time: "09:00" }, dnd: { enabled: false, start: "23:00", end: "08:00", timezone: "Asia/Shanghai" }, muted_projects: [],
};
const mine = { settings, push: { vapid_public_key: "", apns_configured: true }, unread_total: 0 };
const roles = [
  { tier: "lead", role: "lead", title: "组长" },
  { tier: "member", role: "dev", title: "开发", permission_mode: "bypassPermissions" },
  { tier: "member", role: "qa", title: "测试", permission_mode: "bypassPermissions" },
];

function api(routes: Route[]) {
  const all: Route[] = [...routes, ["GET", /\/api\/me$/, { id: "u1" }], ["GET", /\/api\/projects\/p1$/, project], ["GET", /\/api\/me\/notifications$/, mine], ["GET", /\/api\/roles$/, { roles }]];
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const path = new URL(req.url).pathname;
    const hit = all.find(([m, re]) => m === req.method && re.test(path));
    return new Response(JSON.stringify(hit ? hit[2] : {}), { status: hit ? (hit[3] ?? 200) : 404, headers: { "Content-Type": "application/json" } });
  });
}
const sent = (spy: ReturnType<typeof api>, method: string, re: RegExp) =>
  Promise.all(spy.mock.calls.map((c) => c[0] as Request).filter((r) => r.method === method && re.test(new URL(r.url).pathname)).map((r) => r.clone().json() as Promise<Record<string, unknown>>));

const nothing = { render: () => null };
async function mountWith(c: Component, at = "/", props: Record<string, unknown> = {}) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/projects/:pid/settings/:section?", component: nothing }, { path: "/:p(.*)*", component: nothing }] });
  await router.push(at);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  queryClient.setQueryData(keys.project("p1"), project);
  const w = mount(c, { props, global: { plugins: [[VueQueryPlugin, { queryClient }], router, ElementPlus] as never[] }, attachTo: document.body });
  await flushPromises();
  return { w, router, path: () => router.currentRoute.value.path };
}
/** A section with the cached project, as the board gives it. */
const live = (c: Component) =>
  defineComponent(() => {
    const p = useProject("p1");
    return () => (p.data.value ? h(c, { project: p.data.value }) : null);
  });
const width = (px: number) => {
  window.innerWidth = px;
  window.dispatchEvent(new Event("resize"));
};
const switchOn = (label: string) => document.querySelector(`[role=switch][aria-label='${label}']`)!;
const click = async (el: Element | null) => {
  (el as HTMLElement).click();
  await flushPromises();
};

beforeEach(() => {
  document.cookie = "agent_teams_csrf=tok";
  localStorage.clear();
  resetDraftMemory();
  width(1280);
  for (const kind of ["info", "success"] as const) vi.spyOn(toast, kind).mockImplementation(() => undefined as never);
});
afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
  permission.value = "unsupported";
});
enableAutoUnmount(afterEach);

/** The dialog as Main.vue opens it: the section of the address, changed in place. */
const Board = defineComponent({
  render() {
    const section = sectionOf(this.$route.params.section as string | undefined);
    return h(ProjectSettingsDialog, { project, section, onSection: (s: string) => void this.$router.replace(`/projects/p1/settings/${s}`) });
  },
});
const nav = () => [...document.querySelectorAll("[data-settings-nav]")].map((b) => b.getAttribute("data-settings-nav"));
const content = () => document.querySelector("[data-settings-content]");

describe("项目设置 dialog", () => {
  it("lists the 8 sections in two groups and switches between them", async () => {
    api([]);
    const { path } = await mountWith(Board, "/projects/p1/settings");
    expect(nav()).toEqual(["general", "environment", "delivery", "notifications", "models", "roles", "memory", "usage"]);
    expect(SETTINGS_GROUPS.map((g) => g.items.length)).toEqual([4, 5]);
    expect(content()?.textContent).toContain("项目目标");
    await click(document.querySelector("[data-settings-nav='models']"));
    expect(path()).toBe("/projects/p1/settings/models");
    expect(content()?.textContent).toContain("单任务子代理上限");
  });

  it("has 浏览器 only where there is a browser service", async () => {
    api([["GET", /\/browser$/, { default: "project", external_saved: false, external_saved_at: null, sites: [] }]]);
    await mountWith(Board, "/projects/p1/settings/browser");
    expect(nav()).toContain("browser");
    await vi.waitFor(() => expect(content()?.textContent).toContain("还没有登录过网站"));
  });
  it("leaves 浏览器 for the first section where there is none", async () => {
    api([["GET", /\/browser$/, { error: "没有启用", code: "browser_unavailable" }, 503]]);
    const { path } = await mountWith(Board, "/projects/p1/settings/browser");
    await flushPromises();
    expect(nav()).not.toContain("browser");
    expect(path()).toBe("/projects/p1/settings/general");
    service.heard();
  });

  it("sends an old address to the section that has its settings now", async () => {
    api([]);
    const { path } = await mountWith(Board, "/projects/p1/settings/advanced");
    expect(path()).toBe("/projects/p1/settings/delivery");
    expect(content()?.textContent).toContain("合并方式");
  });

  it("on a phone is a list first; a section is a page with a way back to it", async () => {
    width(390);
    api([]);
    const { path } = await mountWith(Board, "/projects/p1/settings");
    expect(document.querySelector("[data-settings-list]")).not.toBeNull();
    expect(content()).toBeNull();
    await click(document.querySelector("[data-settings-nav='roles']"));
    expect(path()).toBe("/projects/p1/settings/roles");
    expect(document.querySelector("[data-settings-list]")).toBeNull();
    expect(document.querySelector("[role=dialog] h2")?.textContent).toBe("岗位");
    await click(document.querySelector("[data-settings-back]"));
    expect(path()).toBe("/projects/p1/settings");
    expect(document.querySelector("[data-settings-list]")).not.toBeNull();
  });
});

describe("项目设置 · 通知和确认、岗位", () => {
  it("says when the observer runs, that it uses the model quota and what stays on without it, and saves the observer, digest and push switches", async () => {
    const spy = api([["PATCH", /\/projects\/p1$/, project], ["PUT", /\/me\/notifications$/, mine]]);
    const { w } = await mountWith(live(NotifySection));
    for (const said of ["每天早上 8 点和里程碑完成时", "会用你的模型额度", "关掉后，没推进、节点离线这类问题仍会提示"]) expect(w.text()).toContain(said);
    expect(switchOn("项目观察员").getAttribute("aria-checked")).toBe("false");
    await click(switchOn("项目观察员"));
    await click(switchOn("每日摘要"));
    await click(switchOn("本项目的推送"));
    expect(await sent(spy, "PATCH", /\/projects\/p1$/)).toEqual([{ observer: true }, { digest: false }]);
    expect(await sent(spy, "PUT", /\/me\/notifications$/)).toEqual([{ ...settings, muted_projects: ["p1"] }]);
  });

  it("lists member roles only, turns them off for this project and drops roles that are gone", async () => {
    const spy = api([["PATCH", /\/projects\/p1$/, project]]);
    const { w } = await mountWith(live(RolesSection));
    expect(w.findAll("[data-project-role]").map((r) => r.attributes("data-project-role"))).toEqual(["dev", "qa"]);
    await click(switchOn("在本项目使用 测试"));
    expect(await sent(spy, "PATCH", /\/projects\/p1$/)).toEqual([{ roles_disabled: ["qa"] }]);
  });

  it("puts a refused switch back and tells why", async () => {
    const error = vi.spyOn(toast, "error").mockImplementation(() => undefined as never);
    let refuse: (r: Response) => void = () => {};
    const spy = api([]);
    const normal = spy.getMockImplementation()!;
    const held = (status: number, detail: string) => () => refuse(new Response(JSON.stringify({ detail }), { status, headers: { "Content-Type": "application/json" } }));
    spy.mockImplementation((i, init) => (["PATCH", "PUT"].includes((i as Request).method) ? new Promise<Response>((r) => (refuse = r)) : normal(i, init)));
    await mountWith(live(NotifySection));
    for (const [label, before] of [["项目观察员", "false"], ["本项目的推送", "true"]] as const) {
      await click(switchOn(label));
      expect(switchOn(label).getAttribute("aria-checked"), label).not.toBe(before); // shown at once
      held(422, `${label}不行`)();
      await flushPromises();
      expect(switchOn(label).getAttribute("aria-checked"), label).toBe(before);
      expect(error).toHaveBeenLastCalledWith(`${label}不行`);
    }
  });

  it("puts a refused name back, and keeps a refused goal as an unsaved draft", async () => {
    vi.spyOn(toast, "error").mockImplementation(() => undefined as never);
    api([["PATCH", /\/projects\/p1$/, { detail: "不行" }, 422]]);
    const { w } = await mountWith(live(GeneralSection));
    const name = w.get("input[aria-label='项目名称']");
    await name.setValue("新名字");
    await name.trigger("blur");
    await flushPromises();
    expect((name.element as HTMLInputElement).value).toBe("Agent");
    await w.get("#project-goal").setValue("写了很久的新目标");
    const save = () => w.findAll("button").find((b) => b.text() === "保存");
    await save()!.trigger("click");
    await flushPromises();
    expect((w.get("#project-goal").element as HTMLTextAreaElement).value).toBe("写了很久的新目标");
    expect(save()).toBeDefined();
    await w.findAll("button").find((b) => b.text() === "取消")!.trigger("click");
    expect((w.get("#project-goal").element as HTMLTextAreaElement).value).toBe("旧目标");
  });
});

describe("新建项目", () => {
  const routes = (list: unknown[] = []): Route[] => [
    ["POST", /\/api\/projects$/, { id: "p9", name: "计费" }],
    ["GET", /\/api\/projects$/, list],
    ["GET", /\/api\/nodes$/, []],
  ];
  const fill = async (w: Awaited<ReturnType<typeof mountWith>>["w"]) => {
    await w.get("[data-new-goal]").setValue("上线计费");
    await w.get("[data-new-name]").setValue("计费");
  };

  it("asks for the goal, name and repositories; the rest is under 更多选项", async () => {
    api(routes());
    const { w } = await mountWith(NewProject);
    expect(w.text()).not.toContain("项目团队");
    expect(w.text()).not.toContain("项目指令");
    await w.get("[data-new-more]").trigger("click");
    expect(w.text()).not.toContain("交付方式");
    for (const t of ["项目指令", "工作方式", "模型"]) expect(w.text()).toContain(t);
  });

  it("keeps the draft of this user across leaving the page, and 清空 drops it", async () => {
    api(routes());
    const one = await mountWith(NewProject);
    await fill(one.w);
    one.w.unmount();
    flushDrafts();
    expect(Object.keys(localStorage).filter((k) => k.startsWith("draft:"))).toEqual(["draft:v2:u1:new-project:form"]);
    resetDraftMemory();
    const two = await mountWith(NewProject);
    expect((two.w.get("[data-new-goal]").element as HTMLTextAreaElement).value).toBe("上线计费");
    await two.w.get("[data-draft-restored] button").trigger("click");
    expect((two.w.get("[data-new-goal]").element as HTMLTextAreaElement).value).toBe("");
    expect(localStorage.getItem("draft:v2:u1:new-project:form")).toBeNull();
  });

  it("sends the goal, forgets the draft, goes to the home page and asks about notifications the first time", async () => {
    const spy = api(routes([{ id: "s1", kind: "session", name: "会话" }]));
    const { w, path } = await mountWith(NewProject);
    await fill(w);
    await w.get("form").trigger("submit");
    await flushPromises();
    const [body] = await sent(spy, "POST", /\/api\/projects$/);
    expect(body).toMatchObject({ name: "计费", goal: "上线计费", first_message: expect.stringContaining("上线计费") });
    expect(path()).toBe("/projects/p9/overview");
    expect(localStorage.getItem("draft:v2:u1:new-project:form")).toBeNull();
    expect(pushPromptWaits("u1")).toBe(true);
  });

  it("does not ask about notifications after a later project, and keeps the form when creating fails", async () => {
    vi.spyOn(toast, "error").mockImplementation(() => undefined as never);
    api([["POST", /\/api\/projects$/, { detail: "重名" }, 409], ...routes([project])]);
    const failed = await mountWith(NewProject);
    await fill(failed.w);
    await failed.w.get("form").trigger("submit");
    await flushPromises();
    expect((failed.w.get("[data-new-goal]").element as HTMLTextAreaElement).value).toBe("上线计费");
    failed.w.unmount();
    vi.restoreAllMocks();
    vi.spyOn(toast, "success").mockImplementation(() => undefined as never);
    api(routes([project]));
    const { w } = await mountWith(NewProject);
    await w.get("form").trigger("submit");
    await flushPromises();
    expect(pushPromptWaits("u1")).toBe(false);
  });
});

describe("开启通知？ card", () => {
  const card = () => document.querySelector("[data-enable-push]");

  it("shows once after the first project, only where the device can still be asked", async () => {
    api([]);
    permission.value = "prompt";
    (await mountWith(EnablePush)).w.unmount();
    expect(card()).toBeNull();
    askForPush("u1");
    permission.value = "granted";
    const { w } = await mountWith(EnablePush);
    expect(card()).toBeNull();
    permission.value = "prompt";
    await flushPromises();
    expect(card()).not.toBeNull();
    await click(document.querySelector("[data-enable-push-later]"));
    expect(card()).toBeNull();
    w.unmount();
    askForPush("u1");
    await mountWith(EnablePush);
    expect(card()).toBeNull();
  });

  it("asks the browser and goes away", async () => {
    vi.stubGlobal("Notification", { permission: "default", requestPermission: async () => "granted" });
    api([]);
    askForPush("u1");
    permission.value = "prompt";
    await mountWith(EnablePush);
    await click(document.querySelector("[data-enable-push-on]"));
    expect(permission.value).toBe("granted");
    expect(card()).toBeNull();
    expect(pushPromptWaits("u1")).toBe(false);
    vi.unstubAllGlobals();
  });
});
