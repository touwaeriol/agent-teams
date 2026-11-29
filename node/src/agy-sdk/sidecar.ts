// The sidecar folder agy gets with --add-dir: agy reads AGENTS.md and .agents/ of every workspace
// folder (customization-discovery docs, measured with 1.5.19). It holds the appended system prompt
// (AGENTS.md), the MCP servers (.agents/mcp_config.json) and the PreToolUse hook (.agents/hooks.json),
// and is rewritten on every start (the hook and MCP URLs may change).
import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { AgyLogger } from "./process.js";
import { customizationDeny } from "./workspace.js";

/** An MCP server: Streamable HTTP or stdio (agy has no SSE transport). */
export type AgyMcpServerConfig =
  | { type: "http"; url: string; headers?: Record<string, string> }
  | { type: "stdio"; command: string; args?: string[]; env?: Record<string, string> };

export interface SidecarSpec {
  dir: string;
  /** The session's working directory (named in AGENTS.md: agy must not write into the sidecar). */
  cwd: string;
  appendSystemPrompt: string;
  mcpServers: Record<string, AgyMcpServerConfig>;
  /** Shell command agy runs for each tool call; no hook without it. */
  hookCommand?: string;
  readOnly: boolean;
  /** The other workspace folders (cwd, --add-dir): agy may not write customizations there (workspace.ts). */
  workspaceDirs: string[];
  /** agy's HOME: agy may not write customizations into its personal folder either (workspace.ts). */
  home?: string;
  /** Deny rules (agy's rule syntax) besides the read-only ones and the sidecar's own. */
  disallowedTools: string[];
  log: AgyLogger;
}

export interface Sidecar {
  dir: string;
  /** The --settings JSON (agy replaces its permissions.deny list with this one). */
  settings: string;
}

/** agy truncates a rule file above 24,000 bytes (rules docs). */
export const AGENTS_MD_MAX = 24_000;
/** How long agy waits for the hook: a person may be answering (agy refuses the call after it). */
export const HOOK_TIMEOUT_S = 3600;
/** Deny rules of read-only sessions (permissions docs: actions write_file, read_url, execute_url). */
export const READ_ONLY_DENY = ["write_file(*)", "read_url(*)", "execute_url(*)"];

export function writeSidecar(s: SidecarSpec): Sidecar {
  mkdirSync(join(s.dir, ".agents"), { recursive: true, mode: 0o700 });
  writeFileSync(join(s.dir, "AGENTS.md"), agentsMd(s), { mode: 0o600 });
  const mcpServers = Object.fromEntries(Object.entries(s.mcpServers).map(([k, v]) => [k, agyServer(v)]));
  writeFileSync(join(s.dir, ".agents", "mcp_config.json"), JSON.stringify({ mcpServers }, null, 2), { mode: 0o600 });
  const hooks = s.hookCommand ? { "agent-teams": { PreToolUse: [{ matcher: "*", hooks: [{ type: "command", command: s.hookCommand, timeout: HOOK_TIMEOUT_S }] }] } } : {};
  writeFileSync(join(s.dir, ".agents", "hooks.json"), JSON.stringify(hooks, null, 2), { mode: 0o600 });
  // The agent never writes the sidecar (its hooks and MCP servers). agy's rules name actions, not tools:
  // write_file covers every writing tool. Commands stay with the hook (bash_policy decides them).
  const deny = [...s.disallowedTools, `write_file(${s.dir})`, ...customizationDeny(s.workspaceDirs, s.home), ...(s.readOnly ? READ_ONLY_DENY : [])];
  return { dir: s.dir, settings: JSON.stringify({ permissions: { deny: [...new Set(deny)] } }) };
}

export function removeSidecar(dir: string): void {
  rmSync(dir, { recursive: true, force: true });
}

/** A server in agy's mcp_config.json form. */
function agyServer(s: AgyMcpServerConfig): Record<string, unknown> {
  if (s.type === "http") return { serverUrl: s.url, headers: s.headers ?? {} };
  return { command: s.command, args: s.args ?? [], env: s.env ?? {} };
}

function agentsMd(s: SidecarSpec): string {
  const head = `Your working directory is ${s.cwd}: create and edit files there, never in ${s.dir} (that folder only holds this session's configuration).`;
  const text = s.appendSystemPrompt ? `${head}\n\n${s.appendSystemPrompt}` : head;
  const bytes = Buffer.from(text, "utf8");
  if (bytes.length <= AGENTS_MD_MAX) return text;
  s.log.warn({ bytes: bytes.length, max: AGENTS_MD_MAX }, "agy system prompt cut to agy's rule file limit");
  // Cut on a character boundary (no half UTF-8 sequence at the end).
  return bytes.subarray(0, AGENTS_MD_MAX).toString("utf8").replace(/�+$/, "");
}
