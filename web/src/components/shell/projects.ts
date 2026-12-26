import { $t } from "@/i18n";
import type { ProjectView, ThreadView } from "@/api/views";
import { isSession } from "@/components/app/session/session";
import type { RecentThread } from "@/lib/recentNav";
import { filterThreads, lastActivity, NO_FILTER } from "@/lib/threadList";

export const SIDEBAR_RECENT_THREADS = 10;
const EMPTY_VISITED: ReadonlyMap<string, number> = new Map();

export type SidebarGroupId = "pinned" | "projects" | "sessions";

export interface SidebarGroup {
  id: SidebarGroupId;
  title: string;
  items: ProjectView[];
}

export interface SidebarThreadItem {
  pid: string;
  no: number;
  projectName: string;
  thread: ThreadView | null;
}

/** What a search looks in (older servers send no goal). */
type Searched = Pick<ProjectView, "name" | "description" | "repos"> & Partial<Pick<ProjectView, "goal">>;

export function matchesProject(p: Searched, q: string): boolean {
  const needle = q.trim().toLowerCase();
  if (!needle) return true;
  return [p.name, p.goal ?? "", p.description, ...(p.repos ?? []).map((r) => r.repo)].some((s) => s.toLowerCase().includes(needle));
}

type Ordered = Pick<ProjectView, "id" | "pinned" | "created_at"> & { sort_order?: number };

/** The one stable project order (matches the server): pinned first, then the user's manual
 * sort_order, then newest created. Activity and visits never move a project. */
export const byProjectOrder = (a: Ordered, b: Ordered): number =>
  Number(b.pinned) - Number(a.pinned) ||
  (a.sort_order ?? 0) - (b.sort_order ?? 0) ||
  Date.parse(b.created_at ?? "") - Date.parse(a.created_at ?? "") ||
  (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);

/** A sorted copy in the stable project order. */
export const inProjectOrder = <T extends Ordered>(list: readonly T[]): T[] => [...list].sort(byProjectOrder);

/** What the project switcher lists: the live projects matching `q` (the current one even when archived), in the stable order. */
export const switchableProjects = <T extends Ordered & Searched & Pick<ProjectView, "archived">>(list: readonly T[], currentId: string, q: string): T[] =>
  inProjectOrder(list.filter((p) => (!p.archived || p.id === currentId) && matchesProject(p, q)));

/** Gives `ids` the sort_order slots they already hold, in the new order (as PUT /api/projects/order does);
 * the other projects keep theirs. Applying the old id order undoes it. */
export function applyProjectOrder<T extends Ordered>(list: readonly T[], ids: readonly string[]): T[] {
  const moved = new Set(ids);
  const slots = inProjectOrder(list.filter((p) => moved.has(p.id))).map((p) => p.sort_order ?? 0);
  if (slots.length !== ids.length) return [...list];
  const next = new Map(ids.map((id, i) => [id, slots[i]]));
  return inProjectOrder(list.map((p) => (next.has(p.id) ? { ...p, sort_order: next.get(p.id) } : p)));
}

/** The sidebar's three groups (已置顶 / 项目 / 普通会话, empty ones omitted) plus archived (folded), in the stable project order.
 * `sessionsOnly` (the 普通会话 filter) drops the projects that are not pinned; 已置顶 always stays complete. */
export function sidebarGroups(list: ProjectView[], q: string, sessionsOnly = false) {
  const kept = (p: ProjectView) => !sessionsOnly || isSession(p) || (p.pinned && !p.archived);
  const shown = inProjectOrder(list.filter((p) => kept(p) && matchesProject(p, q)));
  const live = shown.filter((p) => !p.archived);
  const groups: SidebarGroup[] = [
    { id: "pinned" as const, title: $t("已置顶"), items: live.filter((p) => p.pinned) },
    { id: "projects" as const, title: $t("项目"), items: live.filter((p) => !p.pinned && !isSession(p)) },
    { id: "sessions" as const, title: $t("普通会话"), items: live.filter((p) => !p.pinned && isSession(p)) },
  ].filter((g) => g.items.length > 0);
  return { shown, groups, archived: shown.filter((p) => p.archived) };
}

const byRecent = (a: Pick<ProjectView, "updated_at">, b: Pick<ProjectView, "updated_at">) =>
  Date.parse(b.updated_at ?? "") - Date.parse(a.updated_at ?? "") || 0;

/** Visited items first (most recent visit first); never-visited items follow, ordered by updated_at.
 * Only for picking a target (shortcuts, recent threads), never for ordering a project list. */
const byVisited =
  (visited: ReadonlyMap<string, number>) =>
  (a: Pick<ProjectView, "id" | "updated_at">, b: Pick<ProjectView, "id" | "updated_at">): number => {
    const va = visited.get(a.id);
    const vb = visited.get(b.id);
    if (va !== undefined && vb !== undefined) return vb - va || byRecent(a, b);
    if (va !== undefined) return -1;
    if (vb !== undefined) return 1;
    return byRecent(a, b);
  };

/** Picks the current or most recently visited non-session project for 资料库 / 定时任务 shortcuts. */
export function targetProjectId(
  projects: ProjectView[],
  currentPid: string,
  lastPage: string | null,
  visited: ReadonlyMap<string, number> = EMPTY_VISITED,
): string {
  const formal = projects.filter((p) => !isSession(p));
  const current = formal.find((p) => p.id === currentPid);
  if (current) return current.id;
  const lastMatch = lastPage ? /^\/projects\/([^/]+)/.exec(lastPage) : null;
  const last = lastMatch ? formal.find((p) => p.id === lastMatch[1] && !p.archived) : undefined;
  if (last) return last.id;
  const live = formal.filter((p) => !p.archived);
  const order = byVisited(visited);
  const sorted = (live.length ? live : formal).sort((a, b) => order(a, b) || Number(b.pinned) - Number(a.pinned));
  return sorted[0]?.id ?? "";
}

/** The thread was deleted (not listed) or archived. */
export const threadGone = (threads: Pick<ThreadView, "no" | "status">[], no: number) => !threads.some((t) => t.no === no && t.status !== "archived");

const liveThreads = (list: ThreadView[] | undefined) => (list ?? []).filter((t) => t.status !== "archived");

/**
 * Builds the sidebar's thread items (up to 10):
 * - When `q` is non-empty: searches cached `threads(pid)` only (no network requests, D4) with `filterThreads`.
 * - Otherwise: shows `recentThreads` enriched from cache (dropping deleted/archived ones), falling back on cold start to active cached threads.
 */
export function sidebarThreads(opts: {
  projects: ProjectView[] | undefined;
  q: string;
  recents: readonly RecentThread[];
  visited?: ReadonlyMap<string, number>;
  fallbackPid?: string;
  threadsOf: (pid: string) => ThreadView[] | undefined;
}): SidebarThreadItem[] {
  const { projects, q, recents, visited = EMPTY_VISITED, fallbackPid = "", threadsOf } = opts;
  const byId = projects ? new Map(projects.map((p) => [p.id, p])) : null;
  const validPid = (pid: string) => {
    if (!pid) return false;
    if (!byId) return true;
    const p = byId.get(pid);
    return Boolean(p && !p.archived && !isSession(p));
  };
  const nameOf = (pid: string) => byId?.get(pid)?.name ?? "";

  const orderedPids: string[] = [];
  const pushPid = (pid: string) => {
    if (validPid(pid) && !orderedPids.includes(pid)) orderedPids.push(pid);
  };
  pushPid(fallbackPid);
  if (projects) {
    for (const p of projects.filter((x) => !x.archived && !isSession(x)).sort(byVisited(visited))) pushPid(p.id);
  }
  for (const r of recents) pushPid(r.pid);

  if (q.trim()) return searchCachedThreads(orderedPids, q, recents, nameOf, threadsOf);
  return recentSidebarThreads(orderedPids, validPid, nameOf, recents, threadsOf);
}

function searchCachedThreads(
  pids: string[],
  q: string,
  recents: readonly RecentThread[],
  nameOf: (pid: string) => string,
  threadsOf: (pid: string) => ThreadView[] | undefined,
): SidebarThreadItem[] {
  const recentMap = new Map(recents.map((r) => [`${r.pid}:${r.no}`, r.at]));
  const hits: { item: SidebarThreadItem; visitAt: number; actAt: number }[] = [];
  for (const pid of pids) {
    const cached = threadsOf(pid);
    if (!cached?.length) continue;
    for (const t of filterThreads(liveThreads(cached), { ...NO_FILTER, q })) {
      hits.push({
        item: { pid, no: t.no, projectName: nameOf(pid), thread: t },
        visitAt: recentMap.get(`${pid}:${t.no}`) ?? 0,
        actAt: Date.parse(lastActivity(t)) || 0,
      });
    }
  }
  hits.sort((a, b) => b.visitAt - a.visitAt || b.actAt - a.actAt || b.item.no - a.item.no);
  return hits.slice(0, SIDEBAR_RECENT_THREADS).map((h) => h.item);
}

function recentSidebarThreads(
  pids: string[],
  validPid: (pid: string) => boolean,
  nameOf: (pid: string) => string,
  recents: readonly RecentThread[],
  threadsOf: (pid: string) => ThreadView[] | undefined,
): SidebarThreadItem[] {
  const out: SidebarThreadItem[] = [];
  for (const r of recents) {
    if (!validPid(r.pid)) continue;
    const cached = threadsOf(r.pid);
    if (cached && threadGone(cached, r.no)) continue;
    const thread = cached?.find((t) => t.no === r.no) ?? null;
    out.push({ pid: r.pid, no: r.no, projectName: nameOf(r.pid), thread });
    if (out.length >= SIDEBAR_RECENT_THREADS) return out;
  }
  if (out.length > 0) return out;
  for (const pid of pids) {
    const active = liveThreads(threadsOf(pid)).sort((a, b) => (Date.parse(lastActivity(b)) || 0) - (Date.parse(lastActivity(a)) || 0) || b.no - a.no);
    for (const t of active) {
      out.push({ pid, no: t.no, projectName: nameOf(pid), thread: t });
      if (out.length >= SIDEBAR_RECENT_THREADS) return out;
    }
  }
  return out;
}
