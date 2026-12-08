// A project's agent picks (#151): only agents a node can run, the coordinator's default, agent changes, validity, effort values.
import { describe, expect, it } from "vitest";
import type { RoleAgent, RoleView } from "@/api/views";
import { AUTO_PICK, defaultPick, fromEffortChoice, pickOptions, pickValid, tierAgents, toEffortChoice, withAgent } from "@/lib/agentPick";

const claudeNode = { id: "n1", online: true, isolated: true, isolation: "container", clis: [{ runtime: "claude", installed: true, auth: "ok", ready: true }] };
const agents: RoleAgent[] = [
  { id: "c1", runtime: "claude", model: "claude-opus-5-5", node_ids: [], enabled: true },
  { id: "x1", runtime: "codex", model: "", node_ids: [], enabled: true },
  { id: "c2", runtime: "claude", model: "", node_ids: [], enabled: false },
];

describe("agent picks", () => {
  it("lists only the agents some node can run, disabled ones noted, and keeps the picked one", () => {
    expect(pickOptions(agents, [claudeNode]).map((o) => [o.id, o.label, o.placeholder])).toEqual([
      ["c1", "Claude Code · Opus 5.5", "方案默认：claude-opus-5-5"],
      ["c2", "Claude Code · 已停用", "方案默认"],
    ]);
    expect(pickOptions(agents, [claudeNode], "x1").map((o) => [o.id, o.ready, o.label])).toContainEqual(["x1", false, "Codex · 没有可用节点"]);
    expect(pickOptions(agents, [{ ...claudeNode, online: false }])).toEqual([]);
    // Nodes not loaded yet: nothing is hidden.
    expect(pickOptions(agents, null)).toHaveLength(3);
  });

  it("defaults the coordinator to the first enabled agent a node can run", () => {
    const codexFirst = [agents[1]!, ...agents];
    expect(defaultPick(codexFirst, [claudeNode])).toEqual({ agent: "c1", model: "", effort: "" });
    expect(defaultPick(codexFirst, [])).toEqual({ agent: "x1", model: "", effort: "" });
    expect(defaultPick([], [])).toEqual(AUTO_PICK);
  });

  it("takes the tier's role agents", () => {
    const roles = [{ tier: "lead", runtime: "claude", agents }, { tier: "coordinator", runtime: "codex", agents: null }] as Pick<RoleView, "tier" | "runtime" | "agents">[];
    expect(tierAgents(roles, "lead")).toBe(agents);
    expect(tierAgents(roles, "coordinator").map((a) => a.id)).toEqual(["codex"]);
    expect(tierAgents(undefined, "lead")).toEqual([]);
  });

  it("drops the model with the agent and checks what may be saved", () => {
    const p = { agent: "c1", model: "claude-sonnet-5-5", effort: "high" as const };
    expect(withAgent(p, "x1")).toEqual({ agent: "x1", model: "", effort: "high" });
    expect(withAgent(p, "c1")).toBe(p);
    expect(pickValid(p, "coordinator")).toBe(true);
    expect(pickValid(AUTO_PICK, "coordinator")).toBe(false);
    expect(pickValid(AUTO_PICK, "lead")).toBe(true);
    expect(pickValid({ ...AUTO_PICK, model: "claude-x" }, "lead")).toBe(false);
    expect(pickValid({ ...p, model: "bad id" }, "lead")).toBe(false);
  });

  it("keeps only an effort the new agent's runtime takes (Codex none, Antigravity up to xhigh)", () => {
    const p = { agent: "c1", model: "", effort: "max" as const };
    expect(withAgent(p, "x1", "codex").effort).toBe("");
    expect(withAgent(p, "a1", "antigravity").effort).toBe("");
    expect(withAgent({ ...p, effort: "xhigh" }, "a1", "antigravity").effort).toBe("xhigh");
    expect(withAgent(p, "c2", "claude").effort).toBe("max");
  });

  it("maps the effort select's follow-the-role value", () => {
    expect(fromEffortChoice(toEffortChoice(""))).toBe("");
    expect(toEffortChoice("max")).toBe("max");
  });
});
