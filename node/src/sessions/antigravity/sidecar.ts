// The per-session sidecar folder agy gets with --add-dir (agy reads AGENTS.md and .agents/ of every
// workspace folder: customization-discovery docs, measured with 1.5.19): the system prompt as
// AGENTS.md, the platform's and the plugins' MCP servers as .agents/mcp_config.json, and the
// PreToolUse hook that sends every tool call to the daemon as .agents/hooks.json. It lives under
// agy's HOME, never in the worktree, and is rewritten on every start (the tool host URL rotates).
import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { Logger } from "../../util/log.js";
import { PLATFORM_SERVER } from "./mapper.js";

/** An MCP server in agy's mcp_config.json form. */
export type AgyMcpServer = { command: string; args: string[]; env: Record<string, string> } | { serverUrl: string; headers: Record<string, string> };

export interface Sidecar {
  /** The folder (passed with --add-dir). */
  dir: string;
  /** The --settings JSON: session-only settings over agy's settings.json. */
  settings: string;
}

export interface SidecarSpec {
  dir: string;
  /** The session's working directory (agy lists the sidecar first among its workspace folders). */
  cwd: string;
  systemPrompt: string;
  platformUrl: string;
  plugins: Record<string, AgyMcpServer>;
  /** Shell command agy runs for each tool call (agent-teams-node agy-hook <url>). */
  hookCommand: string;
  readOnly: boolean;
  /** Deny rules of agy's settings.json: --settings replaces the list, so they are repeated. */
  baseDeny: string[];
  log: Logger;
}

/** agy truncates a rule file above 24,000 bytes (rules docs). */
export const AGENTS_MD_MAX = 24_000;
/** How long agy waits for the hook: an approval card may stay open (agy refuses the call after it). */
export const HOOK_TIMEOUT_S = 3600;
/** Deny rules of read-only sessions (permissions docs: actions write_file, read_url, execute_url). */
export const READ_ONLY_DENY = ["write_file(*)", "read_url(*)", "execute_url(*)"];

export function writeSidecar(s: SidecarSpec): Sidecar {
  mkdirSync(join(s.dir, ".agents"), { recursive: true, mode: 0o700 });
  writeFileSync(join(s.dir, "AGENTS.md"), agentsMd(s), { mode: 0o600 });
  const mcpServers = { ...s.plugins, [PLATFORM_SERVER]: { serverUrl: s.platformUrl, headers: {} } };
  writeFileSync(join(s.dir, ".agents", "mcp_config.json"), JSON.stringify({ mcpServers }, null, 2), { mode: 0o600 });
  const hooks = { "agent-teams": { PreToolUse: [{ matcher: "*", hooks: [{ type: "command", command: s.hookCommand, timeout: HOOK_TIMEOUT_S }] }] } };
  writeFileSync(join(s.dir, ".agents", "hooks.json"), JSON.stringify(hooks, null, 2), { mode: 0o600 });
  // The sidecar itself is never written by the agent (its hooks and MCP servers); read-only sessions write
  // nowhere and open no web page. agy's rules name actions, not tools: write_file covers every writing tool
  // (write_to_file, replace_file_content…). Commands stay with the hook (bash_policy decides them).
  const deny = [...s.baseDeny, `write_file(${s.dir})`, ...(s.readOnly ? READ_ONLY_DENY : [])];
  return { dir: s.dir, settings: JSON.stringify({ permissions: { deny: [...new Set(deny)] } }) };
}

export function removeSidecar(dir: string): void {
  rmSync(dir, { recursive: true, force: true });
}

function agentsMd(s: SidecarSpec): string {
  const head = `Your working directory is ${s.cwd}: create and edit files there, never in ${s.dir} (that folder only holds this session's configuration).`;
  const text = s.systemPrompt ? `${head}\n\n${s.systemPrompt}` : head;
  const bytes = Buffer.from(text, "utf8");
  if (bytes.length <= AGENTS_MD_MAX) return text;
  s.log.warn({ bytes: bytes.length, max: AGENTS_MD_MAX }, "agy system prompt cut to agy's rule file limit");
  // Cut on a character boundary (no half UTF-8 sequence at the end).
  return bytes.subarray(0, AGENTS_MD_MAX).toString("utf8").replace(/�+$/, "");
}
