// The one place that keeps how each project's pages were left (projectUiState.ts), per user and project: one localStorage
// entry each, so two windows on different projects do not overwrite each other. The router records the page
// (`visit`, router.ts); components read and change the rest through useProjectUi.
import { useQueryClient } from "@tanstack/vue-query";
import { defineStore } from "pinia";
import { computed, onScopeDispose, shallowReactive, toValue, type MaybeRefOrGetter } from "vue";
import type { RouteLocationRaw } from "vue-router";
import { currentUserId, useMe } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import { homeOf, isSession } from "@/components/app/session/session";
import { useIsWide } from "@/lib/media";
import { readLocal, writeLocal } from "@/lib/persist";
import * as recentNav from "@/lib/recentNav";
import { changed, chatPlace, lastPlace, parseProjectUi, visitOf, type ProjectUi, type ProjectUiChange } from "./projectUiState";

/** The signed-in user's id; undefined while it is not known: changes then stay in this page and are never stored. */
type User = string | undefined;
const PREFIX = "at:project-ui:";
export const projectUiKey = (user: User, pid: string) => `${PREFIX}${user ?? ""}:${pid}`;

export const useProjectUiStore = defineStore("projectUi", () => {
  /** This page's entries, over what storage holds: with storage blocked they last as long as the page. */
  const entries = shallowReactive(new Map<string, ProjectUi>());

  /** Entries storage did not take (blocked, full): this page's copy is then the latest. */
  const unsaved = new Set<string>();

  const of = (user: User, pid: string): ProjectUi => entries.get(projectUiKey(user, pid)) ?? parseProjectUi(user ? readLocal(projectUiKey(user, pid)) : null);

  /** Storage gets the change on top of what it holds now, which another window may have written; this page keeps showing its own. */
  function update(user: User, pid: string, change: ProjectUiChange): void {
    const key = projectUiKey(user, pid);
    const own = of(user, pid);
    entries.set(key, changed(own, change));
    if (!user) return;
    const next = JSON.stringify(changed(unsaved.has(key) ? own : parseProjectUi(readLocal(key)), change));
    writeLocal(key, next);
    if (readLocal(key) === next) unsaved.delete(key);
    else unsaved.add(key);
  }

  /** What the user put away in another window is put away here; the rest of what that window keeps is its own. */
  function onStorage(e: StorageEvent) {
    if (!e.key?.startsWith(PREFIX)) return;
    const own = entries.get(e.key) ?? parseProjectUi(e.oldValue);
    entries.set(e.key, changed(own, { browserDismissed: parseProjectUi(e.newValue).browserDismissed }));
  }
  window.addEventListener("storage", onStorage);
  onScopeDispose(() => window.removeEventListener("storage", onStorage));

  function visit(user: User, path: string): void {
    const seen = visitOf(path);
    if (user && seen) update(user, seen.pid, seen.change);
  }

  /** The task is deleted, archived or cannot be read: do not come back to it. */
  function forgetThread(user: User, pid: string, no: number): void {
    if (of(user, pid).thread?.no === no) update(user, pid, { thread: null });
  }

  return { of, update, visit, forgetThread };
});

/** A project's entry for the signed-in user. */
export function useProjectUi(pid: MaybeRefOrGetter<string>) {
  const store = useProjectUiStore();
  const me = useMe();
  const user = computed<User>(() => me.data.value?.id);
  return {
    user,
    ui: computed(() => store.of(user.value, toValue(pid))),
    update: (change: ProjectUiChange) => store.update(user.value, toValue(pid), change),
  };
}

/** Where the links that just name a project (`project`) and its 统筹 tab (`chat`) go: back to where the user was. */
export function useProjectPlaces() {
  const store = useProjectUiStore();
  const qc = useQueryClient();
  const wide = useIsWide();
  const of = (pid: string) => store.of(currentUserId(qc), pid);
  return {
    project: (p: Pick<ProjectView, "id" | "kind">): RouteLocationRaw => (isSession(p) ? homeOf(p) : lastPlace(p.id, of(p.id), wide.value)),
    chat: (pid: string): RouteLocationRaw => chatPlace(pid, of(pid), wide.value),
  };
}

/** A deleted or archived task leaves 最近任务 and is not come back to. */
export function forgetThread(user: User, pid: string, no: number): void {
  recentNav.forgetThread(user, pid, no);
  useProjectUiStore().forgetThread(user, pid, no);
}
