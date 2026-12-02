// How the daemon answers agy's session/request_permission (ACP): platform tools and read-only MCP
// servers are allowed, a read-only session refuses writing kinds, the node policy (secret paths,
// dangerous shell) may refuse, then the session's approval mode decides (auto: allowed here; ask:
// an approval card). agy offers allow_once / reject_once only (no allow_always).
import { isInside, realpathLoose } from "../../util/paths.js";
import { decideTool, type ToolPolicy } from "../policy.js";
import type { acp } from "./acp.js";
import { commandOf, isReadOnlyMcpCall, pathOf, platformToolOf, type AgyToolCall } from "./mapper.js";

export type PermissionAction = ({ action: "allow" } | { action: "deny"; reason: string } | { action: "ask" }) & {
  /** Something worth a log line (a read-only session let through a kind it cannot judge). */
  note?: string;
};

export interface PermissionContext {
  policy: ToolPolicy;
  approval: "ask" | "auto";
  readOnly: boolean;
  cwd: string;
  /** The session's platform tool names. */
  platformTools: readonly string[];
  /** All the session's MCP server names (platform included): a call's server is the longest match among them. */
  servers: readonly string[];
  /** MCP servers whose tools need no approval (read_only plugin / standalone servers). */
  readOnlyServers: readonly string[];
  /** Directories agy may read whatever the policy says (its MCP schema cache), by real path. */
  agyDirs: readonly string[];
}

/** What a read-only session does with a call of an ACP tool kind: writes are refused, reads and commands run, other kinds run but are worth a note. */
export function readOnlyVerdict(kind: acp.ToolKind | null | undefined): "reject" | "allow" | "unknown" {
  if (kind === "edit" || kind === "delete" || kind === "move") return "reject";
  if (kind === "execute" || kind === "read" || kind === "search" || kind === "fetch" || kind === "think") return "allow";
  return "unknown";
}

/** Kinds that never need an approval card (reads, thinking, mode switches). */
const NO_CARD = new Set<string>(["read", "search", "think", "switch_mode"]);

/** The local decision for one permission request. */
export function decidePermission(c: PermissionContext, call: AgyToolCall): PermissionAction {
  if (platformToolOf(call, c.platformTools)) return { action: "allow" };
  const kind = call.kind ?? "other";
  let note: string | undefined;
  if (c.readOnly) {
    const v = readOnlyVerdict(kind);
    if (v === "reject") return { action: "deny", reason: `this session is read-only: agy may not ${kind} files` };
    if (v === "unknown") note = `read-only session allowed a ${kind} call`;
  }
  const refused = policyRefusal(c, call, kind);
  if (refused) return { action: "deny", reason: refused };
  const withNote = (a: PermissionAction): PermissionAction => (note ? { ...a, note } : a);
  // switch_mode: agy 1.5.20 offers the model no tool to change its own mode (measured, #96); logged in case one comes.
  if (kind === "switch_mode") note ??= "agy asked to switch its mode";
  if (NO_CARD.has(kind) || isReadOnlyMcpCall(call, c.servers, c.readOnlyServers)) return withNote({ action: "allow" });
  // bypass (approval auto) is answered here, never with `agy acp --dangerously-skip-permissions`:
  // with that flag agy sends no permission requests at all, and the node policy above would never run.
  return withNote(c.approval === "auto" ? { action: "allow" } : { action: "ask" });
}

/** The Claude tool the node policy (sessions/policy.ts) checks a kind as. */
const POLICY_TOOL: Partial<Record<string, string>> = { read: "Read", search: "Grep", edit: "Edit", delete: "Edit", move: "Edit", execute: "Bash", fetch: "WebFetch" };

/** The node policy's refusal (secret paths, /proc, dangerous shell), null when it lets the call through. */
function policyRefusal(c: PermissionContext, call: AgyToolCall, kind: string): string | null {
  const path = pathOf(call);
  if ((kind === "read" || kind === "search") && path && inAgyDirs(c.agyDirs, path)) return null;
  const input = kind === "execute" ? { command: commandOf(call) ?? "" } : path ? { file_path: path, path } : {};
  // readOnly false: a read-only session is held by its kinds above, not by the policy's own read-only checks.
  const d = decideTool({ ...c.policy, readOnly: false }, POLICY_TOOL[kind] ?? `agy_${call.name ?? kind}`, input, c.cwd);
  return d ? d.deny : null;
}

/** path is inside one of dirs once symlinks and ".." are resolved (a link in there leads nowhere else). */
function inAgyDirs(dirs: readonly string[], path: string): boolean {
  const real = realpathLoose(path);
  return real !== null && dirs.some((d) => isInside(realpathLoose(d) ?? d, real));
}

/** The answer to agy: the option of the wanted kind (agy: "allow" allow_once, "deny" reject_once), or cancelled. */
export function permissionOutcome(options: readonly acp.PermissionOption[], allow: boolean | null): acp.RequestPermissionResponse {
  if (allow === null) return { outcome: { outcome: "cancelled" } };
  const kind = allow ? "allow_once" : "reject_once";
  const optionId = options.find((o) => o.kind === kind)?.optionId ?? (allow ? "allow" : "deny");
  return { outcome: { outcome: "selected", optionId } };
}
