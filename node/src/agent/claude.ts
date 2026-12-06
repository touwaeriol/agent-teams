// AgentSpec → ClaudeSessionOptions (#96): the decisions server/internal/orchestrator/spec.go
// (claudeOptions, allowMemoryFiles, applySkills, applyMcpServers) made for the legacy block.
import type { AgentSpec, ClaudeSessionOptions } from "../protocol.js";
import { approvedTools, builtinChoice, merge } from "./tools.js";
import type { RuntimeTranslation, TranslateTop } from "./types.js";

/** ClaudeSessionOptions plus all_tools: the SDK gets every built-in tool (tools preset claude_code, SDK 0.3.325). */
export interface ClaudeNativeOptions extends ClaudeSessionOptions {
  all_tools?: boolean;
}

/** Claude's built-in tool names a role's builtin_tools may list (server runtimes.go ToolNames). */
export const CLAUDE_TOOLS = ["Read", "Glob", "Grep", "Edit", "Write", "NotebookEdit", "Bash", "WebFetch", "WebSearch", "Task",
  "TodoWrite", "AskUserQuestion", "EnterPlanMode", "ExitPlanMode"] as const;

const PLATFORM = "mcp__platform__*";
const SKILL = "Skill";
const READ_TOOLS = ["Read", "Glob", "Grep", "Bash"];
/** The chat goes through these (live checklist, question card): every profile keeps them. */
const CHAT_TOOLS = ["TodoWrite", "AskUserQuestion"];
const PLAN_TOOLS = ["EnterPlanMode", "ExitPlanMode"];
const WRITE_TOOLS = ["Edit", "Write", "NotebookEdit", "MultiEdit"];
const COORDINATOR_DENY = ["Bash", "Edit", "Write", "MultiEdit", "NotebookEdit", "Read", "Glob", "Grep", "WebFetch", "WebSearch", "Task"];
const MEMORY_FILE_TOOLS = ["Read", "Glob", "Grep", "Edit", "Write"];

type Profile = (a: AgentSpec, top: TranslateTop) => Partial<ClaudeNativeOptions>;

const profiles: Record<AgentSpec["profile"], Profile> = {
  coordinator: () => ({ tools: [...CHAT_TOOLS], disallowed_tools: COORDINATOR_DENY, permission_mode: "dontAsk", deny_non_platform_tools: true }),
  read_only: (a) => ({
    tools: merge(READ_TOOLS, CHAT_TOOLS), disallowed_tools: merge(WRITE_TOOLS, a.disallowed_tools), permission_mode: "dontAsk", read_only: true,
    allowed_tools: merge([PLATFORM], READ_TOOLS, CHAT_TOOLS, a.allowed_tools),
    ...(a.bash_policy ? { bash_policy: a.bash_policy } : {}), ...(a.sandbox ? { sandbox: a.sandbox } : {}), ...refs(a),
  }),
  writer: (a, top) => ({
    ...writerTools(a, top), allowed_tools: merge([PLATFORM], a.allowed_tools),
    // auto opens as default: the driver switches once the model supports it.
    permission_mode: a.mode === "auto" ? "default" : a.mode, ...(a.mode === "auto" ? { prefer_auto: true } : {}),
    ...(a.permission === "bypass" ? { allow_dangerously_skip_permissions: true } : {}), ...(a.sandbox ? { sandbox: a.sandbox } : {}), ...refs(a),
  }),
};

export function translateClaude(a: AgentSpec, top: TranslateTop): RuntimeTranslation<ClaudeNativeOptions> {
  const base: ClaudeNativeOptions = { model: a.model, system_append: a.instructions, setting_sources: [], tools: [], allowed_tools: [PLATFORM], permission_mode: "default",
    ...(a.effort ? { effort: a.effort } : {}), ...(a.max_turns != null ? { max_turns: a.max_turns } : {}) };
  const c = withMemoryFiles({ ...base, ...profiles[a.profile](a, top) }, a);
  const skills = top.skills?.length ? [SKILL] : [];
  c.tools = merge(c.tools, skills);
  // dontAsk profiles (coordinator, read_only) have no permission cards: every server the role brings is pre-approved.
  c.allowed_tools = merge(c.allowed_tools, skills, approvedTools(top.mcp_servers, a.profile !== "writer"));
  if (!c.disallowed_tools?.length) delete c.disallowed_tools;
  return { options: c, unsupported: [] };
}

/**
 * A writer's built-in tools from builtin_tools: all (the SDK preset), only the listed ones, or all
 * but the listed ones (added to disallowed_tools). The platform's chat / plan / Skill tools always stay.
 */
function writerTools(a: AgentSpec, top: TranslateTop): Partial<ClaudeNativeOptions> {
  const platform = merge(CHAT_TOOLS, PLAN_TOOLS, top.skills?.length ? [SKILL] : []);
  const choice = builtinChoice(a.builtin_tools, CLAUDE_TOOLS);
  if (choice.kind === "only") return { tools: merge(choice.keep, platform), disallowed_tools: merge(a.disallowed_tools) };
  const deny = choice.kind === "except" ? choice.drop.filter((t) => !platform.includes(t)) : [];
  return { tools: platform, all_tools: true, disallowed_tools: merge(a.disallowed_tools, deny) };
}

/** coordinator / read_only with memory_files: the file tools work in the memory directories; a tool the role disallows stays off. */
function withMemoryFiles(c: ClaudeNativeOptions, a: AgentSpec): ClaudeNativeOptions {
  if (!a.memory_files || a.profile === "writer") return c;
  return { ...c, memory_files: true, tools: merge(c.tools, MEMORY_FILE_TOOLS), allowed_tools: merge(c.allowed_tools, MEMORY_FILE_TOOLS),
    disallowed_tools: (c.disallowed_tools ?? []).filter((t) => !MEMORY_FILE_TOOLS.includes(t) || a.disallowed_tools.includes(t)) };
}

function refs(a: AgentSpec): Partial<ClaudeNativeOptions> {
  return a.protected_refs ? { protected_refs: a.protected_refs } : {};
}

/**
 * The built-in tools a session reports at open (session.opened init.tools). With all_tools the SDK
 * names its tools only in the first turn's system/init (turn_started.tools); until then the known
 * Claude tools stand in for the preset, less the disallowed ones.
 */
export function openTools(c: ClaudeNativeOptions): string[] {
  if (!c.all_tools) return c.tools;
  return merge(CLAUDE_TOOLS, c.tools).filter((t) => !c.disallowed_tools?.includes(t));
}
