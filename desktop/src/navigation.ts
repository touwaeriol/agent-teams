// Where a link goes: stays in the app (same origin as the loaded site), stays in the window as part
// of a sign-in or install flow (GitHub: the app install and App creation forms post back and forth
// with github.com and end on the site again), opens in the system browser (other http/https sites,
// mailto:) or nowhere (any other scheme). Pure.
import { BUNDLE_ORIGIN } from "./bundleProtocol";
import { parseHttpUrl, parseSiteOrigin } from "./config";

export type LinkTarget = "app" | "flow" | "browser" | "deny";

/** Origins whose pages a flow started on the site walks through inside the window (remote site mode). */
export const FLOW_ORIGINS: readonly string[] = ["https://github.com"];

export function isSameOrigin(url: string, appOrigin: string): boolean {
  const parsed = parseSiteOrigin(url);
  return parsed !== null && parsed.origin === appOrigin;
}

export function classifyLink(url: string, appOrigin: string): LinkTarget {
  if (/^mailto:/i.test(url)) return "browser";
  const site = parseSiteOrigin(url);
  if (site && site.origin === appOrigin) return "app";
  const parsed = parseHttpUrl(url);
  if (!parsed) return "deny";
  if (appOrigin === BUNDLE_ORIGIN) return "browser";
  return FLOW_ORIGINS.includes(parsed.origin) ? "flow" : "browser";
}

/** In-window navigation (will-navigate) is allowed for the site and for flow pages. */
export const staysInWindow = (target: LinkTarget) => target === "app" || target === "flow";

/** Explicit "open in browser" (e.g. context menu): any http(s) or mailto URL, including same-origin and flow pages. */
export const canOpenExternal = (url: string): boolean => classifyLink(url, "") !== "deny";
