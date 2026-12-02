import type { AgentSpec } from "../protocol.js";

/** AgentSpec fields set to something a runtime has no native way to apply. */
export const unsupportedIf = {
  allowed_tools: (a: AgentSpec) => a.allowed_tools.length > 0,
  disallowed_tools: (a: AgentSpec) => a.disallowed_tools.length > 0,
  max_turns: (a: AgentSpec) => a.max_turns != null,
  builtin_tools: (a: AgentSpec) => a.builtin_tools.mode !== "all",
} satisfies Record<string, (a: AgentSpec) => boolean>;

/** The listed fields this AgentSpec sets. */
export function unsupported(a: AgentSpec, fields: (keyof typeof unsupportedIf)[]): string[] {
  return fields.filter((f) => unsupportedIf[f](a));
}
