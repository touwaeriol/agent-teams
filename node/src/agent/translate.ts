// The runtime-neutral agent definition (session.open.agent, AgentSpec) → the runtime's native
// options block (#96). Pure: the daemon fills the block in before anything reads the spec, so the
// drivers and the session manager keep working on claude / codex / antigravity as before.
import type { AgentSpec, SessionOpen } from "../protocol.js";
import { translateAntigravity } from "./antigravity.js";
import { translateClaude, type ClaudeNativeOptions } from "./claude.js";
import { translateCodex } from "./codex.js";
import type { TranslateTop } from "./types.js";

export interface Translation {
  claude?: ClaudeNativeOptions;
  codex?: SessionOpen["codex"];
  antigravity?: SessionOpen["antigravity"];
  /** AgentSpec fields the runtime cannot apply natively: ignored (and reported once), never emulated. */
  unsupported: string[];
}

const translators: Record<SessionOpen["runtime"], (a: AgentSpec, top: TranslateTop) => Translation> = {
  claude: (a, top) => block("claude", translateClaude(a, top)),
  codex: (a) => block("codex", translateCodex(a)),
  antigravity: (a) => block("antigravity", translateAntigravity(a)),
};

function block<K extends "claude" | "codex" | "antigravity">(key: K, t: { options: NonNullable<Translation[K]>; unsupported: string[] }): Translation {
  return { [key]: t.options, unsupported: t.unsupported };
}

/** The native block of an open carrying an AgentSpec; an open without one (older console) has nothing to translate. */
export function translate(open: SessionOpen): Translation {
  return open.agent ? translators[open.runtime](open.agent, open) : { unsupported: [] };
}

/**
 * session.open with its runtime's block filled in from the AgentSpec. An open without agent, or
 * whose block is already there (a spec restored from disk keeps its remembered mode), is returned as it is.
 */
export function nativeOpen(open: SessionOpen): SessionOpen {
  if (!open.agent || open[open.runtime]) return open;
  const { unsupported: _, ...blocks } = translate(open);
  return { ...open, ...blocks };
}
