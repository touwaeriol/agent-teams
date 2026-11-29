// What agy loads from a workspace folder by itself (customization-discovery docs, measured with 1.5.20):
// rules (AGENTS.md, GEMINI.md), and the .agents/ folder with hooks.json (shell commands run on each
// tool call), mcp_config.json, skills, plugins…, in each workspace folder (cwd and every --add-dir) and
// its parents up to the repository root, also when they appear while agy runs. Subfolders are not read.
// The SDK's sidecar is meant to be the only source of hooks and MCP servers: a query refuses to start
// agy on a workspace that holds any other, and agy may not write one.
import { existsSync, lstatSync } from "node:fs";
import { dirname, join, resolve } from "node:path";

/** The names agy reads in each workspace folder (.agent, _agents, _agent: older spellings of .agents). */
export const WORKSPACE_CUSTOMIZATIONS = [".agents", ".agent", "_agents", "_agent", "AGENTS.md", "GEMINI.md", join(".gemini", "config.json")];

/** The customizations agy would load from these workspace folders, as paths (none: safe to start). */
export function workspaceCustomizations(dirs: readonly string[]): string[] {
  const found = dirs.flatMap((d) => scannedFolders(resolve(d)).flatMap((f) => WORKSPACE_CUSTOMIZATIONS.map((n) => join(f, n)).filter(present)));
  return [...new Set(found)];
}

/**
 * Deny rules that keep agy from writing customizations into these workspace folders (they load at once).
 * agy matches a write_file target by whole path segments (measured with 1.5.20): write_file(<d>/.agent)
 * covers <d>/.agent/x but not <d>/.agent-notes/x or <d>/.agent-deliverables/x.
 */
export function customizationDeny(dirs: readonly string[]): string[] {
  return dirs.flatMap((d) => WORKSPACE_CUSTOMIZATIONS.map((n) => `write_file(${join(resolve(d), n)})`));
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
