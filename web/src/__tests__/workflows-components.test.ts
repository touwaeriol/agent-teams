// @vitest-environment jsdom
// 工作流程 on Vue: 默认启用 and the delivery (the chart's fixed last step) save the flow at once, 项目设置 → 流程和交付
// switches flows as adjustments to their defaults (workflows_enabled / workflows_disabled) and opens the editor and gets
// back, and 从模板新建 opens a template in the editor or adds all of them, asserted through the API client.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, ref, type Component } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import DeliverySection from "@/pages/projectSettings/DeliverySection.vue";
import type { FlowDraft } from "@/api/views";
import { toast } from "@/lib/toast";
import FlowEditor from "@/pages/settings/workflows/FlowEditor.vue";
import { panelDefaults } from "@/pages/settings/workflows/panel";
import Workflows from "@/pages/settings/Workflows.vue";

// The canvas (Vue Flow) needs layout APIs jsdom lacks: the editor is left out, or its canvas alone.
const CANVAS = { VueFlow: true };
/** The page with the editor (its canvas stubbed), at an address the app has already gone to. */
async function mountAt(c: Component, at: string) {
  const router = newRouter();
  await router.push(at);
  const w = mountWith(c, {}, router, CANVAS);
  await flushPromises();
  return w;
}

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

const newRouter = () => createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });

function mountWith(c: Component, props: Record<string, unknown> = {}, router = newRouter(), stubs: Record<string, boolean> = { FlowEditor: true }) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return mount(c, { props, global: { plugins: [[VueQueryPlugin, { queryClient }], router, ElementPlus] as never[], stubs }, attachTo: document.body });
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
  steps: [{ id: "s1", name: "第一步", role: "", optional: id === "b" }], edges: [], delivery: id === "b" ? "report" : "pr", ci: id === "b" ? "off" : "checks", no_delivery: false,
});
/** As a server from before `ci` and `no_delivery` sends them. */
const fromOlder = <T extends { ci?: string; no_delivery?: boolean }>(list: T[]) => list.map(({ ci: _, no_delivery: __, ...f }) => f);
const bare = { ...flow("c", "日常维护", true), delivery: "report", no_delivery: true };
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
    expect(edit).not.toHaveProperty("delivery");
    expect(edit).not.toHaveProperty("ci");
    expect(edit).not.toHaveProperty("no_delivery");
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
    await flushPromises();
    await w.get("[aria-label='默认启用']").trigger("click");
    await flushPromises();
    expect(spy.mock.calls.filter((c) => (c[0] as Request).method !== "GET")).toEqual([]);
    await w.findAll("button").find((b) => b.text() === "保存")!.trigger("click");
    await flushPromises();
    expect(await bodies(spy, "POST", /\/api\/workflows$/)).toEqual([expect.objectContaining({ name: "新流程", enabled_by_default: false })]); // follow is left out: the server's default
  });
});

const tpl = (key: string, name: string, on: boolean) => ({
  key, name, description: `${name}的说明`, enabled_by_default: on, delivery: key === "research" ? "report" : "pr", ci: key === "research" ? "off" : "checks", no_delivery: false,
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
    expect(card("research").querySelector("[data-flow-delivery]")?.textContent).toContain("交报告，不开 PR");
    expect(card("research").querySelector("[data-flow-ci]")?.textContent).toBe("不看 CI");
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
    expect(body.workflows.map((f: { ci: string }) => f.ci)).toEqual(["checks", "checks", "off", "checks"]);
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
    await flushPromises();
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

describe("Settings · 工作流程 · 交付", () => {
  const routes = (put: Route): Route[] => [
    ["GET", /\/api\/workflows$/, { workflows: flows }],
    ["GET", /\/api\/roles$/, { roles: [] }],
    put,
  ];
  const option = (w: ReturnType<typeof mountWith>, v: string) => w.get(`[data-flow-inspector] [data-option='${v}']`);

  it("opens the asked flow with its delivery selected, offers no project default and saves a choice at once", async () => {
    const spy = api(routes(["PUT", /\/api\/workflows\/b$/, { ...flows[1], delivery: "auto" }]));
    const w = await mountAt(Workflows, "/settings/workflows?flow=b&select=delivery&from=/projects/p1/settings/delivery");
    expect(w.get("h2").text()).toBe("调研排查");
    expect(option(w, "report").attributes("aria-checked")).toBe("true");
    expect(w.findAll("[data-flow-inspector] [data-option]").map((o) => o.attributes("data-option"))).toEqual(["pr", "auto", "manual", "report", "checks", "background", "off"]);
    expect(option(w, "auto").text()).toContain("组长合并");
    expect(option(w, "auto").text()).toContain("由任务的组长合并 PR");
    expect(w.get("[data-flow-inspector]").text()).toContain("固定在最后");
    expect(w.get("[data-flow-inspector]").text()).not.toContain("删除步骤");
    await option(w, "auto").trigger("click");
    await flushPromises();
    expect(await bodies(spy, "PUT", /\/api\/workflows\/b$/)).toEqual([expect.objectContaining({ name: "调研排查", delivery: "auto", steps: flows[1]!.steps, edges: [] })]);
    expect(option(w, "auto").attributes("aria-checked")).toBe("true");
  });

  it("saves a CI choice at once and alone, also of a flow that ends in a report", async () => {
    const spy = api(routes(["PUT", /\/api\/workflows\/b$/, { ...flows[1], ci: "background" }]));
    const w = await mountAt(Workflows, "/settings/workflows?flow=b&select=delivery");
    expect(option(w, "off").attributes("aria-checked")).toBe("true");
    expect(option(w, "background").text()).toContain("组长不等 CI，收尾前看一眼结果，失败就安排修复");
    expect(w.text()).toContain("由组长照做，平台不拦合并。");
    expect(w.text()).toContain("交付：交报告，不开 PR · 不看 CI");
    await option(w, "background").trigger("click");
    await flushPromises();
    const [sent] = await bodies(spy, "PUT", /\/api\/workflows\/b$/);
    expect(sent).toMatchObject({ name: "调研排查", ci: "background" });
    expect(sent).not.toHaveProperty("delivery"); // left out: unchanged
    expect(option(w, "background").attributes("aria-checked")).toBe("true");
    expect(w.text()).toContain("交付：交报告，不开 PR · 后台兜底");
  });

  it("takes the delivery away and adds it back at once, as pr waiting for CI", async () => {
    let saved: Record<string, unknown> = flows[0]!;
    const sent: Record<string, unknown>[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const req = input as Request;
      const path = new URL(req.url).pathname;
      if (req.method === "PUT") {
        sent.push((await req.json()) as Record<string, unknown>);
        saved = { ...saved, ...sent.at(-1) };
      }
      const answer = path.endsWith("/workflows") ? { workflows: [saved, flows[1]] } : path.endsWith("/roles") ? { roles: [] } : path.endsWith("/workflow-templates") ? { templates } : saved;
      return new Response(JSON.stringify(answer), { status: 200, headers: { "Content-Type": "application/json" } });
    });
    const w = await mountAt(Workflows, "/settings/workflows?select=delivery");
    const canvas = () => w.getComponent({ name: "VueFlow" }).props() as unknown as { nodes: unknown[]; edges: unknown[] };
    expect([canvas().nodes.length, canvas().edges.length]).toEqual([2, 1]);
    expect(w.find("[data-add-delivery]").exists()).toBe(false);

    await w.get("[data-remove-delivery]").trigger("click");
    await flushPromises();
    expect(sent[0]).toMatchObject({ name: "功能开发", no_delivery: true });
    expect(sent[0]).not.toHaveProperty("delivery");
    expect([canvas().nodes.length, canvas().edges.length]).toEqual([1, 0]);
    expect(w.find("[data-flow-inspector]").exists()).toBe(false);
    expect(w.get("[data-no-delivery]").text()).toBe("没有交付：做完就结束");
    expect(w.text()).not.toContain("交付：开出 PR");
    expect(w.get("[aria-label='我的流程']").text()).not.toContain("开出 PR 就算完成");

    await w.get("[data-add-delivery]").trigger("click");
    await flushPromises();
    expect(sent[1]).toMatchObject({ no_delivery: false, delivery: "pr", ci: "checks" });
    expect([canvas().nodes.length, canvas().edges.length]).toEqual([2, 1]);
    expect(option(w, "pr").attributes("aria-checked")).toBe("true");
    expect(option(w, "checks").attributes("aria-checked")).toBe("true");
  });

  it("creates a blank flow without a delivery", async () => {
    const spy = api([...routes(["POST", /\/api\/workflows$/, { ...bare, id: "n1", name: "新流程" }]), ["GET", /\/api\/workflow-templates$/, { templates }]]);
    const w = await mountAt(Workflows, "/settings/workflows");
    await click(button("新建流程"));
    await click(button("从空白开始"));
    expect(w.find("[data-no-delivery]").exists()).toBe(true);
    await click(button("保存"));
    expect(await bodies(spy, "POST", /\/api\/workflows$/)).toEqual([expect.objectContaining({ name: "新流程", no_delivery: true })]);
  });

  it("creates a blank flow with the delivery added and changed before it is saved", async () => {
    const spy = api([...routes(["POST", /\/api\/workflows$/, flow("n1", "新流程", true)]), ["GET", /\/api\/workflow-templates$/, { templates }]]);
    const w = await mountAt(Workflows, "/settings/workflows?select=delivery");
    await click(button("新建流程"));
    await click(button("从空白开始"));
    await w.get("[data-add-delivery]").trigger("click");
    expect(option(w, "checks").attributes("aria-checked")).toBe("true");
    await option(w, "off").trigger("click");
    expect(calls(spy, "POST")).toEqual([]);
    await click(button("保存"));
    expect(await bodies(spy, "POST", /\/api\/workflows$/)).toEqual([expect.objectContaining({ name: "新流程", no_delivery: false, delivery: "pr", ci: "off" })]);
  });

  it("neither offers nor sends CI or a missing delivery on a server from before them", async () => {
    const spy = api([
      ["GET", /\/api\/workflows$/, { workflows: fromOlder(flows) }],
      ["GET", /\/api\/workflow-templates$/, { templates: fromOlder(templates) }],
      ["GET", /\/api\/roles$/, { roles: [] }],
      ["PUT", /\/api\/workflows\/a$/, fromOlder(flows)[0]],
      ["POST", /\/api\/workflows$/, fromOlder([flow("n1", "新流程", true)])[0]],
      ["POST", /\/api\/workflows\/batch$/, { workflows: [] }],
    ]);
    const w = await mountAt(Workflows, "/settings/workflows?select=delivery");
    const offered = () => w.findAll("[data-flow-inspector] [data-option]").map((o) => o.attributes("data-option"));
    expect(offered()).toEqual(["pr", "auto", "manual", "report"]);
    expect(w.text()).toContain("交付：开出 PR 就算完成");
    expect(w.text()).not.toMatch(/undefined|CI）| · /);
    expect(w.find("[data-remove-delivery], [data-add-delivery]").exists()).toBe(false);
    await option(w, "auto").trigger("click");
    await flushPromises();
    await click(button("新建流程"));
    expect(document.querySelector("[data-flow-ci]")).toBeNull();
    await click(button("一次添加全部"));
    await click(button("从空白开始"));
    expect(offered()).toEqual(["pr", "auto", "manual", "report"]);
    await click(button("保存"));
    const sent = [...(await bodies(spy, "PUT", /a$/)), ...(await bodies(spy, "POST", /workflows$/)), ...(await bodies(spy, "POST", /batch$/)).flatMap((b) => b.workflows)];
    expect(sent).toHaveLength(6);
    for (const f of sent) {
      expect(f).not.toHaveProperty("ci");
      expect(f).not.toHaveProperty("no_delivery");
    }
  });

  it("keeps the saved choice and tells why when it is refused", async () => {
    const error = vi.spyOn(toast, "error").mockImplementation(() => "" as never);
    api(routes(["PUT", /\/api\/workflows\/a$/, { detail: "不行" }, 422]));
    const w = await mountAt(Workflows, "/settings/workflows?select=delivery");
    await option(w, "auto").trigger("click");
    await flushPromises();
    expect(error).toHaveBeenCalledWith("不行");
    expect(option(w, "pr").attributes("aria-checked")).toBe("true");
  });

  it("goes back to the project's settings it was opened from", async () => {
    api(routes(["PUT", /none/, {}]));
    const from = "/projects/p1/settings/delivery";
    const w = await mountAt(Workflows, `/settings/workflows?from=${from}`);
    const back = w.get("[data-back-project-settings]");
    expect(back.text()).toBe("返回项目设置 · 流程和交付");
    await back.trigger("click");
    await flushPromises();
    expect(w.vm.$router.currentRoute.value.path).toBe(from);
  });
});

describe("The flow editor's delivery box", () => {
  type Box = { id: string; position: { x: number; y: number }; draggable?: boolean; connectable?: boolean; data: { delivery?: string; ci?: string } };
  async function editor(draft: FlowDraft) {
    api([]);
    const model = ref(draft);
    const Host = defineComponent(() => () => h(FlowEditor, { modelValue: model.value, roles: [], "onUpdate:modelValue": (d: FlowDraft) => (model.value = d) }));
    const w = mountWith(Host, {}, newRouter(), CANVAS);
    await flushPromises();
    const canvas = () => w.getComponent({ name: "VueFlow" });
    const boxes = () => canvas().props("nodes") as Box[];
    const press = async (text: string) => {
      await w.findAll("button").find((b) => b.text() === text)!.trigger("click");
      await flushPromises();
    };
    const last = () => boxes().at(-1)!;
    const into = () => (canvas().props("edges") as { source: string; target: string }[]).filter((e) => e.target === last().id).map((e) => e.source);
    return { w, model, canvas, boxes, last, into, press };
  }
  const steps = [{ id: "a", name: "需求", x: 0, y: 0 }, { id: "b", name: "开发", x: 240, y: 0 }];
  const edges = [{ from: "a", to: "b", kind: "next" as const }];

  it("is the only box of an empty flow, and moves behind the first step", async () => {
    const { model, boxes, last, into, press } = await editor({ name: "空", delivery: "pr", ci: "background", steps: [], edges: [] });
    expect(boxes()).toHaveLength(1);
    expect(last()).toMatchObject({ draggable: false, connectable: false, data: { delivery: "开出 PR 就算完成", ci: "后台兜底" } });
    await press("添加步骤");
    expect(model.value.steps).toHaveLength(1);
    expect(last().position.x).toBeGreaterThan(boxes()[0]!.position.x);
    expect(into()).toEqual([model.value.steps![0]!.id]);
  });

  it("stays last when the chart turns, grows a panel or loses a step, and is never stored as a step", async () => {
    const { w, model, canvas, boxes, last, into, press } = await editor({ name: "f", steps, edges, delivery: "report" });
    expect(last()).toMatchObject({ position: { x: 480, y: 0 }, data: { delivery: "交报告，不开 PR" } });
    w.getComponent({ name: "ElRadioGroup" }).vm.$emit("update:modelValue", "TB");
    await flushPromises();
    expect(last().position.y).toBeGreaterThan(Math.max(...boxes().slice(0, -1).map((b) => b.position.y)));

    w.getComponent({ name: "PanelDialog" }).vm.$emit("insert", panelDefaults());
    await flushPromises();
    expect(boxes().length).toBeGreaterThan(3);
    expect(last().position.y).toBeGreaterThan(Math.max(...boxes().slice(0, -1).map((b) => b.position.y)));

    canvas().vm.$emit("connect", { source: last().id, target: "a" });
    canvas().vm.$emit("node-click", { node: { id: "b" } });
    await flushPromises();
    await press("删除步骤");
    expect(into()).not.toContain("b");
    expect(into().length).toBeGreaterThan(0);
    expect(JSON.stringify(model.value)).not.toContain(last().id);
    expect(model.value.delivery).toBe("report");
  });
});

describe("Project settings · 流程和交付", () => {
  const project = (enabled: string[], disabled: string[]) => ({
    id: "p1", name: "Agent", workflows_enabled: enabled, workflows_disabled: disabled,
    delivery: { lead_review_timeout_s: 120, notify_on_ask: true, merge_method: "squash" },
  });
  const routes: Route[] = [
    ["GET", /\/api\/workflows$/, { workflows: flows }],
    ["GET", /\/api\/roles$/, { roles: [] }],
    ["PATCH", /\/api\/projects\/p1$/, {}],
  ];

  it("switches flows on by default, marks the others 需手动启用, draws their delivery and stores only the adjustments", async () => {
    const spy = api(routes);
    const w = mountWith(DeliverySection, { project: project(["gone"], []) });
    await flushPromises();
    const card = (id: string) => w.get(`[data-flow='${id}']`);
    const on = (id: string) => card(id).get("[role=switch]").attributes("aria-checked");
    expect(card("a").text()).toContain("默认启用");
    expect(card("b").text()).toContain("需手动启用");
    expect([on("a"), on("b")]).toEqual(["true", "false"]);
    expect(card("a").get("[data-flow-delivery]").text()).toContain("开出 PR 就算完成");
    expect(card("b").get("[data-flow-delivery]").text()).toContain("交报告，不开 PR");
    expect(card("a").get("[data-flow-steps]").find("[data-flow-delivery]").exists()).toBe(false); // it never covers the steps, which scroll on their own
    expect(card("a").get("[data-flow-ci]").text()).toBe("等 CI 通过");
    expect(card("b").get("[data-flow-ci]").text()).toBe("不看 CI");
    expect(w.text()).toContain("当前启用了 1 个流程；没选流程的任务，有代码改动时 PR 留给人合并。");

    await card("b").get("[role=switch]").trigger("click");
    await flushPromises();
    await card("a").get("[role=switch]").trigger("click");
    await flushPromises();
    expect(await bodies(spy, "PATCH", /\/api\/projects\/p1$/)).toEqual([
      { workflows_enabled: ["b"], workflows_disabled: [] },
      { workflows_enabled: [], workflows_disabled: ["a"] },
    ]);
  });

  it("draws neither the delivery nor an arrow to it for a flow without one", async () => {
    api([["GET", /\/api\/workflows$/, { workflows: [bare] }], ...routes.slice(1)]);
    const w = mountWith(DeliverySection, { project: project([], []) });
    await flushPromises();
    const card = w.get("[data-flow='c']");
    expect(card.text()).toContain("第一步");
    expect(card.find("[data-flow-delivery]").exists()).toBe(false);
    expect(card.text()).not.toMatch(/→|交报告|CI/);
  });

  it("draws no CI line for flows of a server from before it", async () => {
    api([["GET", /\/api\/workflows$/, { workflows: fromOlder(flows) }], ...routes.slice(1)]);
    const w = mountWith(DeliverySection, { project: project([], []) });
    await flushPromises();
    expect(w.findAll("[data-flow-delivery]")).toHaveLength(2);
    expect(w.find("[data-flow-ci]").exists()).toBe(false);
    expect(w.text()).not.toContain("undefined");
  });

  it("has no delivery or CI of the project's own, and opens the editor on a flow's delivery, to come back here", async () => {
    api(routes);
    const w = mountWith(DeliverySection, { project: project([], []) });
    await flushPromises();
    expect(w.find("[data-option]").exists()).toBe(false);
    expect(w.text()).not.toContain("项目默认");
    expect(w.text()).not.toContain("GitHub CI");
    expect(w.findAll(".el-select")).toHaveLength(1); // the merge method
    await w.get("[data-edit-flow='b']").trigger("click");
    await flushPromises();
    expect(w.vm.$router.currentRoute.value).toMatchObject({ path: "/settings/workflows", query: { flow: "b", select: "delivery", from: "/projects/p1/settings/delivery" } });
  });
});
