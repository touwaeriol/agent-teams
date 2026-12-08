// Switching the lead's / coordinator's model (#143): chip states, agent tabs, row hints, bodies, toasts, the card line.
import { describe, expect, it } from "vitest";
import { agentTabs, chipOf, scopeRole, crossRuntime, modelRows, RESET_BODY, resultText, rowHint, startAgents, switchBody, switchedText, type AgentChoice, type ModelState } from "@/lib/modelSwitch";

const claude: AgentChoice = { id: "a1", runtime: "claude", model: "claude-opus-5-5", enabled: true, ready: true, reason: "" };
const codex: AgentChoice = { id: "a2", runtime: "codex", model: "gpt-5.5", enabled: false, ready: true, reason: "" };
const agy: AgentChoice = { id: "a3", runtime: "antigravity", model: "", enabled: true, ready: false, reason: "没有已登录 Antigravity 的在线节点" };
const base: ModelState = {
  scope: "thread", employee: "lead-1", runtime: "claude", model: "claude-opus-5-5", override: "", inherited: "claude-opus-5-5", session: "", live: true, members: [],
  agent: { id: "a1", runtime: "claude", model: "claude-opus-5-5" }, pinned: false, switch_pending: null, choices: [claude, codex, agy],
};

describe("the chip", () => {
  it("follows the default, then shows a pick, a switch being sent, one waiting for the turn and no node", () => {
    expect(chipOf(base, null)).toMatchObject({ kind: "default", text: "Opus 5.5 · Claude Code" });
    expect(chipOf({ ...base, pinned: true, model: "claude-sonnet-5-5" }, null)).toMatchObject({ kind: "pinned", text: "Sonnet 5.5 · Claude Code" });
    expect(chipOf(base, switchBody(claude, "claude-sonnet-5-5"))).toMatchObject({ kind: "sending", text: "切换到 Sonnet 5.5…" });
    expect(chipOf(base, switchBody(agy, ""))).toMatchObject({ kind: "sending", text: "切换到 Antigravity…" });
    expect(chipOf(base, RESET_BODY).text).toBe("切换到 默认…");
    const waiting = { ...base, switch_pending: { agent: "a2", runtime: "codex", model: "gpt-5.5", since: "2026-12-08T00:00:00Z" } };
    expect(chipOf(waiting, null)).toMatchObject({ kind: "after_turn", text: "本轮结束后切到 Codex" });
    const parked = { ...base, live: false, pinned: true, runtime: "antigravity", model: "", agent: { id: "a3", runtime: "antigravity", model: "" } };
    expect(chipOf(parked, null)).toMatchObject({ kind: "no_node", text: "Antigravity · 等待节点", tip: "没有已登录 Antigravity 的在线节点" });
  });

  it("works without a choices list", () => {
    expect(chipOf({ ...base, choices: null }, null)).toMatchObject({ kind: "default", text: "Opus 5.5 · Claude Code" });
  });
});

describe("the menu", () => {
  it("takes the conversation's coordinator or lead role, never a member role", () => {
    const roles = [{ role: "dev", tier: "member" }, { role: "lead", tier: "lead" }];
    expect(scopeRole(roles, "thread")).toBe("lead");
    expect(scopeRole(roles, "coordinator")).toBe("");
    expect(scopeRole([...roles, { role: "boss", tier: "coordinator" }], "coordinator")).toBe("boss");
    expect(scopeRole(undefined, "thread")).toBe("");
  });

  it("lists the role's agents in order, disabled and not ready noted, the model added when two share a runtime", () => {
    expect(agentTabs([claude, codex, agy]).map((t) => [t.label, t.sub, t.ready])).toEqual([
      ["Claude Code", "岗位方案", true],
      ["Codex", "已停用", true],
      ["Antigravity", "岗位方案 · 没有可用节点", false],
    ]);
    expect(agentTabs([agy])[0]!.reason).toBe("没有已登录 Antigravity 的在线节点");
    const two = agentTabs([claude, { ...claude, id: "a4", model: "claude-sonnet-5-5" }]);
    expect(two.map((t) => t.label)).toEqual(["Claude Code · Opus 5.5", "Claude Code · Sonnet 5.5"]);
  });

  it("adds the agent's and the current model to the reported list", () => {
    expect(modelRows([{ id: "claude-sonnet-5-5", name: "Sonnet" }], claude, "x-typed")).toEqual([
      { id: "claude-sonnet-5-5", name: "Sonnet" },
      { id: "claude-opus-5-5", name: "Opus 5.5" },
      { id: "x-typed", name: "x-typed" },
    ]);
    expect(modelRows([], agy, "")).toEqual([]);
  });

  it("says what a pick does: same session now or next turn, a new session, or the next one", () => {
    expect(rowHint(base, claude, "claude-opus-5-5")).toBe("当前");
    expect(rowHint(base, claude, "claude-sonnet-5-5")).toBe("在当前会话上切换，立即生效");
    expect(rowHint({ ...base, runtime: "codex", agent: { id: "a2", runtime: "codex", model: "" } }, codex, "gpt-x")).toBe("在当前会话上切换，下一轮生效");
    expect(rowHint(base, codex, "gpt-5.5")).toBe("新开会话，迁移完整会话记录");
    expect(rowHint({ ...base, live: false }, codex, "gpt-5.5")).toBe("下次开会话时生效");
    expect(crossRuntime(base, codex)).toBe(true);
    expect(crossRuntime(base, claude)).toBe(false);
  });
});

describe("bodies, toasts and the card", () => {
  it("builds PUT bodies with scope lead (the coordinator too)", () => {
    expect(switchBody(codex, "gpt-5.5", "now")).toEqual({ scope: "lead", agent: "a2", model: "gpt-5.5", when: "now" });
    expect(switchBody(claude, "")).toEqual({ scope: "lead", agent: "a1", model: "", when: "after_turn" });
    expect(RESET_BODY).toEqual({ scope: "lead", model: "", reset: true, when: "after_turn" });
  });

  it("tells how the switch is carried out", () => {
    const r = (how: "live" | "handoff" | "after_turn" | "next_open") => ({ applied: [], skipped: [], switch: { from_runtime: "claude", to_runtime: "codex", how } });
    expect(resultText(r("live"), false)).toBe("已在当前会话上切换");
    expect(resultText(r("handoff"), false)).toBe("已在 Codex 新开会话，迁移了会话记录");
    expect(resultText(r("after_turn"), false)).toBe("这一轮结束后切换到 Codex");
    expect(resultText(r("next_open"), false)).toBe("已保存，下次开会话时生效");
    expect(resultText(undefined, true)).toBe("已恢复默认（岗位首位方案）");
  });

  it("writes the model_switched line", () => {
    expect(switchedText("组长", { to: { runtime: "claude", model: "claude-sonnet-5-5" }, how: "live" })).toBe("组长 已切换到 Sonnet 5.5（Claude Code）· 当前会话，立即生效");
    expect(switchedText("组长", { to: { runtime: "antigravity", model: "gemini-3-pro" }, how: "handoff" })).toBe("组长 已切换到 gemini-3-pro（Antigravity）· 新会话，已迁移会话记录");
  });

  it("offers the role's agents with an id as 启动方案", () => {
    const opts = startAgents([{ id: "a1", runtime: "claude", model: "claude-opus-5-5", enabled: true }, { runtime: "codex", enabled: true }, { id: "a2", runtime: "codex", model: "", enabled: false }]);
    expect(opts.map((o) => [o.id, o.label, o.placeholder])).toEqual([
      ["a1", "Claude Code · Opus 5.5", "方案默认：claude-opus-5-5"],
      ["a2", "Codex · 已停用", "方案默认"],
    ]);
  });
});
