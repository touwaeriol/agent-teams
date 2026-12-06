// Tool-list helpers shared by the runtime translators (#96).
import type { BuiltinTools, McpServer } from "../protocol.js";

/** Concatenates lists, dropping empty names and duplicates (keeps the first occurrence; server mergeLists). */
export function merge(...lists: (readonly string[] | undefined)[]): string[] {
  return [...new Set(lists.flatMap((l) => l ?? []).filter(Boolean))];
}

/** The tools of the MCP servers marked read_only, or of all of them, pre-approved as mcp__<name>__* (sorted; server approvedTools). */
export function approvedTools(servers: Record<string, McpServer> | undefined, all: boolean): string[] {
  return Object.entries(servers ?? {}).filter(([, s]) => all || s.read_only === true).map(([name]) => `mcp__${name}__*`).sort();
}

/**
 * What a role's builtin_tools asks of one runtime, reduced to the names that runtime knows
 * (the list mixes Claude tools and Codex switches): all, only `keep`, or all but `drop`.
 * allow with an empty list keeps only the platform's tools; allow whose names are all unknown
 * to this runtime means all (another runtime's list must not switch everything off here).
 */
export type BuiltinChoice = { kind: "all" } | { kind: "only"; keep: string[] } | { kind: "except"; drop: string[] };

export function builtinChoice(b: BuiltinTools, known: readonly string[]): BuiltinChoice {
  const names = b.tools.filter((t) => known.includes(t));
  if (b.mode === "allow" && (names.length || !b.tools.length)) return { kind: "only", keep: names };
  if (b.mode === "deny" && names.length) return { kind: "except", drop: names };
  return { kind: "all" };
}
