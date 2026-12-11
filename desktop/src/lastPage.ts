// The site page to come back to (userData/last-page.json). Leaving the site for the shell's own pages
// (设置, 更换服务器) or closing the window saves it; going back to the same server, or the next start,
// opens it again, while another server starts at its home. Pure: lastPage.test.ts.
import { parseSiteOrigin } from "./config";
import { servers } from "./servers";

export interface LastPage {
  server: string | null;
  path: string | null;
}

/** A path on the site itself: "/projects/p1/threads/3?x#y", never "//host" or control characters. */
const isSitePath = (p: unknown): p is string => typeof p === "string" && p.startsWith("/") && !p.startsWith("//") && !/[\u0000-\u001f\u007f\\]/.test(p);

export function normalizeLastPage(raw: unknown): LastPage {
  const r = (raw as Partial<LastPage> | null) ?? {};
  const server = servers.normalizeState({ server: r.server }).server;
  return server && isSitePath(r.path) ? { server, path: r.path } : { server: null, path: null };
}

/** The path (with query and hash) of a page of the site at `uiOrigin`; null for any other page. */
export function sitePath(url: string, uiOrigin: string): string | null {
  const site = parseSiteOrigin(url);
  if (!site || site.origin !== uiOrigin) return null;
  const path = `${site.url.pathname}${site.url.search}${site.url.hash}`;
  return isSitePath(path) ? path : null;
}

/** Where the window opens on `server`: its saved page, else the site's home; null with no server. */
export function resumeUrl(saved: LastPage, server: string | null, uiOrigin: string): string | null {
  if (!server) return null;
  return `${uiOrigin}${saved.server === server && saved.path ? saved.path : "/"}`;
}
