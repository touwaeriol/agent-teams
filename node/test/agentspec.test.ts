// translate(agent + top) against the server's golden fixtures (protocol/testdata/agentspec): the
// native block must equal the legacy block, except the intended changes the README lists.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import type { AgentSpec, SessionOpen } from "../src/protocol.js";
import { nativeOpen, platformOnly, translate, writerSession } from "../src/agent/translate.js";
import { switchesOff } from "../src/agent/codex.js";
import { CLAUDE_TOOLS, openTools } from "../src/agent/claude.js";

const DIR = fileURLToPath(new URL("../../protocol/testdata/agentspec/", import.meta.url));
type Fixture = { agent: AgentSpec; top: Pick<SessionOpen, "runtime" | "employee" | "skills" | "mcp_servers" | "env">; legacy: Partial<SessionOpen> };
const fixtures = readdirSync(DIR).filter((f) => f.endsWith(".json")).map((f) => [f, JSON.parse(readFileSync(join(DIR, f), "utf8")) as Fixture] as const);

const PLATFORM_TOOLS = ["TodoWrite", "AskUserQuestion", "EnterPlanMode", "ExitPlanMode"];
const SKILLS_HEADER = "\n\n# Skills";

function openOf(fx: Fixture): SessionOpen {
  return { session_id: "s1", open_gen: 1, cwd: "x", ...fx.top, agent: fx.agent } as SessionOpen;
}

/** The legacy block with the README's intended changes applied: what the translator must produce. */
function expected(fx: Fixture): Record<string, unknown> {
  const rt = fx.top.runtime;
  const legacy = structuredClone(fx.legacy[rt]) as unknown as Record<string, unknown>;
  const skills = fx.top.skills?.length ? ["Skill"] : [];
  // 1. builtin_tools (Claude writers): all = the SDK preset with the platform's tools; allow = the list + platform; deny = preset + disallowed.
  if (rt === "claude" && fx.agent.profile === "writer") {
    const b = fx.agent.builtin_tools;
    if (b.mode === "allow") legacy.tools = [...b.tools, ...PLATFORM_TOOLS, ...skills];
    else {
      legacy.tools = [...PLATFORM_TOOLS, ...skills];
      legacy.all_tools = true;
      if (b.mode === "deny") legacy.disallowed_tools = [...((legacy.disallowed_tools as string[]) ?? []), ...b.tools];
    }
  }
  // 1. builtin_tools (Codex writers): the left-out features are switched off in thread/start config.
  if (rt === "codex" && fx.agent.profile === "writer" && fx.agent.builtin_tools.mode !== "all") {
    const config = { ...(legacy.config as object), ...switchesOff(fx.agent) };
    if (Object.keys(config).length) legacy.config = config;
  }
  // 4. The Codex coordinator: every feature but the checklist switched off (only the platform's tools left).
  if (rt === "codex" && fx.agent.profile === "coordinator") legacy.config = { ...(legacy.config as object), ...switchesOff({ ...fx.agent, builtin_tools: { mode: "allow", tools: [] } }) };
  // 3. Effort (Antigravity): the legacy block has none; the translator sets the session's thought level.
  if (rt === "antigravity" && fx.agent.effort) legacy.effort = fx.agent.effort;
  // 2. Skills (Codex, Antigravity): no skill text in the instructions.
  for (const key of ["developer_instructions", "system_append"]) {
    const text = legacy[key];
    if (rt !== "claude" && typeof text === "string" && text.includes(SKILLS_HEADER)) legacy[key] = text.slice(0, text.indexOf(SKILLS_HEADER));
  }
  return legacy;
}

describe("AgentSpec translation matches the legacy blocks (golden fixtures)", () => {
  it("has fixtures for every runtime", () => {
    expect(new Set(fixtures.map(([, fx]) => fx.top.runtime))).toEqual(new Set(["claude", "codex", "antigravity"]));
  });

  it.each(fixtures)("%s", (_name, fx) => {
    const t = translate(openOf(fx));
    expect(t[fx.top.runtime]).toEqual(expected(fx));
    expect(Object.keys(t).sort()).toEqual([fx.top.runtime, "unsupported"].sort());
  });
});

describe("intended differences are explicit", () => {
  const get = (name: string) => fixtures.find(([n]) => n === name)![1];

  it("Claude writer with builtin_tools all: every built-in tool (SDK preset), platform tools kept", () => {
    const c = translate(openOf(get("claude-member-bypass.json"))).claude!;
    expect(c.all_tools).toBe(true);
    expect(c.tools).toEqual(PLATFORM_TOOLS);
    expect(get("claude-member-bypass.json").legacy.claude!.tools).toContain("Bash");
  });

  it("a Claude session with all_tools reports the known built-in tools at open, less the disallowed", () => {
    const all = translate(openOf(get("claude-member-builtin-deny.json"))).claude!;
    expect(openTools(all)).toEqual(CLAUDE_TOOLS.filter((t) => t !== "WebSearch" && t !== "WebFetch"));
    const allow = translate(openOf(get("claude-member-builtin-allow.json"))).claude!;
    expect(openTools(allow)).toBe(allow.tools);
  });

  it("Claude writer with builtin_tools allow: the listed tools plus the platform's", () => {
    const c = translate(openOf(get("claude-member-builtin-allow.json"))).claude!;
    expect(c.all_tools).toBeUndefined();
    expect(c.tools).toEqual(["Read", "Grep", "Bash", ...PLATFORM_TOOLS]);
  });

  it("Claude writer with builtin_tools deny: the listed tools join disallowed_tools", () => {
    const c = translate(openOf(get("claude-member-builtin-deny.json"))).claude!;
    expect(c.all_tools).toBe(true);
    expect(c.disallowed_tools).toEqual(["WebSearch", "WebFetch"]);
  });

  it("coordinator and read-only Claude sessions keep their fixed tool sets", () => {
    for (const name of ["claude-coordinator.json", "claude-member-readonly-memory.json", "claude-lead.json"]) {
      const fx = get(name);
      const c = translate(openOf({ ...fx, agent: { ...fx.agent, builtin_tools: { mode: "allow", tools: ["Read"] } } })).claude!;
      expect(c.tools).toEqual(fx.legacy.claude!.tools);
      expect(c.all_tools).toBeUndefined();
    }
  });

  it("the Codex coordinator runs in the read-only sandbox with no shell, web search or sub-agents; agy's asks no cards", () => {
    const c = translate(openOf(get("codex-coordinator.json"))).codex!;
    expect([c.sandbox, c.approval_policy]).toEqual(["read-only", "never"]);
    expect(c.config).toEqual({ "features.shell_tool": false, "features.unified_exec": false, "features.view_image": false, web_search: "disabled",
      "agents.enabled": false, "features.image_generation": false, "features.js_repl": false });
    const a = translate(openOf(get("antigravity-coordinator-memory.json"))).antigravity!;
    expect([a.approval, a.read_only]).toEqual(["auto", false]);
  });

  it("Codex builtin_tools deny switches the named features off", () => {
    expect(translate(openOf(get("codex-member-builtin-deny.json"))).codex!.config).toEqual({ web_search: "disabled", "features.view_image": false });
  });

  it("Antigravity gets the effort the legacy block lacks, unless its model id already names a level", () => {
    const fx = get("antigravity-solo-bypass.json");
    expect(fx.legacy.antigravity).not.toHaveProperty("effort");
    expect(translate(openOf(fx)).antigravity!.effort).toBe("xhigh");
    const suffixed = translate(openOf({ ...fx, agent: { ...fx.agent, model: "gemini-4-neon-high" } })).antigravity!;
    expect(suffixed.model).toBe("gemini-4-neon-high");
    expect(suffixed).not.toHaveProperty("effort");
    expect(translate(openOf({ ...fx, agent: { ...fx.agent, model: "gemini-4-neon" } })).antigravity!.effort).toBe("xhigh");
  });

  it("Codex and Antigravity get no skill text", () => {
    for (const name of ["codex-member-ask-skills-mcp.json", "antigravity-member-bypass-skills-mcp.json"]) {
      const fx = get(name);
      const t = translate(openOf(fx));
      const text = t.codex?.developer_instructions ?? t.antigravity?.system_append;
      expect(text).toBe(fx.agent.instructions);
      expect(JSON.stringify(fx.legacy)).toContain("# Skills");
    }
  });
});

describe("builtin_tools names per runtime", () => {
  const writer = (runtime: SessionOpen["runtime"], mode: "allow" | "deny", tools: string[]) => {
    const fx = fixtures.find(([n]) => n === `${runtime === "claude" ? "claude" : "codex"}-member-bypass.json`)![1];
    return translate(openOf({ ...fx, top: { ...fx.top, runtime }, agent: { ...fx.agent, builtin_tools: { mode, tools } } }));
  };

  it("allow with names only another runtime knows means all", () => {
    expect(writer("claude", "allow", ["web_search"]).claude!.all_tools).toBe(true);
    expect(writer("codex", "allow", ["Read", "Bash"]).codex!.config).toBeUndefined();
  });

  it("allow with an empty list keeps only the platform's tools", () => {
    const c = writer("claude", "allow", []).claude!;
    expect(c.tools).toEqual(PLATFORM_TOOLS);
    expect(c.all_tools).toBeUndefined();
    const config = writer("codex", "allow", []).codex!.config!;
    expect(config["features.shell_tool"]).toBe(false);
    expect(config).not.toHaveProperty("tools.update_plan.enabled");
  });

  it("Codex allow switches off every other feature; deny ignores unknown names", () => {
    expect(writer("codex", "allow", ["shell_tool", "update_plan", "Read"]).codex!.config).toEqual({
      "features.unified_exec": false, "features.view_image": false, web_search: "disabled", "agents.enabled": false,
      "features.image_generation": false, "features.js_repl": false,
    });
    expect(writer("codex", "deny", ["WebSearch", "agents"]).codex!.config).toEqual({ "agents.enabled": false });
  });

  it("Claude deny never removes the platform's tools", () => {
    const c = writer("claude", "deny", ["TodoWrite", "Bash"]).claude!;
    expect(c.disallowed_tools).toEqual(["Bash"]);
    expect(c.tools).toContain("TodoWrite");
  });
});

describe("unsupported settings", () => {
  const fx = fixtures.find(([n]) => n === "antigravity-member-ask.json")![1];

  it("are listed, not emulated", () => {
    expect(translate(openOf({ ...fx, agent: { ...fx.agent, builtin_tools: { mode: "deny", tools: ["Bash"] }, max_turns: 5 } })).unsupported)
      .toEqual(["builtin_tools", "allowed_tools", "max_turns"]);
    const codex = fixtures.find(([n]) => n === "codex-member-bypass.json")![1];
    expect(translate(openOf(codex)).unsupported).toEqual(["allowed_tools"]);
    expect(translate(openOf(fixtures.find(([n]) => n === "claude-member-tuned.json")![1])).unsupported).toEqual([]);
  });
});

describe("nativeOpen", () => {
  const fx = fixtures.find(([n]) => n === "codex-solo-auto.json")![1];

  it("fills the runtime's block in and keeps the AgentSpec", () => {
    const open = nativeOpen(openOf(fx));
    expect(open.codex).toEqual(expected(fx));
    expect(open.agent).toEqual(fx.agent);
  });

  it("leaves an open without agent, or with its block already there, as it is", () => {
    const legacy = { ...openOf(fx), agent: undefined, codex: fx.legacy.codex } as SessionOpen;
    expect(nativeOpen(legacy)).toBe(legacy);
    const restored = { ...openOf(fx), codex: { ...fx.legacy.codex!, sandbox: "danger-full-access" as const } };
    expect(nativeOpen(restored)).toBe(restored);
  });
});

describe("platformOnly / writerSession", () => {
  const open = (name: string) => openOf(fixtures.find(([n]) => n === name)![1]);

  it("follow the AgentSpec's profile, whatever the tier", () => {
    expect([platformOnly(open("claude-coordinator.json")), writerSession(open("claude-coordinator.json"))]).toEqual([true, false]);
    expect([platformOnly(open("claude-coordinator-writer.json")), writerSession(open("claude-coordinator-writer.json"))]).toEqual([false, true]);
    expect([platformOnly(open("claude-member-platform-only-mcp.json")), writerSession(open("claude-member-platform-only-mcp.json"))]).toEqual([true, false]);
    expect([platformOnly(open("claude-lead.json")), writerSession(open("claude-lead.json"))]).toEqual([false, false]);
    expect(writerSession(open("claude-lead-writer-skills-mcp.json"))).toBe(true);
  });

  it("fall back to the tier for an older console's open", () => {
    const legacy = (tier: "coordinator" | "lead" | "member") => ({ ...open("claude-lead.json"), agent: undefined, employee: { name: "x", project_id: "p1", tier } }) as SessionOpen;
    expect([platformOnly(legacy("coordinator")), writerSession(legacy("member")), writerSession(legacy("lead"))]).toEqual([true, true, false]);
  });
});
