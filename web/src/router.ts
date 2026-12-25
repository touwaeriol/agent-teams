// v2 routes (docs/v2/api.md §4). Auth: the `me` query decides between
// the login page and the app (guard below + App.vue).
import type { QueryClient } from "@tanstack/vue-query";
import { createRouter, createWebHistory, type RouteLocationNormalized, type RouteLocationRaw, type RouteRecordRaw, type RouteRecordRedirectOption, type RouterHistory } from "vue-router";
import { defineAsyncComponent } from "vue";
import { client, unwrap } from "@/api/client";
import { currentUserId, keys } from "@/api/queries";
import { rememberBoard } from "@/components/shell/lastBoard";
import { lastProject, nextLastProject } from "@/components/shell/lastProject";
import { $t } from "@/i18n";
import { PHONE, matches } from "@/lib/media";
import { mainScroll } from "@/lib/mainScroll";
import { rememberVisit } from "@/lib/recentNav";
import { isChunkLoadError, reloadTo } from "@/lib/staleChunk";
import { toast } from "@/lib/toast";
import type { UserView } from "@/api/views";

// 观察员 (#175): the page comes with the home page's work; until it is there its address says so.
const observer = Object.values(import.meta.glob("./design/home/ObserverPage.vue"))[0] ?? (() => import("@/design/demo/Unchanged.vue"));
// The project board (Main, with a thread or the settings over it): one component for all its addresses, so moving
// between them reuses the mounted board (vue-router keeps the instance when the matched component is the same).
const board = () => import("@/pages/ThreadRoute.vue");
// Chat pages (meta.chat): the phone tab bar steps aside for the message box (ShellFrame).
const chat = { chat: true };

export const projectRoutes: RouteRecordRaw[] = [
  // Phones start on 项目 (the tab bar's first page), larger screens on a new session.
  { path: "", redirect: () => (matches(PHONE) ? "/projects" : "/sessions/new") },
  { path: "/projects", component: () => import("@/pages/ProjectsIndex.vue") },
  { path: "/inbox", component: () => import("@/pages/Inbox.vue") },
  { path: "/me", component: () => import("@/pages/Me.vue") },
  { path: "/projects/new", component: () => import("@/pages/NewProject.vue") },
  { path: "/projects/:pid", component: board, meta: chat },
  { path: "/projects/:pid/overview", component: () => import("@/pages/Overview.vue") },
  { path: "/projects/:pid/observer", component: observer },
  { path: "/projects/:pid/threads/:no", component: board, meta: chat },
  { path: "/projects/:pid/threads/:no/full", component: () => import("@/pages/ThreadPage.vue"), meta: chat },
  { path: "/projects/:pid/threads/:no/:tab", component: board, meta: chat },
  { path: "/projects/:pid/deliverables", component: () => import("@/pages/Deliverables.vue") },
  // Full-screen pages inside the shell (meta.full: no sidebar, rail or tab bar; the back button leaves): the project stream
  // and the cache it keeps stay up while they are open.
  { path: "/projects/:pid/deliverables/:id", component: () => import("@/pages/DesignViewer.vue"), meta: { full: true } },
  { path: "/projects/:pid/office", component: () => import("@/pages/Office.vue") },
  { path: "/projects/:pid/files", component: () => import("@/pages/ProjectFiles.vue") },
  { path: "/projects/:pid/shared-files", redirect: (to) => `/projects/${String(to.params.pid)}/files` },
  { path: "/projects/:pid/settings", component: board, meta: chat },
  { path: "/projects/:pid/settings/:section", component: board, meta: chat },
  { path: "/sessions/new", component: () => import("@/pages/NewSession.vue"), meta: chat },
  { path: "/sessions/:pid", component: () => import("@/pages/SessionPage.vue"), meta: chat },
];

export const settingsRoutes: RouteRecordRaw[] = [
  { path: "/settings", redirect: "/settings/team" },
  { path: "/settings/team", component: () => import("@/pages/settings/Team.vue") },
  { path: "/settings/capabilities", component: () => import("@/pages/settings/Capabilities.vue") },
  { path: "/settings/workflows", component: () => import("@/pages/settings/Workflows.vue") },
  { path: "/settings/nodes", component: () => import("@/pages/settings/Nodes.vue") },
  { path: "/settings/git", component: () => import("@/pages/settings/GitRepos.vue") },
  { path: "/settings/servers", component: () => import("@/pages/settings/Servers.vue") },
  { path: "/settings/storage", component: () => import("@/pages/settings/SharedFolder.vue") },
  { path: "/settings/memory", component: () => import("@/pages/settings/Memory.vue") },
  { path: "/settings/appearance", component: () => import("@/pages/settings/Appearance.vue") },
  { path: "/settings/notifications", component: () => import("@/pages/settings/Notifications.vue") },
];

/** 设置 → 管理 (/admin/*), in the settings shell. Admin-only: the guard shows non-admins the 404 page instead. */
export const adminRoutes: RouteRecordRaw[] = [
  // Not a plain `redirect`: those resolve before the guard, so a non-admin's 404 would show /admin/users.
  { path: "", component: () => import("@/pages/admin/Users.vue"), beforeEnter: (to) => ({ path: "/admin/users", query: to.query, hash: to.hash, replace: true }) },
  { path: "users", component: () => import("@/pages/admin/Users.vue") },
  { path: "platform", component: () => import("@/pages/admin/Platform.vue") },
  { path: "library", component: () => import("@/pages/admin/Library.vue") },
  { path: "feedback", component: () => import("@/pages/admin/Feedback.vue") },
  { path: "jobs", component: () => import("@/pages/admin/Jobs.vue") },
  { path: "github-app", component: () => import("@/pages/admin/GitHubApp.vue") },
  { path: "audit", component: () => import("@/pages/admin/Audit.vue") },
];

/** Addresses that moved under /admin; the query is kept (GitHub's App callback uses it). */
const moved = (path: string): RouteRecordRedirectOption => (to) => ({ path, query: to.query, hash: to.hash });

export const routes: RouteRecordRaw[] = [
  { path: "/login", component: () => import("@/pages/Login.vue"), meta: { public: true } },
  // Public documents: the server answers browsers with the app, which renders the Markdown it serves with ?raw=1.
  { path: "/node-docker.md", component: () => import("@/pages/PublicDoc.vue"), meta: { public: true } },
  // The shell's list column shows the project overview beside the rail; the page layer hands it in, so the shell does not import pages.
  { path: "/", component: () => import("@/components/shell/ProjectShellRoute.vue"), props: { overview: defineAsyncComponent(() => import("@/pages/main/OverviewPane.vue")) }, children: projectRoutes },
  { path: "/", component: () => import("@/components/shell/SettingsShellRoute.vue"), children: settingsRoutes },
  { path: "/admin", component: () => import("@/components/shell/AdminShellRoute.vue"), meta: { admin: true }, children: adminRoutes },
  { path: "/settings/admin", redirect: moved("/admin") },
  { path: "/setup/github", redirect: moved("/admin/github-app") },
  { path: "/:rest(.*)*", name: "not-found", component: () => import("@/pages/NotFound.vue") },
];

/** `from` of the login page, if it is a path on this site (not `//host` or `/\\host`, which browsers read as another site). */
export function safeFrom(from: unknown): string | null {
  if (typeof from !== "string" || !from.startsWith("/") || from.startsWith("//") || from.startsWith("/\\")) return null;
  // Browsers drop tabs and newlines from URLs, so "/\t/host" would become "//host".
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f]/.test(from)) return null;
  if (from === "/login" || from.startsWith("/login?") || from.startsWith("/login#")) return null;
  return from;
}

const decodeSegment = (s: string) => {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
};

type GuardTarget = Pick<RouteLocationNormalized, "path" | "meta" | "query"> & Partial<Pick<RouteLocationNormalized, "fullPath" | "hash">>;

/** Where a request for `to` goes given the signed-in user (null = signed out). Pure, tested. */
export function guard(to: GuardTarget, me: UserView | null): RouteLocationRaw | true {
  if (!me) return to.meta.public ? true : `/login?from=${encodeURIComponent(to.fullPath ?? to.path)}`;
  if (to.path === "/login") return safeFrom(to.query.from) ?? "/sessions/new";
  // Non-admins get the plain 404 page at the same address: no admin shell, no admin requests.
  if (to.meta.admin && me.role !== "admin") return { name: "not-found", params: { rest: to.path.slice(1).split("/").map(decodeSegment) }, query: to.query, hash: to.hash, replace: true };
  return true;
}

async function currentUser(qc: QueryClient): Promise<UserView | null> {
  try {
    return (await qc.fetchQuery({ queryKey: keys.me, queryFn: () => unwrap(client.GET("/api/me")), staleTime: 60_000, retry: false })) ?? null;
  } catch {
    return null;
  }
}

export function makeRouter(qc: QueryClient, history: RouterHistory = createWebHistory()) {
  const router = createRouter({ history, routes, scrollBehavior: mainScroll.behavior });
  router.beforeEach(mainScroll.remember);
  router.beforeEach(async (to) => guard(to, qc.getQueryData<UserView | null>(keys.me) ?? (await currentUser(qc))));
  router.afterEach((to, _from, failure) => {
    if (failure) return;
    lastProject.value = nextLastProject(lastProject.value, to.path);
    const userId = currentUserId(qc);
    rememberBoard(userId, to.path, to.query);
    rememberVisit(userId, to.path);
  });
  // A page opened before a deploy cannot load the new build's chunks: load the target as a new page instead of stopping
  // (once; if that page fails the same way, ask the user to refresh).
  router.onError((error, to) => {
    if (isChunkLoadError(error) && !reloadTo(to.fullPath)) toast.warning($t("页面版本已更新，请刷新"));
  });
  return router;
}
