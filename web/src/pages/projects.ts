import { $t } from "@/i18n";
import type { ProjectView } from "@/api/views";
import { inProjectOrder, matchesProject } from "@/components/shell/projects";

/** Pinned first, then most recently updated; archived projects only if nothing else. */
export function recentProject(list: ProjectView[]): ProjectView | undefined {
  const live = list.filter((p) => !p.archived);
  const byRecent = (a: ProjectView, b: ProjectView) => Number(b.pinned) - Number(a.pinned) || Date.parse(b.updated_at) - Date.parse(a.updated_at);
  return live.sort(byRecent)[0] ?? list[0];
}

/** The projects page (/projects, the 项目 tab on phones): pinned, then the other projects, then, with `sessions`, the
 * plain sessions (#107: phones have no sidebar, so they are listed here), each in the stable project order with
 * archived ones last; filtered by the search text. */
export function projectGroups(list: ProjectView[], q = "", sessions = false) {
  const shown = inProjectOrder(list.filter((p) => (sessions || p.kind !== "session") && matchesProject(p, q)));
  const pinned = shown.filter((p) => p.pinned && !p.archived);
  const rest = (session: boolean) => {
    const of = shown.filter((p) => !pinned.includes(p) && (p.kind === "session") === session);
    return [...of.filter((p) => !p.archived), ...of.filter((p) => p.archived)];
  };
  return [
    { id: "pinned", title: $t("已置顶"), items: pinned },
    { id: "projects", title: $t("其他项目"), items: rest(false) },
    { id: "sessions", title: $t("普通会话"), items: rest(true) },
  ].filter((g) => g.items.length > 0);
}
