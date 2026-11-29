// @vitest-environment jsdom
// 工作流程 on Vue: the 默认启用 switch saves the flow at once, and 项目设置 → 高级 ticks flows as
// adjustments to their defaults (workflows_enabled / workflows_disabled), asserted through the API client.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Component } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import AdvancedSection from "@/pages/projectSettings/AdvancedSection.vue";
import Workflows from "@/pages/settings/Workflows.vue";

type Route = [method: string, path: RegExp, body: unknown];

function api(routes: Route[]) {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const path = new URL(req.url).pathname;
    const hit = routes.find(([m, re]) => m === req.method && re.test(path));
    return new Response(JSON.stringify(hit ? hit[2] : {}), { status: hit ? 200 : 404, headers: { "Content-Type": "application/json" } });
  });
}

const bodies = (spy: ReturnType<typeof api>, method: string, re: RegExp) =>
  Promise.all(spy.mock.calls.map((c) => c[0] as Request).filter((r) => r.method === method && re.test(new URL(r.url).pathname)).map((r) => r.json()));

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
    await w.findAll("button").find((b) => b.text() === "新流程")!.trigger("click");
    await w.get("[aria-label='默认启用']").trigger("click");
    await flushPromises();
    expect(spy.mock.calls.filter((c) => (c[0] as Request).method !== "GET")).toEqual([]);
    await w.findAll("button").find((b) => b.text() === "保存")!.trigger("click");
    await flushPromises();
    expect(await bodies(spy, "POST", /\/api\/workflows$/)).toEqual([expect.objectContaining({ name: "新流程", enabled_by_default: false })]);
  });
});

describe("Project settings · 高级 · 工作流程", () => {
  const project = (enabled: string[], disabled: string[]) => ({
    id: "p1", name: "Agent", merge_policy: "pr", workflows_enabled: enabled, workflows_disabled: disabled,
    delivery: { approval_routing: "lead_first", lead_review_timeout_s: 120, notify_on_ask: true, allow_workflow_edits: false, merge_method: "squash" },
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
