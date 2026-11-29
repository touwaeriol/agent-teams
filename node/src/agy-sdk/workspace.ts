// What agy loads from a workspace folder by itself (customization-discovery docs, measured with 1.5.20):
// rules (AGENTS.md, GEMINI.md), and the .agents/ folder with hooks.json (shell commands run on each
// tool call), mcp_config.json, skills, plugins…, in each workspace folder (cwd and every --add-dir) and
// its parents up to the repository root, also when they appear while agy runs. Subfolders are not read.
// The SDK's sidecar is meant to be the only source of hooks and MCP servers: a query refuses to start
// agy on a workspace that holds executable customizations, and agy may not write one. Rule files only
// add to the prompt: they are reported, not refused.
import { existsSync, lstatSync, readdirSync, readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";

/** executable: hooks, MCP servers, plugins (or where to find them); prompt: rule files. */
export type CustomizationKind = "executable" | "prompt";

/**
 * The names agy reads in each workspace folder, by kind (.agent, _agents, _agent: older spellings of
 * .agents; .gemini/config.json may point the personal customization folder, hooks included, elsewhere).
 */
export const WORKSPACE_CUSTOMIZATIONS: Readonly<Record<string, CustomizationKind>> = {
  ".agents": "executable", ".agent": "executable", "_agents": "executable", "_agent": "executable", [join(".gemini", "config.json")]: "executable",
  "AGENTS.md": "prompt", "GEMINI.md": "prompt",
};

/**
 * What agy loads for every session from its home's personal folder (~/.gemini/config/; hooks, MCP and
 * plugins docs): hooks, MCP servers, plugins and their manifest. The platform's agy home holds none of
 * them (logins live in ~/.gemini/antigravity-cli/), so any is refused like a workspace one.
 */
export const PERSONAL_CUSTOMIZATIONS: readonly string[] = ["hooks.json", "mcp_config.json", "plugins", "plugins.json"].map((n) => join(".gemini", "config", n));

export interface WorkspaceCustomization {
  path: string;
  kind: CustomizationKind;
}

const NAMES = Object.entries(WORKSPACE_CUSTOMIZATIONS);

/** The customizations agy would load from these workspace folders. */
export function workspaceCustomizations(dirs: readonly string[]): WorkspaceCustomization[] {
  const folders = [...new Set(dirs.flatMap((d) => scannedFolders(resolve(d))))];
  return folders.flatMap((f) => NAMES.map(([n, kind]) => ({ path: join(f, n), kind }))).filter((c) => present(c.path));
}

/**
 * The customizations agy would load from the personal folder of this home (none without a home).
 * agy writes an empty mcp_config.json there itself (measured on docker-erio): an inert one counts as none.
 */
export function personalCustomizations(home: string | undefined): WorkspaceCustomization[] {
  return home ? PERSONAL_CUSTOMIZATIONS.map((n) => ({ path: join(resolve(home), n), kind: "executable" as const })).filter((c) => present(c.path) && !inert(c.path)) : [];
}

/** Holds nothing to load: an empty folder, or a file that is blank or JSON whose every value is empty ({}, {"mcpServers": {}}). Unreadable: not inert. */
function inert(p: string): boolean {
  try {
    if (lstatSync(p).isDirectory()) return readdirSync(p).length === 0;
    const text = readFileSync(p, "utf8").trim();
    return !text || Object.values(JSON.parse(text) as object).every(empty);
  } catch {
    return false;
  }
}

const empty = (v: unknown): boolean => v == null || (typeof v === "object" && Object.keys(v).length === 0);

/**
 * Deny rules that keep agy from writing executable customizations into these workspace folders and the
 * personal folder of home (they load at once; rule files stay writable, a session may edit its AGENTS.md).
 * agy matches a write_file target by whole path segments (measured with 1.5.20): write_file(<d>/.agent)
 * covers <d>/.agent/x but not <d>/.agent-notes/x or <d>/.agent-deliverables/x.
 */
export function customizationDeny(dirs: readonly string[], home?: string): string[] {
  const executable = NAMES.filter(([, kind]) => kind === "executable").map(([n]) => n);
  const personal = home ? PERSONAL_CUSTOMIZATIONS.map((n) => `write_file(${join(resolve(home), n)})`) : [];
  return [...dirs.flatMap((d) => executable.map((n) => `write_file(${join(resolve(d), n)})`)), ...personal];
}

/** The folder and, inside a repository, its parents up to the repository root (the folder holding .git). */
function scannedFolders(dir: string): string[] {
  const chain: string[] = [];
  for (let d = dir; ; d = dirname(d)) {
    chain.push(d);
    if (present(join(d, ".git"))) return chain;
    if (dirname(d) === d) return [dir];
  }
}

/** Exists, a dangling link too (agy may follow it once its target appears). */
function present(p: string): boolean {
  if (existsSync(p)) return true;
  try {
    return lstatSync(p).isSymbolicLink();
  } catch {
    return false;
  }
}
