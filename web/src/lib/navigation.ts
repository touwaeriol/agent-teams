// Phone and tablet navigation (#107 design §2, §3): which bar the shell shows for a window, the three tabs, and the
// page a back button returns to when there is no in-app history (a link opened cold, a reload). Pure: navigation.test.ts.
import type { PaneInfo } from "./layout";
import type { Platform } from "./platform";

export type Tab = "projects" | "inbox" | "me";

/** Each tab's first page. */
export const TAB_ROOT: Record<Tab, string> = { projects: "/projects", inbox: "/inbox", me: "/me" };

const under = (path: string, root: string) => path === root || path.startsWith(`${root}/`);

/** The tab a page belongs to: settings and admin are reached from 我的, sessions live in the project list. */
export function tabOf(path: string): Tab {
  if (under(path, "/inbox")) return "inbox";
  if (under(path, "/me") || under(path, "/settings") || under(path, "/admin")) return "me";
  return "projects";
}

export const isTabRoot = (path: string) => Object.values(TAB_ROOT).includes(path);

const PARENTS: [RegExp, (m: RegExpMatchArray) => string][] = [
  [/^\/projects\/new$/, () => "/projects"],
  [/^\/projects\/([^/]+)\/deliverables\/[^/]+$/, (m) => `/projects/${m[1]}/deliverables`],
  // A project's two first pages, 首页 and 统筹 (ProjectTabs); everything else in it is under 首页.
  [/^\/projects\/[^/]+(\/overview)?$/, () => "/projects"],
  [/^\/projects\/([^/]+)\/.+$/, (m) => `/projects/${m[1]}/overview`],
  [/^\/sessions\/.+$/, () => "/projects"],
  [/^\/(settings|admin)(\/.*)?$/, () => "/me"],
];

/** The page above `path` in its tab's stack; null on a tab's first page (and pages outside the tabs). */
export function parentOf(path: string): string | null {
  const p = path.length > 1 ? path.replace(/\/+$/, "") : path;
  for (const [re, to] of PARENTS) {
    const m = p.match(re);
    if (m) return to(m);
  }
  return null;
}

/**
 * What frames the content: `bar` is the navigation bar beside or under it (none: the desktop sidebar does that job),
 * `list` whether the shell's own column (project sidebar, settings list) is shown.
 * - two viewport segments (a hinge or fold): the list in one segment (left, or below), the page in the other, the tab
 *   bar under the list (ShellFrame places them, layout.foldBoxes);
 * - expanded: the desktop layout;
 * - a short phone or tablet window (landscape phone): one column; iOS keeps a short tab bar, Android uses a rail
 *   (Material 3). Desktop windows stay on the width rules, however low;
 * - medium: a navigation rail, then the list, then the page;
 * - otherwise (phones): the tab bar.
 */
export interface NavMode {
  bar: "tabs" | "rail" | "none";
  list: boolean;
}

export function navModeOf(p: PaneInfo, platform: Platform): NavMode {
  if (p.fold !== "none") return { bar: "tabs", list: true };
  if (p.pane === "expanded") return { bar: "none", list: true };
  if (p.short && platform !== "desktop") return { bar: platform === "android" ? "rail" : "tabs", list: false };
  if (p.pane === "medium") return { bar: "rail", list: true };
  return { bar: "tabs", list: false };
}
