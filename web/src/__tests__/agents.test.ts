// Role agent configurations (#70): the legacy fallback, row edits that keep one agent enabled,
// node readiness, the server's per-row problems and the agent an employee runs on.
import { describe, expect, it } from "vitest";
import {
  agentFieldErrors,
  agentReadiness,
  enabledAgents,
  moveAgent,
  newAgent,
  readinessText,
  removeAgent,
  roleAgents,
  setAgentRuntime,
  toggleAgent,
  withModel,
  type RoleAgent,
} from "@/lib/agents";
import { newRole, readOnlyCaveat, ruleText } from "@/lib/roles";
import { roleRuntimes } from "@/lib/runtimes";
import type { RoleView } from "@/api/views";

const a = (id: string, runtime: RoleAgent["runtime"], extra: Partial<RoleAgent> = {}): RoleAgent => ({
  id,
  runtime,
  model: "",
  node_ids: [],
  enabled: true,
  ...extra,
});

describe("roleAgents", () => {
  it("derives one agent per runtime from the legacy fields of a role without agents", () => {
    const r = {
      runtime: "claude" as const,
      runtimes: ["claude", "codex"] as RoleView["runtimes"],
      model: "opus",
      models: { codex: "gpt-x" },
      node_ids: ["n1"],
    };
    expect(roleAgents(r)).toEqual([a("claude", "claude", { model: "opus", node_ids: ["n1"] }), a("codex", "codex", { model: "gpt-x", node_ids: ["n1"] })]);
  });
  it("uses agents when present; runtimes follow the enabled ones", () => {
    const r = {
      runtime: "claude" as const,
      runtimes: ["claude"] as RoleView["runtimes"],
      agents: [a("claude", "claude"), a("fast", "claude"), a("codex", "codex", { enabled: false }), a("agy", "antigravity")],
    };
    expect(enabledAgents(r).map((x) => x.id)).toEqual(["claude", "fast", "agy"]);
    expect(roleRuntimes(r)).toEqual(["claude", "antigravity"]);
  });
  it("feeds the rule line and the read-only caveat from the enabled agents, not the stale legacy fields", () => {
    const base = {
      ...newRole([], "#111"),
      gate: "review" as const,
      read_only: true,
    };
    expect(readOnlyCaveat({ ...base, agents: [a("agy", "antigravity")] })).toContain("Antigravity");
    expect(
      readOnlyCaveat({
        ...base,
        agents: [a("claude", "claude"), a("agy", "antigravity", { enabled: false })],
      }),
    ).toBe("");
    expect(ruleText({ ...newRole([], "#111"), agents: [a("codex", "codex")] })).toContain("沙箱");
  });
});

describe("row edits", () => {
  const list = [a("claude", "claude"), a("fast", "claude", { enabled: false }), a("codex", "codex")];
  it("adds a row without id on the tier's first runtime", () => {
    expect(newAgent("lead")).toEqual({
      runtime: "claude",
      model: "",
      node_ids: [],
      enabled: true,
    });
  });
  it("moves rows within the list", () => {
    expect(moveAgent(list, 0, 1).map((x) => x.id)).toEqual(["fast", "claude", "codex"]);
    expect(moveAgent(list, 0, -1)).toBe(list);
    expect(moveAgent(list, 2, 1)).toBe(list);
  });
  it("never leaves no enabled agent", () => {
    const one = [a("claude", "claude"), a("codex", "codex", { enabled: false })];
    expect(toggleAgent(one, 0, false)).toBeNull();
    expect(removeAgent(one, 0)).toBeNull();
    expect(removeAgent(one, 1)!.map((x) => x.id)).toEqual(["claude"]);
    expect(
      toggleAgent(list, 0, false)!
        .filter((x) => x.enabled)
        .map((x) => x.id),
    ).toEqual(["codex"]);
  });
});

describe("agentReadiness", () => {
  const cli = (runtime: string, ready = true) => ({
    runtime,
    installed: true,
    auth: "subscription",
    ready,
  });
  const nodes = [
    { id: "n1", online: true, clis: [cli("claude")] },
    { id: "n2", online: true, clis: [cli("claude", false)] },
    { id: "n3", online: false, clis: [cli("claude")] },
    { id: "n4", online: true, clis: [] }, // never reported: counted as ready, as the server does
  ];
  it("counts the candidate nodes that can run the runtime", () => {
    expect(agentReadiness(a("x", "claude"), nodes)).toEqual({
      ready: 2,
      total: 4,
    });
    expect(agentReadiness(a("x", "claude", { node_ids: ["n2", "n3"] }), nodes)).toEqual({ ready: 0, total: 2 });
    expect(agentReadiness(a("x", "codex", { node_ids: ["n1"] }), nodes)).toEqual({ ready: 0, total: 1 });
    expect(agentReadiness(a("x", "claude", { node_ids: ["gone"] }), nodes)).toEqual({ ready: 2, total: 4 });
    expect(readinessText({ ready: 2, total: 3 })).toBe("2/3 个节点就绪");
  });
  it("counts a runtime that needs isolation only on agent_user or isolated nodes", () => {
    const iso = [
      { id: "s", online: true, isolation: "sandbox", clis: [cli("codex"), cli("claude")] },
      { id: "u", online: true, isolation: "agent_user", clis: [cli("codex")] },
      { id: "i", online: true, isolated: true, isolation: "none", clis: [cli("codex")] },
      { id: "n", online: true, isolation: "none", clis: [] },
    ];
    expect(agentReadiness(a("x", "codex"), iso)).toEqual({ ready: 2, total: 4 });
    expect(agentReadiness(a("x", "antigravity", { node_ids: ["s", "n"] }), iso)).toEqual({ ready: 0, total: 2 });
    expect(agentReadiness(a("x", "claude", { node_ids: ["s", "n"] }), iso)).toEqual({ ready: 2, total: 2 });
  });
});

describe("agentFieldErrors", () => {
  it("groups the server's problems of role i by agent row (-1: the list)", () => {
    const fields = [
      { path: "roles[1].agents[0].model", message: "格式" },
      { path: "roles[1].agents[2].node_ids", message: "节点" },
      { path: "roles[1].agents", message: "至少一个" },
      { path: "roles[10].agents[0].model", message: "别的岗位" },
      { path: "roles[1].count", message: "人数" },
    ];
    expect([...agentFieldErrors(fields, 1)]).toEqual([
      [0, ["格式"]],
      [2, ["节点"]],
      [-1, ["至少一个"]],
    ]);
  });
});

describe("withModel", () => {
  it("appends the model the employee runs, when there is one", () => {
    expect(withModel("Claude Code · b", "sonnet")).toBe("Claude Code · b · sonnet");
    expect(withModel("Codex · a", "")).toBe("Codex · a");
    expect(withModel("Codex · a")).toBe("Codex · a");
  });
});

describe("setAgentRuntime", () => {
  const list: RoleAgent[] = [{ id: "claude", runtime: "claude", model: "claude-opus-5-5", node_ids: ["n1"], enabled: true }];
  it("clears the model when the runtime changes and keeps the rest", () => {
    expect(setAgentRuntime(list, 0, "codex")).toEqual([{ id: "claude", runtime: "codex", model: "", node_ids: ["n1"], enabled: true }]);
  });
  it("keeps the row as it is for the same runtime", () => {
    expect(setAgentRuntime(list, 0, "claude")).toBe(list);
  });
});
