// Shared office helpers.
import type { CheckView } from "@/api/views";

/** CI lights: the focused thread's checks, else the latest thread that has any. */
export function pickChecks(ci: Record<string, CheckView[]>, focus: number | null): CheckView[] {
  if (focus !== null) return ci[String(focus)] ?? [];
  const nos = Object.keys(ci).map(Number).sort((a, b) => b - a);
  return nos.map((n) => ci[String(n)]).find((c) => c?.length) ?? [];
}
