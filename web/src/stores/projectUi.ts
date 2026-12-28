// The one place that keeps how each project's pages were left (projectUiState.ts), per user and project: one localStorage
// entry each, so two windows on different projects do not overwrite each other. The router records the page
// (`visit`, router.ts); components read and change the rest through useProjectUi.
import { useQueryClient } from "@tanstack/vue-query";
import { defineStore } from "pinia";
import { computed, shallowReactive, toValue, type MaybeRefOrGetter } from "vue";
import type { RouteLocationRaw } from "vue-router";
import { currentUserId, useMe } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import { homeOf, isSession } from "@/components/app/session/session";
import { useIsWide } from "@/lib/media";
import { readLocal, writeLocal } from "@/lib/persist";
import * as recentNav from "@/lib/recentNav";
import { chatPlace, lastPlace, parseProjectUi, visitOf, type ProjectUi } from "./projectUiState";

/** The signed-in user's id; undefined while it is not known: changes then stay in this page and are never stored. */
type User = string | undefined;
export const projectUiKey = (user: User, pid: string) => `at:project-ui:${user ?? ""}:${pid}`;

export const useProjectUiStore = defineStore("projectUi", () => {
  /** This page's entries, over what storage holds: with storage blocked they last as long as the page. */
  const entries = shallowReactive(new Map<string, ProjectUi>());

  const of = (user: User, pid: string): ProjectUi => entries.get(projectUiKey(user, pid)) ?? parseProjectUi(user ? readLocal(projectUiKey(user, pid)) : null);

  function update(user: User, pid: string, change: Partial<ProjectUi>): void {
    const key = projectUiKey(user, pid);
    const next = { ...of(user, pid), ...change };
    entries.set(key, next);
    if (user) writeLocal(key, JSON.stringify(next));
  }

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
    update: (change: Partial<ProjectUi>) => store.update(user.value, toValue(pid), change),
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
