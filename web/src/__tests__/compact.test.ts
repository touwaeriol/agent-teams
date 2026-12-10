// The compaction threshold (#157, lib/compact) and the Team page's draft helpers (team/team.ts): parsing and
// formatting 256k / 1.2M, the 100k–10M range, inheritance, per-agent support and the over-the-window check,
// what counts as changed, the selected role and the list rows' summaries.
import { describe, expect, it } from "vitest";
import type { RoleAgent, RoleView } from "@/api/views";
import { agentCompact, agentModel, compactProblem, effectiveThreshold, overWindow, parseTokens, tokenText } from "@/lib/compact";
import { newRole, roleProblems } from "@/lib/roles";
import { changeCount, changedRoles, planLabel, planSummary, roleReadiness, selectedIndex, teamOf } from "@/pages/settings/team/team";

const role = (patch: Partial<RoleView> = {}): RoleView => ({ ...newRole([], "#000"), ...patch });
const agent = (runtime: RoleAgent["runtime"], model = "", enabled = true): RoleAgent => ({ id: `${runtime}-${model}`, runtime, model, node_ids: [], enabled });

describe("parseTokens / tokenText", () => {
  it.each([
    ["256k", 256_000],
    ["256K", 256_000],
    ["1.2M", 1_200_000],
    ["1.25m", 1_250_000],
    ["600000", 600_000],
    ["600,000", 600_000],
    [" 1_000_000 ", 1_000_000],
    ["0.5k", 500],
  ])("reads %s as %d", (text, n) => expect(parseTokens(text)).toBe(n));

  it("reads empty as null and anything else as NaN", () => {
    expect(parseTokens("")).toBeNull();
    expect(parseTokens("  ")).toBeNull();
    for (const bad of ["abc", "25万", "1.2.3k", "-100k", "k", "1e6"]) expect(parseTokens(bad), bad).toBeNaN();
  });

  it.each([
    [256_000, "256k"],
    [500_000, "500k"],
    [1_000_000, "1M"],
    [1_200_000, "1.2M"],
    [1_250_000, "1.25M"],
    [10_000_000, "10M"],
    [123_456, "123456"],
    [1_000_500, "1000500"],
  ])("writes %d as %s and reads it back exactly", (n, text) => {
    expect(tokenText(n)).toBe(text);
    expect(parseTokens(text)).toBe(n);
  });

  it("writes nothing for no value", () => {
    expect(tokenText(null)).toBe("");
    expect(tokenText(undefined)).toBe("");
    expect(tokenText(NaN)).toBe("");
  });
});

describe("compactProblem", () => {
  it("takes empty and 100k–10M, refuses the rest with why", () => {
    expect([null, undefined, 100_000, 600_000, 10_000_000].map(compactProblem)).toEqual(["", "", "", "", ""]);
    expect(compactProblem(99_999)).toBe("压缩阈值要在 100k 到 10M 之间");
    expect(compactProblem(10_000_001)).toBe("压缩阈值要在 100k 到 10M 之间");
    expect(compactProblem(NaN)).toBe("写成 256k、1.2M 或 600000 这样的 token 数");
  });

  it("is part of the page's problems, named after the role", () => {
    expect(roleProblems([role({ tier: "coordinator", role: "coordinator", title: "统筹" }), role({ tier: "lead", role: "lead", title: "组长", compact_at_tokens: 50_000 })])).toEqual([
      "组长 的压缩阈值：压缩阈值要在 100k 到 10M 之间",
    ]);
  });
});

describe("effectiveThreshold", () => {
  it("is the role's own, else the team default, else the runtime's", () => {
    expect(effectiveThreshold({ compact_at_tokens: 256_000 }, { compact_at_tokens: 500_000 })).toEqual({ tokens: 256_000, source: "role" });
    expect(effectiveThreshold({ compact_at_tokens: null }, { compact_at_tokens: 500_000 })).toEqual({ tokens: 500_000, source: "team" });
    expect(effectiveThreshold({}, { compact_at_tokens: null })).toEqual({ tokens: null, source: "runtime" });
  });
});

describe("agentCompact / overWindow", () => {
  const windows = { "claude-opus-5-5": 1_000_000, "claude-sonnet-5-5": 200_000, "gpt-5.5": 400_000 };
  const r = role({ agents: [agent("claude"), agent("codex", "gpt-5.5"), agent("antigravity", "gemini-x"), agent("claude", "claude-sonnet-5-5", false)] });

  it("looks up the agent's model (the runtime's built-in one when empty)", () => {
    expect(agentModel(agent("claude"))).toBe("claude-opus-5-5");
    expect(agentModel(agent("codex"))).toBe("");
  });

  it("marks agents over their model's window, Antigravity builtin (unconfigurable), unknown windows never over", () => {
    const rows = agentCompact(r, 500_000, windows);
    expect(rows.map((x) => [x.state, x.window])).toEqual([
      ["ok", 1_000_000],
      ["over", 400_000],
      ["builtin", null],
      ["over", 200_000],
    ]);
    expect(overWindow(rows)).toEqual({ index: 1, model: "gpt-5.5", window: 400_000 });
    expect(agentCompact(r, 5_000_000, {}).map((x) => x.state)).toEqual(["ok", "ok", "builtin", "ok"]);
    expect(agentCompact(r, null, windows).map((x) => x.state)).toEqual(["ok", "ok", "builtin", "ok"]);
  });

  it("warns only for an enabled agent", () => {
    const rows = agentCompact(role({ agents: [agent("claude", "claude-sonnet-5-5", false), agent("claude")] }), 300_000, windows);
    expect(overWindow(rows)).toBeNull();
  });
});

describe("the Team draft", () => {
  const a = role({ id: "a", role: "a" });
  const b = role({ id: "b", role: "b" });
  const c = role({ id: "c", role: "c" });

  it("takes the server's body as is, a missing default as null", () => {
    const body = { roles: [b, role({ id: "co", tier: "coordinator", role: "coordinator" })], defaults: undefined };
    const t = teamOf(body);
    expect(t.roles.map((r) => r.role)).toEqual(["coordinator", "b"]);
    expect(t.defaults).toEqual({ compact_at_tokens: null });
    expect(teamOf(body)).toEqual(t);
    expect(teamOf({ roles: null, defaults: { compact_at_tokens: 500_000 } }).defaults).toEqual({ compact_at_tokens: 500_000 });
  });

  it("counts edited, new and removed roles", () => {
    const saved = [a, b, c];
    expect(changeCount(saved, saved)).toBe(0);
    expect([...changedRoles([a, { ...b, title: "B" }, c], saved)]).toEqual([1]);
    expect([...changedRoles([a, b, c, role({ role: "new" })], saved)]).toEqual([3]);
    expect(changeCount([a, { ...b, title: "B" }], saved)).toBe(2); // b edited, c removed
  });

  it("reads the selected role from ?role=", () => {
    expect(selectedIndex("2", 4)).toBe(2);
    expect(selectedIndex("4", 4)).toBeNull();
    expect(selectedIndex("x", 4)).toBeNull();
    expect(selectedIndex(undefined, 4)).toBeNull();
    expect(selectedIndex(["1"], 4)).toBeNull();
  });

  it("summarizes a row's plans and readiness", () => {
    expect(planLabel(agent("claude", "claude-opus-5-5"))).toBe("claude·opus-5-5");
    expect(planLabel(agent("antigravity"))).toBe("agy·默认");
    const nodes = [{ id: "n1", online: true, isolation: "agent_user", clis: [] }, { id: "n2", online: false, isolation: "agent_user", clis: [] }];
    const r = role({ agents: [{ ...agent("claude"), node_ids: ["n2"] }, agent("codex", "gpt-5.5", false), agent("antigravity")] });
    expect(planSummary(r, nodes)).toEqual([
      { label: "claude·默认", off: false, unready: true },
      { label: "codex·gpt-5.5", off: true, unready: false },
      { label: "agy·默认", off: false, unready: false },
    ]);
    expect(planSummary(r, null).some((p) => p.unready)).toBe(false);
    expect(roleReadiness(r, nodes)).toEqual({ ready: 1, total: 3 });
    expect(roleReadiness(r, null)).toBeNull();
  });
});
