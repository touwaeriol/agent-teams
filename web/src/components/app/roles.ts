import { $t } from "@/i18n";
import type { RoleView } from "@/api/views";
import { roleRuntimes, runtimeLabel } from "@/lib/runtimes";

/** Lead + member roles as chips (NewProject “项目团队”). */
export function teamChips(roles: RoleView[]): { name: string; kind: string }[] {
  return roles
    .filter((r) => r.tier !== "coordinator")
    .sort((a, b) => (a.tier === "lead" ? -1 : b.tier === "lead" ? 1 : a.sort - b.sort))
    .map((r) => ({ name: r.tier === "lead" ? $t("组长") : r.title || r.role, kind: roleRuntimes(r).map(runtimeLabel).join(" / ") }));
}
