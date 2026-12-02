import { describe, expect, it } from "vitest";
import type { FlowDraft, RoleView } from "@/api/views";
import { joinScenarios } from "./join";
import { agentChoices, agentTag, attendees, crossAgents, estimate, insertPanel, joinBadge, kindPatch, landerChoices, meetChoices, panelDefaults } from "./panel";

const base: FlowDraft = { name: "f", steps: [{ id: "s1", name: "需求", kind: "work" }], edges: [] };
const edgesOf = (d: FlowDraft) => (d.edges ?? []).map((e) => `${e.from}>${e.to}`);

describe("插入多人会审", () => {
  it("spreads cross reviews into plain steps after the chosen step", () => {
    const d = insertPanel(base, { ...panelDefaults(2), role: "dev", reviewRole: "qa" }, "LR", "s1");
    const steps = d.steps ?? [];
    expect(steps.map((s) => [s.id, s.kind, s.agent])).toEqual([
      ["s1", "work", undefined],
      ["s2", "work", "claude"],
      ["s3", "work", "codex"],
      ["s4", "review", "codex"],
      ["s5", "review", "claude"],
      ["s6", "meeting", undefined],
    ]);
    expect(edgesOf(d)).toEqual(["s1>s2", "s1>s3", "s2>s4", "s3>s5", "s4>s6", "s5>s6"]);
    expect(steps[5]?.meet).toEqual({ lander: "dev" });
    expect(steps[1]?.role).toBe("dev");
    expect(steps[3]?.role).toBe("qa");
    expect(new Set(steps.map((s) => s.x)).size).toBe(4); // laid out again: s1, copies, reviews, meeting
    expect(joinScenarios(d).map((j) => [j.step, j.kind])).toEqual([["s6", "parallel"]]);
  });

  it("everyone reviews every copy, with its own number of reviewers", () => {
    const d = insertPanel(base, { ...panelDefaults(3), mode: "all", reviewers: 2, reviewAgents: ["antigravity", ""] }, "TB");
    expect((d.steps ?? []).filter((s) => s.kind === "review").map((s) => s.agent)).toEqual(["antigravity", undefined]);
    expect(edgesOf(d)).toEqual(["s2>s5", "s3>s5", "s4>s5", "s2>s6", "s3>s6", "s4>s6", "s5>s7", "s6>s7"]);
    expect(attendees(d, "s7").map((a) => a.step.id)).toEqual(["s5", "s6"]);
  });

  it("cross reviewers run on the next copy's agent", () => {
    expect(crossAgents(["claude", "codex", "antigravity"])).toEqual(["codex", "antigravity", "claude"]);
    expect(panelDefaults(2)).toMatchObject({ agents: ["claude", "codex"], reviewAgents: ["codex", "claude"], mode: "cross" });
  });
});

describe("cost hint (§8)", () => {
  it("counts the user's example: 2 copies, 2 reviews, 2 attendees, landing and its gate = 8, about 4×", () => {
    const d = insertPanel(base, panelDefaults(2), "LR", "s1");
    expect(estimate(d, "s6")).toEqual({ tasks: 8, times: 4 });
    expect(estimate(d, "s2")).toBeUndefined(); // counted by the meeting
    expect(estimate(d, "s1")).toBeUndefined();
  });

  it("counts a Multi review of a Multi step and a Multi step alone", () => {
    const d: FlowDraft = {
      name: "f",
      steps: [
        { id: "w", name: "W", kind: "work", multi: { count: 3 } },
        { id: "r", name: "R", kind: "review", multi: { count: 2 } },
        { id: "m", name: "M", kind: "meeting" },
        { id: "x", name: "X", kind: "work", multi: { count: 4 } },
      ],
      edges: [{ from: "w", to: "r" }, { from: "r", to: "m" }],
    };
    expect(estimate(d, "m")).toEqual({ tasks: 3 + 2 + 2 + 2, times: 5 });
    expect(estimate(d, "w")).toBeUndefined();
    expect(estimate(d, "x")).toEqual({ tasks: 4, times: 4 });
  });
});

describe("step fields", () => {
  const roles = [
    { tier: "member", role: "dev", title: "开发", agents: [{ id: "a1", runtime: "codex", model: "gpt-5.5", enabled: true }] },
    { tier: "member", role: "qa", title: "测试", agents: [{ id: "a2", runtime: "claude", enabled: true }] },
  ] as unknown as RoleView[];

  it("lists any, the runtimes, then the step role's agents", () => {
    expect(agentChoices(roles, "dev").map((c) => c.value)).toEqual(["", "claude", "codex", "antigravity", "a1"]);
    expect(agentChoices(roles).map((c) => c.value)).toEqual(["", "claude", "codex", "antigravity", "a1", "a2"]);
    expect(agentTag({ agent: "a1", model: "x" }, agentChoices(roles))).toBe("开发 · Codex · gpt-5.5 · x");
    expect(agentTag({ agent: "codex", model: "gpt-5.5" }, agentChoices(roles))).toBe("Codex · gpt-5.5");
    expect(agentTag({}, agentChoices(roles))).toBe("");
  });

  it("keeps Multi on work and review only, Meet on meetings only", () => {
    const s = { id: "a", name: "A", kind: "work" as const, role: "dev", agent: "codex", multi: { count: 2 } };
    expect(kindPatch(s, "review")).toMatchObject({ multi: { count: 2 }, meet: undefined });
    expect(kindPatch(s, "decision")).toMatchObject({ multi: undefined });
    expect(kindPatch(s, "meeting")).toMatchObject({ role: "", agent: undefined, multi: undefined, meet: {} });
    expect(kindPatch(s, "approval")).toMatchObject({ role: "", agent: undefined });
  });

  it("offers the attendees as writer and host, the lead as host, roles and work steps as lander", () => {
    const d = insertPanel(base, panelDefaults(2), "LR", "s1");
    const c = meetChoices(d, "s6");
    expect(c.writers.map((w) => w.value)).toEqual(["s4", "s5"]);
    expect(c.hosts.map((w) => w.value)).toEqual(["s4", "s5", "lead"]);
    expect(landerChoices(d, [{ value: "dev", label: "开发" }, { value: "lead", label: "组长" }]).map((x) => x.value)).toEqual(["", "dev", "s1", "s2", "s3"]);
  });
});

describe("join badge", () => {
  const name = (id: string) => id.toUpperCase();
  it("says what each kind waits for", () => {
    expect(joinBadge({ step: "d", kind: "parallel", inputs: ["b", "c"], optional: true }, name)).toEqual({ label: "等全部", tip: ["等 B、C 都完成", "没建的可选步骤可以跳过"] });
    expect(joinBadge({ step: "d", kind: "conditional", inputs: ["b", "c"] }, name).label).toBe("只等走到的那条");
    const s = joinBadge({ step: "j", kind: "scenarios", inputs: ["p", "q", "r"], scenarios: [{ when: [{ step: "s", branch: "要" }], wait: ["p", "r"] }, { when: [], wait: ["q"] }] }, name);
    expect(s).toEqual({ label: "按分支等", tip: ["S 走“要” 时：等 P、R", "其他情况：等 Q"] });
    expect(joinBadge({ step: "j", kind: "generic", inputs: ["a", "b"] }, name).tip[0]).toContain("条件太多");
  });
});
