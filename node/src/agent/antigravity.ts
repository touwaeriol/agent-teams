// AgentSpec → AntigravitySessionOptions (#96): server spec.go antigravityOptions /
// controls.go soloAntigravity. agy has no built-in tool list or tool rules for its main agent:
// those are reported unsupported and not emulated.
import type { AgentSpec, AntigravitySessionOptions } from "../protocol.js";
import type { RuntimeTranslation } from "./types.js";
import { unsupported } from "./unsupported.js";

export function translateAntigravity(a: AgentSpec): RuntimeTranslation<AntigravitySessionOptions> {
  const readOnly = a.profile === "read_only";
  // read_only sessions are held by agy's own deny rules, and the coordinator's every non-platform tool
  // is refused by the daemon (deny_non_platform_tools); their permission requests are allowed, as a bypass writer's.
  const auto = readOnly || a.profile === "coordinator" || a.mode === "bypassPermissions";
  const effort = effortOf(a);
  const options: AntigravitySessionOptions = { model: a.model, system_append: a.instructions, read_only: readOnly, approval: auto ? "auto" : "ask", ...(effort ? { effort } : {}) };
  return { options, unsupported: unsupported(a, ["builtin_tools", "allowed_tools", "disallowed_tools", "max_turns"]) };
}

/** Thought levels an agy model id may end with ("gemini-4-neon-high", ids from `agy models`). */
const LEVEL_SUFFIX = /-(minimal|low|medium|high|xhigh|max)$/;

/**
 * The thought level (ACP thought_level) the session opens with. A model id that already names a
 * level was picked with that level: the driver lets effort win over the suffix, so a project or
 * role default must not override it, and the effort is left out (the suffix stands). A level
 * picked later in the session goes through set_mode, which sets effort explicitly.
 */
function effortOf(a: AgentSpec): string | undefined {
  return a.effort && !LEVEL_SUFFIX.test(a.model) ? a.effort : undefined;
}
