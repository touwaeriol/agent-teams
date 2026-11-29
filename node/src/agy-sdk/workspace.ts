// What agy loads from a workspace folder by itself (customization-discovery docs, measured with 1.5.20):
// rules (AGENTS.md, GEMINI.md), and the .agents/ folder with hooks.json (shell commands run on each
// tool call), mcp_config.json, skills, plugins…, in each workspace folder (cwd and every --add-dir) and
// its parents up to the repository root, also when they appear while agy runs. Subfolders are not read.
// The SDK's sidecar is meant to be the only source of hooks and MCP servers: a query refuses to start
// agy on a workspace that holds executable customizations, and agy may not write one. Rule files only
// add to the prompt: they are reported, not refused.
import { existsSync, lstatSync } from "node:fs";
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
 * Deny rules that keep agy from writing executable customizations into these workspace folders (they
 * load at once; rule files stay writable, a session may edit its AGENTS.md).
 * agy matches a write_file target by whole path segments (measured with 1.5.20): write_file(<d>/.agent)
 * covers <d>/.agent/x but not <d>/.agent-notes/x or <d>/.agent-deliverables/x.
 */
export function customizationDeny(dirs: readonly string[]): string[] {
  const executable = NAMES.filter(([, kind]) => kind === "executable").map(([n]) => n);
  return dirs.flatMap((d) => executable.map((n) => `write_file(${join(resolve(d), n)})`));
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
