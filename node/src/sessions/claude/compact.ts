import type { SessionOpen } from "../../protocol.js";

/**
 * Claude Code's autocompact setting for the role's threshold (session.open.context.compact_at_tokens, #157).
 *
 * Measured against the bundled CLI (SDK 0.3.325, scripts/smoke-compact.ts):
 * - CLAUDE_CODE_AUTO_COMPACT_WINDOW is the window in tokens, clamped to 100K…1M and to the
 *   model's own window;
 * - without CLAUDE_AUTOCOMPACT_PCT_OVERRIDE autocompact fires at window − 33K (the 20K reserve
 *   for the summary's output plus 13K).
 * So the window is threshold + 33K; the console's thresholds start at 100K, so no percentage is
 * needed. Without a threshold nothing is set (the CLI's own default).
 */
export const CLAUDE_MIN_WINDOW = 100_000;
export const CLAUDE_MAX_WINDOW = 1_000_000;
export const COMPACT_MARGIN = 33_000;

export function claudeCompactEnv(context: SessionOpen["context"]): Record<string, string> {
  const at = context?.compact_at_tokens;
  if (!at) return {};
  const window = Math.min(CLAUDE_MAX_WINDOW, Math.max(CLAUDE_MIN_WINDOW, at + COMPACT_MARGIN));
  return { CLAUDE_CODE_AUTO_COMPACT_WINDOW: String(window) };
}
