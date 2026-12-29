import { afterEach, describe, expect, it } from "vitest";
import { reactive } from "vue";
import type { FlowTemplate, RoleView } from "@/api/views";
import { setLocale } from "@/i18n";
import * as flow from "./flow";
import { type FlowAdjust, DELIVERY_ID, deliveryPosition, lastSteps, addEdge, blankDraft, checkedFlows, draftOf, flowDirection, flowPreview, freeName, templateDraft, layout, looseSteps, newStepId, removeEdge, removeStep, roleChoices, roleLabel, toggleFlow, unlabeledBranches } from "./flow";

const role = (tier: string, key: string, title: string) => ({ tier, role: key, title }) as unknown as RoleView;
const team = [role("coordinator", "coordinator", "统筹"), role("lead", "lead", "组长"), role("member", "dev", "开发"), role("member", "qa", "测试")];

describe("workflow page logic", () => {
  afterEach(() => setLocale("zh-CN"));

  it("turns a template into a draft in the interface language, named apart and with the chosen switch", async () => {
    const t: FlowTemplate = {
      key: "feature", name: "功能开发", description: "做一个新功能或较大的改动：先定需求和方案，再拆开并行开发，审核、检查通过后合并。", enabled_by_default: true,
      steps: [{ id: "design", kind: "work", name: "需求和方案", instructions: "", x: 0, y: 130 }, { id: "x", name: "未知的文字 {a}", optional: true }],
      edges: [{ from: "design", to: "x", kind: "next" }, { from: "x", to: "design", kind: "reject", label: "未知标签" }],
    };
    const zh = templateDraft(t, false, [{ name: "功能开发" }]);
    expect(zh).toMatchObject({ name: "功能开发 2", enabled_by_default: false });
    expect(zh.steps?.[1]).toEqual({ id: "x", name: "未知的文字 {a}", instructions: "", optional: true });
    expect(zh.edges?.[0]).not.toHaveProperty("label");
    expect(t.steps?.[0]?.name).toBe("需求和方案"); // the template is not changed
    await setLocale("en");
    const en = templateDraft(t, true, []);
    expect(en.name).toBe("Feature development");
    expect(en.steps?.[0]?.name).not.toBe("需求和方案");
    expect(en).toMatchObject({ enabled_by_default: true, edges: [{ kind: "next" }, { label: "未知标签" }] });
  });

  it("offers member roles then the lead, and names unknown roles", () => {
    const choices = roleChoices(team);
    expect(choices.map((c) => c.value)).toEqual(["dev", "qa", "lead"]);
    expect(roleLabel("qa", choices)).toBe("测试");
    expect(roleLabel("", choices)).toBe("");
    expect(roleLabel(undefined, choices)).toBe("");
    expect(roleLabel("ghost", choices)).toContain("已不在团队");
    expect(roleLabel("lead", [])).toBe("组长"); // template previews pass no team

  });

  it("lays parallel branches out in one column and the join after them", () => {
    const steps = ["a", "b", "c", "d"].map((id) => ({ id, name: id, role: "dev" }));
    const edges = [
      { from: "a", to: "b", kind: "next" as const },
      { from: "a", to: "c", kind: "next" as const },
      { from: "b", to: "d", kind: "next" as const },
      { from: "c", to: "d", kind: "next" as const },
      { from: "d", to: "a", kind: "reject" as const },
    ];
    const pos = Object.fromEntries(layout(steps, edges).map((s) => [s.id, [s.x, s.y]]));
    expect(pos.a).toEqual([0, 0]);
    expect(pos.b?.[0]).toBe(pos.c?.[0]);
    expect(pos.b?.[1]).not.toBe(pos.c?.[1]);
    expect(pos.d?.[0]).toBeGreaterThan(pos.b?.[0] ?? 0);
  });

  it("lays a flow out top to bottom on request, centres parallel steps and tells which way a chart reads", () => {
    const steps = ["a", "b", "c", "d"].map((id) => ({ id, name: id }));
    const edges = [
      { from: "a", to: "b", kind: "next" as const },
      { from: "a", to: "c", kind: "next" as const },
      { from: "b", to: "d", kind: "next" as const },
      { from: "c", to: "d", kind: "next" as const },
      { from: "d", to: "a", kind: "reject" as const },
    ];
    const lr = layout(steps, edges);
    const tb = layout(steps, edges, "TB");
    const pos = Object.fromEntries(tb.map((s) => [s.id, [s.x, s.y]]));
    expect(pos.a).toEqual([0, 0]);
    expect(pos.b?.[1]).toBe(pos.c?.[1]);
    expect((pos.b?.[0] ?? 0) + (pos.c?.[0] ?? 0)).toBe(0); // centred under a
    expect(pos.d?.[1]).toBeGreaterThan(pos.b?.[1] ?? 0);
    expect(flowDirection(lr, edges)).toBe("LR");
    expect(flowDirection(tb, edges)).toBe("TB");
    expect(flowDirection(steps, [])).toBe("LR");
  });

  it("moves a step off the main line when an arrow skips over its column", () => {
    const steps = ["pick", "ask", "fix"].map((id) => ({ id, name: id }));
    const edges = [
      { from: "pick", to: "ask", kind: "branch" as const, label: "大" },
      { from: "pick", to: "fix", kind: "branch" as const, label: "小" },
      { from: "ask", to: "fix", kind: "next" as const },
    ];
    const pos = Object.fromEntries(layout(steps, edges).map((s) => [s.id, [s.x, s.y]]));
    expect(pos.pick?.[1]).toBe(0);
    expect(pos.fix?.[1]).toBe(0);
    expect(pos.ask?.[1]).toBeLessThan(0);
  });

  it("keeps edges unique and off their own step, and removing a step drops its edges", () => {
    let edges = addEdge([], { from: "a", to: "b", kind: "next" });
    edges = addEdge(edges, { from: "a", to: "b", kind: "next" });
    edges = addEdge(edges, { from: "a", to: "a", kind: "next" });
    edges = addEdge(edges, { from: "b", to: "a", kind: "reject" });
    expect(edges).toHaveLength(2);
    const d = removeStep({ name: "x", steps: [{ id: "a", name: "A", role: "" }, { id: "b", name: "B", role: "" }], edges }, "a");
    expect(d.steps?.map((s) => s.id)).toEqual(["b"]);
    expect(d.edges).toEqual([]);
  });

  it("removes only the edge of the key", () => {
    const d = {
      name: "x",
      steps: [{ id: "a", name: "A" }, { id: "b", name: "B" }],
      edges: [
        { from: "a", to: "b", kind: "next" as const },
        { from: "a", to: "b", kind: "branch" as const, label: "需要" },
      ],
    };
    expect(removeEdge(d, "a->b:next").edges).toEqual([d.edges[1]]);
    expect(removeEdge(d, "nope").edges).toEqual(d.edges);
  });

  it("starts blank with one step and no role, and finds free ids and names", () => {
    expect(blankDraft().steps?.map((s) => s.role)).toEqual([""]);
    expect("presets" in flow).toBe(false);
    expect(newStepId([{ id: "s1", name: "", role: "" }, { id: "s3", name: "", role: "" }])).toBe("s2");
    const flows = [{ name: "新流程" }, { name: "新流程 2" }] as never[];
    expect(freeName("新流程", flows)).toBe("新流程 3");
    expect(looseSteps({ name: "x", steps: [{ id: "a", name: "A", role: "" }, { id: "b", name: "B", role: "" }], edges: [] })).toEqual(["A", "B"]);
  });

  it("lays branches out like next edges and counts branches without a condition", () => {
    const steps = ["q", "a", "b"].map((id) => ({ id, name: id, role: "dev" }));
    const edges = [
      { from: "q", to: "a", kind: "branch" as const, label: "是" },
      { from: "q", to: "b", kind: "branch" as const },
    ];
    const pos = Object.fromEntries(layout(steps, edges).map((s) => [s.id, s.x]));
    expect(pos.a).toBe(pos.b);
    expect(pos.a).toBeGreaterThan(pos.q ?? 0);
    expect(unlabeledBranches({ name: "x", steps, edges })).toBe(1);
  });

  it("copies a saved flow out of Vue's reactive cache (the page opens it on load)", () => {
    const saved = reactive({ id: "wf1", name: "f", description: "", enabled_by_default: true, created_at: "", updated_at: "", steps: [{ id: "a", name: "A", role: "dev" }], edges: [] });
    const d = draftOf(saved);
    d.steps![0]!.name = "B";
    expect(saved.steps[0]!.name).toBe("A");
  });

  it("stores a project's flow choice as adjustments to the defaults", () => {
    const flows = [
      { id: "a", enabled_by_default: true },
      { id: "b", enabled_by_default: false },
      { id: "c", enabled_by_default: true },
    ];
    const none = { workflows_enabled: [], workflows_disabled: [] };
    expect(checkedFlows(flows, none)).toEqual(["a", "c"]);
    expect(checkedFlows(flows, { workflows_enabled: ["b", "gone"], workflows_disabled: ["c"] })).toEqual(["a", "b"]);
    const tick = (i: number, adj: FlowAdjust, on: boolean) => toggleFlow(flows, adj, flows[i]!, on);
    // default on: unticking turns it off, ticking again clears the adjustment
    expect(tick(0, none, false)).toEqual({ workflows_enabled: [], workflows_disabled: ["a"] });
    expect(tick(0, { workflows_enabled: [], workflows_disabled: ["a"] }, true)).toEqual(none);
    expect(tick(0, none, true)).toEqual(none);
    // default off: ticking turns it on, unticking clears it
    expect(tick(1, none, true)).toEqual({ workflows_enabled: ["b"], workflows_disabled: [] });
    expect(tick(1, { workflows_enabled: ["b"], workflows_disabled: [] }, false)).toEqual(none);
    expect(tick(1, none, false)).toEqual(none);
    // ids of deleted flows are dropped, the other adjustments stay
    expect(tick(1, { workflows_enabled: ["gone"], workflows_disabled: ["c", "old"] }, true)).toEqual({ workflows_enabled: ["b"], workflows_disabled: ["c"] });
  });

  it("draws a flow small: columns by depth, reject and branch notes", () => {
    const p = flowPreview({
      steps: [
        { id: "a", name: "开发", role: "dev" },
        { id: "b", name: "测试", role: "qa" },
        { id: "c", name: "文档", role: "dev" },
        { id: "d", name: "审查", role: "reviewer" },
      ],
      edges: [
        { from: "a", to: "b", kind: "next" },
        { from: "a", to: "c", kind: "next" },
        { from: "b", to: "d", kind: "branch", label: "通过" },
        { from: "d", to: "a", kind: "reject", label: "有问题" },
      ],
    });
    expect(p.columns.map((c) => c.map((s) => s.id))).toEqual([["a"], ["b", "c"], ["d"]]);
    expect(p.rejects).toEqual([{ from: "审查", to: "开发", label: "有问题" }]);
    expect(p.branches).toEqual([{ from: "测试", to: "审查", label: "通过" }]);
  });

  describe("the delivery, drawn after the steps", () => {
    const at = (id: string, x: number, y: number) => ({ id, name: id, x, y });
    const steps = [at("a", 0, 0), at("b", 240, -65), at("c", 240, 65)];
    const next = (from: string, to: string) => ({ from, to, kind: "next" as const });

    it("sits one column or row after the last steps, level with their middle", () => {
      expect(deliveryPosition(steps, "LR")).toEqual({ x: 480, y: 0 });
      expect(deliveryPosition(steps, "TB")).toEqual({ x: 240, y: 185 });
      expect(deliveryPosition([at("a", -500, 40)], "LR")).toEqual({ x: -260, y: 40 });
      expect(deliveryPosition([], "LR")).toEqual({ x: 0, y: 0 });
      for (const dir of ["LR", "TB"] as const) {
        const placed = layout(steps, [next("a", "b"), next("a", "c")], dir);
        const end = deliveryPosition(placed, dir);
        expect(placed.every((s) => (dir === "LR" ? s.x! < end.x : s.y! < end.y))).toBe(true);
        expect(dir === "LR" ? end.y : end.x).toBe(0);
      }
    });

    it("comes after every step no forward arrow leaves", () => {
      expect(lastSteps(steps, [next("a", "b"), next("a", "c"), { from: "c", to: "a", kind: "reject" }])).toEqual(["b", "c"]);
      expect(lastSteps(steps.slice(0, 2), [next("a", "b"), next("b", "a")])).toEqual(["b"]);
      expect(lastSteps([], [])).toEqual([]);
    });

    it("cannot be connected by hand", () => {
      expect(addEdge([], next(DELIVERY_ID, "a"))).toEqual([]);
      expect(addEdge([], next("a", DELIVERY_ID))).toEqual([]);
    });

    it("is kept by drafts of saved flows and templates, and is left out of a blank one where the server knows that", () => {
      expect(blankDraft(true).no_delivery).toBe(true);
      expect(blankDraft().delivery).toBe("pr"); // an older server
      expect(Object.keys(blankDraft())).not.toEqual(expect.arrayContaining(["ci"]));
      expect(Object.keys(blankDraft())).not.toEqual(expect.arrayContaining(["no_delivery"]));
      expect(draftOf({ id: "f", name: "f", description: "", steps: [], edges: [], delivery: "auto", ci: "off", no_delivery: false, enabled_by_default: true, created_at: "", updated_at: "" })).toMatchObject({ delivery: "auto", ci: "off", no_delivery: false });
      expect(templateDraft({ key: "k", name: "n", description: "", steps: [], edges: [], delivery: "report", ci: "background", no_delivery: true, enabled_by_default: true }, true, [])).toMatchObject({ delivery: "report", ci: "background", no_delivery: true });
    });
  });
});
