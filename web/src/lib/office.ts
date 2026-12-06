// Shared office helpers kept minimal to avoid conflicts with #127.
import type { CheckView } from "@/api/views";

/** Project-level member filter kept for settings/team/staff.ts until #127 removes it. */
export const isStaff = (e: { tier: string; staff?: boolean }): boolean => e.tier === "member" && e.staff !== false;

/** CI lights: the focused thread's checks, else the latest thread that has any. */
export function pickChecks(ci: Record<string, CheckView[]>, focus: number | null): CheckView[] {
  if (focus !== null) return ci[String(focus)] ?? [];
  const nos = Object.keys(ci).map(Number).sort((a, b) => b - a);
  return nos.map((n) => ci[String(n)]).find((c) => c?.length) ?? [];
}
