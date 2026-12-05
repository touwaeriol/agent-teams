import type { PermissionResult, PermissionUpdate } from "@anthropic-ai/claude-agent-sdk";
import { ApprovalCancelled } from "../../approvals.js";
import type { ApprovalResolve } from "../../protocol.js";

/** A card cancelled by the daemon stopping: neutral, so the model waits for the resume note instead of for "the user". */
export const RESTART_DENY = "（平台）节点维护，这次工具调用没有执行；会话恢复后会收到续接提示，届时再判断要不要重做。";

/** approval.resolve → SDK PermissionResult (protocol.md §5.2); never returns null. */
export function toPermissionResult(res: ApprovalResolve, input: Record<string, unknown>, suggestions?: PermissionUpdate[]): PermissionResult {
  if (res.decision === "deny") return { behavior: "deny", message: res.message || "The user denied this action." };
  const allow: PermissionResult = { behavior: "allow", updatedInput: res.updated_input ?? input };
  if (res.decision === "allow_always" && suggestions?.length) allow.updatedPermissions = sessionScoped(suggestions);
  return allow;
}

/** A cancelled approval card → deny without interrupting the turn (a restart's cancel says why, neutrally). */
export function cancelledResult(err: unknown): PermissionResult {
  const restart = err instanceof ApprovalCancelled && err.reason === "process_restarted";
  return { behavior: "deny", message: restart ? RESTART_DENY : "The approval request was cancelled.", interrupt: false };
}

/** Every PermissionUpdate.destination becomes "session", so nothing is written into the worktree. */
export function sessionScoped(updates: PermissionUpdate[]): PermissionUpdate[] {
  return updates.map((u) => ({ ...u, destination: "session" }) as PermissionUpdate);
}
