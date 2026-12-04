// @vitest-environment jsdom
// 工作流程 on Vue: the 默认启用 switch saves the flow at once, and 项目设置 → 高级 ticks flows as
// adjustments to their defaults (workflows_enabled / workflows_disabled), and 从模板新建 opens a
// template in the editor or adds all of them, asserted through the API client.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Component } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import AdvancedSection from "@/pages/projectSettings/AdvancedSection.vue";
import { toast } from "@/lib/toast";
import Workflows from "@/pages/settings/Workflows.vue";

type Route = [method: string, path: RegExp, body: unknown, status?: number];

function api(routes: Route[]) {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const path = new URL(req.url).pathname;
    const hit = routes.find(([m, re]) => m === req.method && re.test(path));
    return new Response(JSON.stringify(hit ? hit[2] : {}), { status: hit ? (hit[3] ?? 200) : 404, headers: { "Content-Type": "application/json" } });
  });
}

const bodies = (spy: ReturnType<typeof api>, method: string, re: RegExp) =>
  Promise.all(spy.mock.calls.map((c) => c[0] as Request).filter((r) => r.method === method && re.test(new URL(r.url).pathname)).map((r) => r.json()));

const calls = (spy: ReturnType<typeof api>, method: string) => spy.mock.calls.filter((c) => (c[0] as Request).method === method);

function mountWith(c: Component, props: Record<string, unknown> = {}) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  // The canvas (Vue Flow) needs layout APIs jsdom lacks; it is not under test here.
  return mount(c, { props, global: { plugins: [[VueQueryPlugin, { queryClient }], router, ElementPlus] as never[], stubs: { FlowEditor: true } }, attachTo: document.body });
}

beforeEach(() => {
  document.cookie = "agent_teams_csrf=tok";
});
afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});
enableAutoUnmount(afterEach);

const flow = (id: string, name: string, on: boolean) => ({
  id, name, description: "", enabled_by_default: on, created_at: "", updated_at: "",
  steps: [{ id: "s1", name: "第一步", role: "", optional: id === "b" }], edges: [],
});
const flows = [flow("a", "功能开发", true), flow("b", "调研排查", false)];

describe("Settings · 工作流程", () => {
  it("saves 默认启用 from the list switch with the rest of the flow unchanged", async () => {
    const spy = api([
      ["GET", /\/api\/workflows$/, { workflows: flows }],
      ["GET", /\/api\/roles$/, { roles: [] }],
      ["PUT", /\/api\/workflows\/b$/, { ...flows[1], enabled_by_default: true }],
    ]);
    const w = mountWith(Workflows);
    await flushPromises();
    expect(w.text()).toContain("开：所有项目自动启用这个流程");
    await w.get("[aria-label='调研排查 默认启用']").trigger("click");
    await flushPromises();
    expect(await bodies(spy, "PUT", /\/api\/workflows\/b$/)).toEqual([
      { name: "调研排查", description: "", enabled_by_default: true, steps: flows[1]!.steps, edges: [] },
    ]);
  });

  it("saves the detail switch of a saved flow at once, and an edit without 默认启用", async () => {
    const spy = api([
      ["GET", /\/api\/workflows$/, { workflows: flows }],
      ["GET", /\/api\/roles$/, { roles: [] }],
      ["PUT", /\/api\/workflows\/a$/, flows[0]],
    ]);
    const w = mountWith(Workflows);
    await flushPromises();
    await w.get("[aria-label='默认启用']").trigger("click");
    await flushPromises();
    await w.get("input[maxlength='40']").setValue("功能开发 2");
    await w.findAll("button").find((b) => b.text() === "保存")!.trigger("click");
    await flushPromises();
    const [toggle, edit] = await bodies(spy, "PUT", /\/api\/workflows\/a$/);
    expect(toggle).toMatchObject({ name: "功能开发", enabled_by_default: false });
    expect(edit).toMatchObject({ name: "功能开发 2" });
    expect(edit).not.toHaveProperty("enabled_by_default");
  });

  it("only changes the draft of an unsaved flow, then creates it with the switch's value", async () => {
    const spy = api([
      ["GET", /\/api\/workflows$/, { workflows: [] }],
      ["GET", /\/api\/roles$/, { roles: [] }],
      ["POST", /\/api\/workflows$/, flows[1]],
    ]);
    const w = mountWith(Workflows);
    await flushPromises();
    await w.findAll("button").find((b) => b.text() === "从空白开始")!.trigger("click");
    await w.get("[aria-label='默认启用']").trigger("click");
    await flushPromises();
    expect(spy.mock.calls.filter((c) => (c[0] as Request).method !== "GET")).toEqual([]);
    await w.findAll("button").find((b) => b.text() === "保存")!.trigger("click");
    await flushPromises();
    expect(await bodies(spy, "POST", /\/api\/workflows$/)).toEqual([expect.objectContaining({ name: "新流程", enabled_by_default: false })]);
  });
});

const tpl = (key: string, name: string, on: boolean) => ({
  key, name, description: `${name}的说明`, enabled_by_default: on,
  steps: [{ id: "s1", kind: "work", name: "确认需求", instructions: "", x: 0, y: 0 }, { id: "s2", kind: "decision", role: "lead", name: "选方案", instructions: "", x: 240, y: 0 }], edges: [],
});
const templates = [tpl("feature", "功能开发", true), tpl("bugfix", "Bug 修复", true), tpl("research", "调研排查", false), tpl("security", "安全审计", false)];
const button = (text: string) => [...document.querySelectorAll("button")].find((b) => b.textContent?.trim() === text)!;
const click = async (el: Element) => {
  (el as HTMLElement).click();
  await flushPromises();
};

describe("Settings · 工作流程 · 从模板新建", () => {
  const routes = (batch: Route): Route[] => [
    ["GET", /\/api\/workflows$/, { workflows: [flows[0]] }],
    ["GET", /\/api\/workflow-templates$/, { templates }],
    ["GET", /\/api\/roles$/, { roles: [] }],
    batch,
  ];
  const card = (key: string) => document.querySelector(`[data-template='${key}']`)!;

  it("shows the 4 templates with their suggested switch and opens one in the editor, unsaved", async () => {
    api(routes(["POST", /\/api\/workflows\/batch$/, {}]));
    const w = mountWith(Workflows);
    await flushPromises();
    await click(button("新建流程"));
    expect(document.querySelectorAll("[data-template]")).toHaveLength(4);
    expect(card("research").textContent).toContain("调研排查的说明");
    expect(card("research").textContent).toContain("组长"); // a lead step, not a role gone from the team
    expect(card("research").textContent).not.toContain("已不在团队");
    expect(card("feature").querySelector("[role=switch]")?.getAttribute("aria-checked")).toBe("true");
    expect(card("research").querySelector("[role=switch]")?.getAttribute("aria-checked")).toBe("false");
    await click(card("feature").querySelector("[role=switch]")!);
    await click(card("feature").querySelector("button")!);
    expect(w.text()).toContain("功能开发 2（未保存）"); // named apart from the saved 功能开发
    expect(w.get("[aria-label='默认启用']").attributes("aria-checked")).toBe("false");
  });

  it("adds all templates at once with each card's switch, and tells why it failed", async () => {
    const error = vi.spyOn(toast, "error").mockImplementation(() => "" as never);
    const spy = api(routes(["POST", /\/api\/workflows\/batch$/, { title: "Unprocessable Entity", status: 422, detail: "最多 20 个流程" }, 422]));
    mountWith(Workflows);
    await flushPromises();
    await click(button("新建流程"));
    await click(card("security").querySelector("[role=switch]")!);
    await click(button("一次添加全部"));
    const [body] = await bodies(spy, "POST", /\/api\/workflows\/batch$/);
    expect(body.workflows.map((f: { name: string; enabled_by_default: boolean }) => [f.name, f.enabled_by_default])).toEqual([
      ["功能开发 2", true],
      ["Bug 修复", true],
      ["调研排查", false],
      ["安全审计", true],
    ]);
    expect(error).toHaveBeenCalled();
    expect((document.querySelector(".el-overlay") as HTMLElement).style.display).not.toBe("none"); // the dialog stays open
  });

  it("adds all, closes the dialog, says how many and opens the first new flow, unless there are unsaved edits", async () => {
    const success = vi.spyOn(toast, "success").mockImplementation(() => "" as never);
    const added = { workflows: [flow("n1", "功能开发 2", true), flow("n2", "Bug 修复", true)] };
    api(routes(["POST", /\/api\/workflows\/batch$/, added, 201]));
    const w = mountWith(Workflows);
    await flushPromises();
    await click(button("新建流程"));
    await click(button("一次添加全部"));
    expect(success).toHaveBeenCalledWith("已添加 2 个流程");
    expect((document.querySelector(".el-overlay") as HTMLElement).style.display).toBe("none");
    expect(w.get("h2").text()).toBe("功能开发 2");

    await w.get("input[maxlength='40']").setValue("改了没保存");
    await click(button("新建流程"));
    await click(button("一次添加全部"));
    expect(success).toHaveBeenCalledTimes(2);
    expect(w.get("h2").text()).toBe("改了没保存"); // the unsaved edit stays open
  });

  it("says so when the templates fail to load", async () => {
    api([
      ["GET", /\/api\/workflows$/, { workflows: [] }],
      ["GET", /\/api\/workflow-templates$/, { title: "Internal Server Error", status: 500, detail: "boom" }, 500],
      ["GET", /\/api\/roles$/, { roles: [] }],
    ]);
    mountWith(Workflows);
    await flushPromises();
    await click(button("从模板新建"));
    await flushPromises();
    expect(document.body.textContent).toContain("模板加载失败");
    expect(document.querySelectorAll("[data-template]")).toHaveLength(0);
  });

  it("keeps the switch of a just-created flow off until the list has it", async () => {
    const spy = api([
      ["GET", /\/api\/workflows$/, { workflows: [] }],
      ["GET", /\/api\/roles$/, { roles: [] }],
      ["POST", /\/api\/workflows$/, flow("n1", "新流程", true)],
    ]);
    const w = mountWith(Workflows);
    await flushPromises();
    await w.findAll("button").find((b) => b.text() === "从空白开始")!.trigger("click");
    await w.findAll("button").find((b) => b.text() === "保存")!.trigger("click");
    await flushPromises();
    const sw = w.get("[aria-label='默认启用']");
    expect((sw.element as HTMLInputElement).disabled).toBe(true);
    await sw.trigger("click");
    await flushPromises();
    expect(calls(spy, "PUT")).toEqual([]);
    expect(sw.attributes("aria-checked")).toBe("true");
  });
});

describe("Project settings · 高级 · 工作流程", () => {
  const project = (enabled: string[], disabled: string[]) => ({
    id: "p1", name: "Agent", merge_policy: "pr", workflows_enabled: enabled, workflows_disabled: disabled,
    delivery: { approval_routing: "lead_first", lead_review_timeout_s: 120, notify_on_ask: true, merge_method: "squash", ci: { mode: "checks", required: [], appear_timeout_s: 300, timeout_s: 3600, on_missing: "pass" } },
  });

  it("ticks flows on by default, marks the others 需手动启用 and stores only the adjustments", async () => {
    const spy = api([
      ["GET", /\/api\/workflows$/, { workflows: flows }],
      ["GET", /\/api\/roles$/, { roles: [] }],
      ["PATCH", /\/api\/projects\/p1$/, {}],
    ]);
    const w = mountWith(AdvancedSection, { project: project(["gone"], []) });
    await flushPromises();
    const card = (id: string) => w.get(`[data-flow='${id}']`);
    expect(card("a").text()).toContain("默认启用，可取消");
    expect(card("b").text()).toContain("需手动启用");
    expect(card("a").find("input[type=checkbox]").element).toHaveProperty("checked", true);
    expect(card("b").find("input[type=checkbox]").element).toHaveProperty("checked", false);
    expect(w.text()).toContain("现在：启用了 1 个流程");

    await card("b").get("input[type=checkbox]").setValue(true);
    await flushPromises();
    await card("a").get("input[type=checkbox]").setValue(false);
    await flushPromises();
    expect(await bodies(spy, "PATCH", /\/api\/projects\/p1$/)).toEqual([
      { workflows_enabled: ["b"], workflows_disabled: [] },
      { workflows_enabled: [], workflows_disabled: ["a"] },
    ]);
  });
});
