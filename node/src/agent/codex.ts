// AgentSpec → CodexSessionOptions (#96): server spec.go codexOptions / controls.go soloCodex,
// plus builtin_tools as Codex's own feature switches (thread/start config). Codex has no tool
// allow/deny lists, so those are reported unsupported and not emulated.
import type { AgentSpec, CodexSessionOptions } from "../protocol.js";
import { builtinChoice } from "./tools.js";
import type { RuntimeTranslation } from "./types.js";
import { unsupported } from "./unsupported.js";

/** Codex switches a role's builtin_tools may name, with the config override that turns each off. */
export const CODEX_SWITCHES: Record<string, [key: string, off: unknown]> = {
  shell_tool: ["features.shell_tool", false],
  unified_exec: ["features.unified_exec", false],
  view_image: ["features.view_image", false],
  web_search: ["web_search", "disabled"],
  agents: ["agents.enabled", false],
  update_plan: ["tools.update_plan.enabled", false],
  image_generation: ["features.image_generation", false],
  js_repl: ["features.js_repl", false],
};
/** The live checklist (the chat's todos) stays whatever the role allows. */
const PLATFORM_SWITCHES = ["update_plan"];

type Mode = Pick<CodexSessionOptions, "sandbox" | "approval_policy" | "approvals_reviewer"> & { config: boolean };

const modes: Partial<Record<AgentSpec["mode"], Mode>> = {
  bypassPermissions: { sandbox: "danger-full-access", approval_policy: "never", config: false },
  auto: { sandbox: "workspace-write", approval_policy: "on-request", approvals_reviewer: "auto_review", config: true },
};
const askMode: Mode = { sandbox: "workspace-write", approval_policy: "untrusted", config: true };
const readOnly: Mode = { sandbox: "read-only", approval_policy: "never", config: false };

/** The features each profile switches off: a writer's are its builtin_tools; the coordinator keeps only the platform's tools and the checklist. */
const profileSwitches: Record<AgentSpec["profile"], (a: AgentSpec) => Record<string, unknown>> = {
  writer: switchesOff,
  coordinator: (a) => switchesOff({ ...a, builtin_tools: { mode: "allow", tools: [] } }),
  read_only: () => ({}),
};

export function translateCodex(a: AgentSpec): RuntimeTranslation<CodexSessionOptions> {
  // The coordinator writes no files either: the read-only sandbox, with no shell tools left to run in it.
  const { config: withRoots, ...mode } = a.profile === "writer" ? modes[a.mode] ?? askMode : readOnly;
  // A session's employee keeps its writable roots in bypassPermissions: a later switch to 手动/自动 builds its sandbox from them.
  const roots = withRoots || (a.solo === true && a.profile === "writer");
  const config = { ...(roots ? writableRoots(a) : {}), ...profileSwitches[a.profile](a) };
  const options: CodexSessionOptions = { model: a.model, developer_instructions: a.instructions, ...mode,
    ...(Object.keys(config).length ? { config } : {}), ...(a.effort ? { effort: a.effort } : {}) };
  return { options, unsupported: unsupported(a, ["allowed_tools", "disallowed_tools", "max_turns"]) };
}

function writableRoots(a: AgentSpec): Record<string, unknown> {
  return { sandbox_workspace_write: { writable_roots: a.writable_roots ?? [], network_access: a.network === true } };
}

/** The config overrides that switch off the features builtin_tools leaves out. */
export function switchesOff(a: AgentSpec): Record<string, unknown> {
  const known = Object.keys(CODEX_SWITCHES);
  const choice = builtinChoice(a.builtin_tools, known);
  const off = choice.kind === "only" ? known.filter((n) => !choice.keep.includes(n) && !PLATFORM_SWITCHES.includes(n))
    : choice.kind === "except" ? choice.drop : [];
  return Object.fromEntries(off.map((n) => CODEX_SWITCHES[n]!));
}
