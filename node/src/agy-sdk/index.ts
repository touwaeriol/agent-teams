/**
 * agy SDK: the Antigravity CLI (agy, headless stream-json mode) as a query() in the manner of the
 * Claude Agent SDK. It knows agy and nothing of the platform: the node's session driver
 * (sessions/antigravity/driver.ts) maps its messages to session events and its canUseTool to approvals.
 *
 * @example One prompt
 * ```ts
 * for await (const m of query({ prompt: "list the files", options: { cwd: "/work" } })) {
 *   if (m.type === "assistant") process.stdout.write(m.text_delta);
 *   if (m.type === "result") console.log(m.subtype, m.usage);
 * }
 * ```
 *
 * @example A long-running conversation with permission checks and an MCP server
 * ```ts
 * const prompt = new AgyPromptStream();
 * const q = query({ prompt, options: {
 *   home: "/srv/agy-home", cwd: "/work", model: "gemini-4-neon-high", resume: savedId,
 *   appendSystemPrompt: "Answer briefly.",
 *   mcpServers: { tools: { type: "http", url: "http://127.0.0.1:8080/mcp" } },
 *   canUseTool: async (name, input, { signal }) => (name === "run_command" ? { behavior: "deny", message: "no shell" } : { behavior: "allow" }),
 *   readOnly: false,
 * } });
 * const { conversation_id } = await q.initialized(); // throws AgyStartError (kind auth | resume | start | workspace)
 * prompt.send("hello");
 * for await (const m of q) if (m.type === "result") prompt.send("and now?"); // q.interrupt(), q.setModel(), q.close()
 * ```
 */
export { query, hookDecision, AgyExitError, AgyStartError, type AgyAbortReason, type AgyInit, type AgyOptions, type AgyPermissionResult, type AgyQuery, type CanUseTool, type Lazy } from "./query.js";
export type { AgyMessage, AgyRaw, AgyRawResult, AgyResultMessage, AgyStartFailureKind, AgyStepUpdate, AgyUsage } from "./messages.js";
export { addUsage, isAuthError, isInterrupted, parseAgyError, resultMessage } from "./messages.js";
export { AgyPromptStream, AsyncQueue, type AgyUserMessage } from "./stream.js";
export { agyHookMain, defaultHookCommand, LoopbackHookHost, type AgyHookHandler, type AgyHookHost } from "./hook.js";
export { AGENTS_MD_MAX, HOOK_TIMEOUT_S, READ_ONLY_DENY, writeSidecar, type AgyMcpServerConfig } from "./sidecar.js";
export { customizationDeny, personalCustomizations, workspaceCustomizations, PERSONAL_CUSTOMIZATIONS, WORKSPACE_CUSTOMIZATIONS, type CustomizationKind, type WorkspaceCustomization } from "./workspace.js";
export { listModels, parseModels, type AgyModel } from "./models.js";
export { parseQuota, quotaAuthFailed, readQuota, runUsage, windowOf, type AgyQuota, type AgyQuotaBucket, type AgyQuotaGroup } from "./usage.js";
export type { AgyLogger, AgySpawn } from "./process.js";
