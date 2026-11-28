import { describe, expect, it } from "vitest";
import type { McpServerView, SkillView } from "@/api/views";
import { draftOf, groups, iconProblem, mcpItem, mcpJsonOf, parseMcpJson, skillItem, tile } from "./caps";

const skill = (name: string, builtin = false): SkillView => ({ id: builtin ? "" : `sk_${name}`, name, description: `${name} desc`, builtin, size: 1, file_count: 2, icon: "" });
const server = (over: Partial<McpServerView> = {}): McpServerView => ({
  id: "mcp_1",
  name: "pg",
  description: "db",
  icon: "",
  transport: "stdio",
  command: "npx",
  args: ["pg-mcp"],
  env: { DATABASE_URL: "••••••" },
  url: "",
  headers: {},
  read_only: true,
  created_at: "",
  updated_at: "",
  ...over,
});
const base = { description: "", icon: "", read_only: false };

describe("技能与 MCP", () => {
  it("groups my skills, MCP servers and built-ins, filtered by tab and search", () => {
    const items = [skillItem(skill("tests")), skillItem(skill("docs", true)), mcpItem(server())];
    expect(groups(items, "all", "").map((g) => g.items.map((i) => i.name))).toEqual([["tests"], ["pg"], ["docs"]]);
    expect(groups(items, "mcp", "").map((g) => g.items.length)).toEqual([1]);
    expect(groups(items, "all", "DOCS DESC").flatMap((g) => g.items.map((i) => i.name))).toEqual(["docs"]);
    expect(mcpItem(server({ transport: "http", url: "https://api.x.io/mcp" })).meta).toContain("api.x.io");
  });

  it("draws a stable letter tile and checks icon files", () => {
    expect(tile("tests")).toEqual(tile("tests"));
    expect(tile("代码").letter).toBe("代");
    expect(iconProblem({ type: "image/png", size: 1000 })).toBe("");
    expect(iconProblem({ type: "image/gif", size: 10 })).not.toBe("");
    expect(iconProblem({ type: "image/png", size: 300 * 1024 })).not.toBe("");
  });

  it("reads .mcp.json: command is stdio, url is http or sse, several at once", () => {
    const got = parseMcpJson(
      JSON.stringify({ mcpServers: { pg: { command: "npx", args: ["a"], env: { K: "v" } }, gh: { type: "http", url: "https://x.io", headers: { A: "b" } }, s: { type: "sse", url: "https://s.io" } } }),
      base,
    );
    expect(got.map((d) => [d.name, d.transport])).toEqual([
      ["pg", "stdio"],
      ["gh", "http"],
      ["s", "sse"],
    ]);
    expect(got[0]!.env).toEqual({ K: "v" });
    expect(parseMcpJson(JSON.stringify({ solo: { url: "https://x.io" } }), base)[0]!.name).toBe("solo");
    for (const bad of ["{", "{}", '{"mcpServers":{"a":{}}}', '{"a":{"command":"x","args":[1]}}', '{"a":{"url":"u","headers":{"k":1}}}']) {
      expect(() => parseMcpJson(bad, base)).toThrow();
    }
  });

  it("writes one saved server back as .mcp.json that reads the same", () => {
    const text = mcpJsonOf(server());
    expect(parseMcpJson(text, base)[0]).toMatchObject({ name: "pg", transport: "stdio", command: "npx", args: ["pg-mcp"], env: { DATABASE_URL: "••••••" } });
  });

  it("draftOf keeps only the fields the API accepts", () => {
    const d = draftOf(server(), { icon: "data:image/png;base64,AA" });
    expect(Object.keys(d).sort()).toEqual(["args", "command", "description", "env", "headers", "icon", "name", "read_only", "transport", "url"]);
    expect(d.icon).toBe("data:image/png;base64,AA");
  });
});
