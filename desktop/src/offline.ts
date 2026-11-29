// The shell's local pages (clients/connect, copied to dist/connect/).

export const CONNECT_PAGE = "connect/connect.html";
export const OFFLINE_PAGE = "connect/offline.html";
export const SETTINGS_PAGE = "connect/settings.html";

/**
 * Load failures worth the offline page: the main frame loading an http(s) page, except -3
 * (ERR_ABORTED, a navigation replaced by another). Never for the offline page itself, which
 * would otherwise reload itself forever if it failed.
 */
export const showsOfflinePage = (errorCode: number, isMainFrame: boolean, url: string) =>
  isMainFrame && errorCode !== -3 && errorCode !== 0 && /^https?:/i.test(url);

/** Whether `url` is one of the shell's own pages under `pagesDir` (a file:// URL ending in /). */
export function isLocalPage(url: string | undefined, pagesDir: string): boolean {
  if (!url?.startsWith(pagesDir)) return false;
  return !url.slice(pagesDir.length).split(/[?#]/, 1)[0]!.includes("..");
}
