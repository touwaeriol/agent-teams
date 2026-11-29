// The phone tab bar's pages (MobileTabBar.vue).
export const TAB_PAGES = ["/projects", "/inbox", "/me"] as const;

/** Whether `path` is one of the tab pages (the tab bar shows only there). */
export const isTabPage = (path: string) => (TAB_PAGES as readonly string[]).includes(path.replace(/\/+$/, "") || "/");
