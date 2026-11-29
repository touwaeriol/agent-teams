// How the daemon answers agy's PreToolUse hook (protocol.md §5.2): platform tools are approved,
// the node policy (secret paths, dangerous shell, read-only rules) may refuse, then the session's
// approval mode decides (auto: approved here; ask: an approval card). The answer maps onto the agy
// SDK's canUseTool results: "allow" leaves the call to agy's own rules (behavior default: reads in the
// workspace), "approve" runs it although headless mode could not ask (behavior allow). The shared
// folder is not an agy workspace folder (its .agents/ would load): reads there are approved here.
import { resolve } from "node:path";
import type { AgyPermissionResult } from "../../agy-sdk/index.js";
import { isInside, realpathLoose } from "../../util/paths.js";
import { decideTool, type ToolPolicy } from "../policy.js";
import { commandOf, kindOf, pathOf, platformToolOf, policyTool, type AgyToolCall } from "./mapper.js";

export type PermissionAction = { action: "allow" } | { action: "approve" } | { action: "deny"; reason: string } | { action: "ask" };

export interface PermissionContext {
  policy: ToolPolicy;
  approval: "ask" | "auto";
  cwd: string;
  /** The session's platform tool names. */
  platformTools: readonly string[];
  /** Directories agy may read whatever the session (its MCP schema cache, the session's staged images), by real path. */
  agyDirs: readonly string[];
}

/**
 * The local decision for one tool call. Read-only sessions refuse every kind but reads, inert tools
 * and platform tools, and run a command only when bash_policy allows it; nothing of a read-only
 * session ever reaches the user as a card.
 */
export function decidePermission(c: PermissionContext, call: AgyToolCall): PermissionAction {
  if (platformToolOf(call, c.platformTools)) return { action: "approve" };
  const kind = kindOf(call.name);
  const path = pathOf(call);
  if (kind === "read" && path && inDirs(c.agyDirs, path)) return { action: "allow" };
  const input = kind === "execute" ? { command: commandOf(call) ?? "" } : path ? { file_path: path, path } : {};
  if (kind === "execute" && commandOf(call) === null && c.policy.readOnly) return { action: "deny", reason: "read-only session: command not recognised" };
  if (c.policy.readOnly && !["read", "inert", "execute"].includes(kind)) return { action: "deny", reason: `read-only session: ${call.name} is not allowed` };
  const d = decideTool(c.policy, policyTool(call), input, c.cwd);
  if (d) return { action: "deny", reason: d.deny };
  // agy refuses reads outside its workspace folders unless approved: the session's other readable folders.
  if (kind === "read" && path && inDirs([...c.policy.readRoots, ...(c.policy.memoryDirs ?? [])], resolve(c.cwd, path))) return { action: "approve" };
  if (kind === "read" || kind === "inert") return { action: "allow" };
  if (c.policy.readOnly) return { action: "approve" };
  // Tools of no known kind (browser, subagents…) follow agy's own rules: what it would have asked for is refused and reported (denied_actions).
  if (kind === "other") return c.approval === "auto" ? { action: "approve" } : { action: "allow" };
  return c.approval === "auto" ? { action: "approve" } : { action: "ask" };
}

/** A settled action as the agy SDK's permission result ("allow" leaves the call to agy's own rules). */
export function permissionResult(a: Exclude<PermissionAction, { action: "ask" }>): AgyPermissionResult {
  if (a.action === "deny") return { behavior: "deny", message: a.reason };
  return { behavior: a.action === "approve" ? "allow" : "default" };
}

/** path is inside one of dirs once symlinks and ".." are resolved (a link in there leads nowhere else). */
function inDirs(dirs: readonly string[], path: string): boolean {
  const real = realpathLoose(path);
  return real !== null && dirs.some((d) => isInside(realpathLoose(d) ?? d, real));
}
