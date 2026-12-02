// AgentSpec → AntigravitySessionOptions (#96): server spec.go antigravityOptions /
// controls.go soloAntigravity. agy has no built-in tool list or tool rules for its main agent:
// those are reported unsupported and not emulated.
import type { AgentSpec, AntigravitySessionOptions } from "../protocol.js";
import type { RuntimeTranslation } from "./types.js";
import { unsupported } from "./unsupported.js";

export function translateAntigravity(a: AgentSpec): RuntimeTranslation<AntigravitySessionOptions> {
  const readOnly = a.profile === "read_only";
  // read_only sessions are held by agy's own deny rules; their permission requests are allowed, as a bypass writer's.
  const auto = readOnly || a.mode === "bypassPermissions";
  const options: AntigravitySessionOptions = { model: a.model, system_append: a.instructions, read_only: readOnly, approval: auto ? "auto" : "ask" };
  return { options, unsupported: unsupported(a, ["builtin_tools", "allowed_tools", "disallowed_tools", "max_turns"]) };
}
