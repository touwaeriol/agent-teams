import { describe, expect, it } from "vitest";
import type { FlowDraft, RoleView } from "@/api/views";
import { joinScenarios } from "./join";
import { agentChoices, agentTag, crossAgents, estimate, insertPanel, joinBadge, kindPatch, panelDefaults } from "./panel";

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
      ["s6", "work", undefined],
    ]);
    expect(edgesOf(d)).toEqual(["s1>s2", "s1>s3", "s2>s4", "s3>s5", "s4>s6", "s5>s6"]);
    expect(steps[5]).toMatchObject({ name: "合并", role: "dev" });
    expect(steps[1]?.role).toBe("dev");
    expect(steps[3]?.role).toBe("qa");
    expect(new Set(steps.map((s) => s.x)).size).toBe(4); // laid out again: s1, copies, reviews, merge
    expect(joinScenarios(d).map((j) => [j.step, j.kind])).toEqual([["s6", "parallel"]]);
  });

  it("everyone reviews every copy, with its own number of reviewers", () => {
    const d = insertPanel(base, { ...panelDefaults(3), mode: "all", reviewers: 2, reviewAgents: ["antigravity", ""] }, "TB");
    expect((d.steps ?? []).filter((s) => s.kind === "review").map((s) => s.agent)).toEqual(["antigravity", undefined]);
    expect(edgesOf(d)).toEqual(["s2>s5", "s3>s5", "s4>s5", "s2>s6", "s3>s6", "s4>s6", "s5>s7", "s6>s7"]);
  });

  it("cross reviewers run on the next copy's agent", () => {
    expect(crossAgents(["claude", "codex", "antigravity"])).toEqual(["codex", "antigravity", "claude"]);
    expect(panelDefaults(2)).toMatchObject({ agents: ["claude", "codex"], reviewAgents: ["codex", "claude"], mode: "cross" });
  });
});

describe("cost hint (§8)", () => {
  it("counts a Multi step's copies, nothing on other steps", () => {
    const d: FlowDraft = { name: "f", steps: [{ id: "x", name: "X", kind: "work", multi: { count: 4 } }, { id: "y", name: "Y", kind: "work" }], edges: [] };
    expect(estimate(d, "x")).toEqual({ tasks: 4, times: 4 });
    expect(estimate(d, "y")).toBeUndefined();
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

  it("keeps Multi on work and review only", () => {
    const s = { id: "a", name: "A", kind: "work" as const, role: "dev", agent: "codex", multi: { count: 2 } };
    expect(kindPatch(s, "review")).toMatchObject({ multi: { count: 2 } });
    expect(kindPatch(s, "decision")).toMatchObject({ multi: undefined });
    expect(kindPatch(s, "approval")).toMatchObject({ role: "", agent: undefined });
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
