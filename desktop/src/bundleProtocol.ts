// Local `app://bundle` protocol that serves the compiled Vue SPA (`dist/web/`) inside the desktop
// Electron shell without navigating to an external website.
import { existsSync, statSync } from "node:fs";
import { extname, posix, resolve, sep } from "node:path";

export const BUNDLE_SCHEME = "app";
export const BUNDLE_HOST = "bundle";
export const BUNDLE_ORIGIN = `${BUNDLE_SCHEME}://${BUNDLE_HOST}`;

/**
 * Maps an `app://bundle/<path>` request URL to a file inside `webRoot`:
 *   - exact asset file when present (`/assets/index-xyz.js`, `/favicon.svg`)
 *   - `index.html` fallback for extensionless SPA routes (`/`, `/login`, `/projects/p1/threads/2`)
 *   - `null` (404) for missing static assets (`/assets/nope.js`) or invalid paths (`..`, backslashes)
 */
export function resolveBundleFile(rawUrl: string, webRoot: string): string | null {
  if (/(?:^|\/)(?:\.\.|%2e%2e)(?:\/|$|\?|#)/i.test(rawUrl)) return null;
  let parsed: URL;
  try {
    parsed = new URL(rawUrl);
  } catch {
    return null;
  }
  if (parsed.protocol !== `${BUNDLE_SCHEME}:` || parsed.host !== BUNDLE_HOST) return null;
  let decoded: string;
  try {
    decoded = decodeURIComponent(parsed.pathname || "/");
  } catch {
    return null;
  }
  if (decoded.includes("\0") || decoded.includes("\\") || decoded.split("/").includes("..")) return null;
  const clean = posix.normalize("/" + decoded);

  const root = resolve(webRoot);
  const candidate = resolve(root, "." + clean);
  if (candidate !== root && !candidate.startsWith(root + sep)) return null;

  if (existsSync(candidate) && statSync(candidate).isFile()) return candidate;
  const lastSegment = clean.slice(clean.lastIndexOf("/") + 1);
  if (!extname(lastSegment)) {
    const index = resolve(root, "index.html");
    return existsSync(index) ? index : null;
  }
  return null;
}

/** Turns a local `app://bundle/<path>?<query>#<hash>` URL into the shareable server URL when connected. */
export function toPublicUrl(rawUrl: string, serverOrigin: string | null): string {
  if (!serverOrigin) return rawUrl;
  try {
    const u = new URL(rawUrl);
    if (u.protocol === `${BUNDLE_SCHEME}:` && u.host === BUNDLE_HOST) {
      return `${serverOrigin.replace(/\/+$/, "")}${u.pathname}${u.search}${u.hash}`;
    }
  } catch {
    // keep as-is
  }
  return rawUrl;
}
