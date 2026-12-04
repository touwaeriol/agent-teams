// Shell settings that do not depend on the chosen server. Pure: tested in config.test.ts.
import { servers } from "./servers";

/**
 * AGENT_TEAMS_URL (development only) opens that server instead of the saved one, e.g. the Vite dev
 * server. A packaged (signed) build ignores it, so that nothing that can set the environment can
 * point the app, and the permissions it grants its own site, at another origin.
 */
export function devServerOverride(env: Record<string, string | undefined>, packaged = false): string | null {
  const raw = packaged ? "" : env.AGENT_TEAMS_URL?.trim();
  if (!raw || !/^https?:\/\//i.test(raw)) return null;
  return servers.toOrigin(raw).origin ?? null;
}

/** `raw` as an http(s) URL, or null. */
export function parseHttpUrl(raw: string): URL | null {
  try {
    const url = new URL(raw);
    return url.protocol === "http:" || url.protocol === "https:" ? url : null;
  } catch {
    return null;
  }
}

/** `raw` as either an http(s) URL or a bundled `app://bundle` URL, with its normalized origin string. */
export function parseSiteOrigin(raw: string): { url: URL; origin: string } | null {
  try {
    const url = new URL(raw);
    if (url.protocol === "http:" || url.protocol === "https:") return { url, origin: url.origin };
    if (url.protocol === "app:" && url.host === "bundle") return { url, origin: "app://bundle" };
    return null;
  } catch {
    return null;
  }
}

/** The User-Agent the site sees: Electron's own plus `AgentTeamsDesktop/<version>`. */
export const desktopUserAgent = (base: string, version: string) => `${base} AgentTeamsDesktop/${version}`;

/** Whether this build can install updates itself: not an unsigned Mac build (macSigned is written into package.json by electron-builder). */
export function canInstallUpdates(platform: string, meta: { macSigned?: boolean }): boolean {
  return platform !== "darwin" || meta.macSigned === true;
}
