// Builds www/ (Capacitor's webDir) from the compiled Vue SPA (`../../web/dist`) plus the shared
// connection/settings/offline pages (`../../clients/connect`). Both the SPA's `index.html` and the
// utility pages load `servers.js`, `build-info.js` and `host.js` (`window.agentTeamsHost`) before
// their own scripts.
import { cpSync, existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { edition } from "./edition.mjs";

const connectSrc = new URL("../../clients/connect/", import.meta.url);
const defaultWebDist = new URL("../../web/dist/", import.meta.url);
const out = new URL("../www/", import.meta.url);
const HOST_SCRIPTS = ["build-info.js", "host.js"];
const SPA_HOST_SCRIPTS = ["/servers.js", "/build-info.js", "/host.js"];

/** Adds the host scripts a connect/settings/offline page does not load yet right before its own script. */
export function withHost(html, pageScript) {
  const tag = `<script src="${pageScript}"></script>`;
  if (!html.includes(tag)) throw new Error(`${pageScript} not found`);
  const missing = HOST_SCRIPTS.filter((s) => !html.includes(`<script src="${s}">`));
  return html.replace(tag, [...missing.map((s) => `<script src="${s}"></script>`), tag].join("\n    "));
}

/** Injects root-absolute host scripts into the Vue SPA's `index.html` before its module entry script. */
export function withSpaHost(html) {
  const tags = SPA_HOST_SCRIPTS.filter((s) => !html.includes(`<script src="${s}">`))
    .map((s) => `<script src="${s}"></script>`)
    .join("\n    ");
  if (!tags) return html;
  const mod = /<script\b[^>]*\btype=["']module["'][^>]*>/.exec(html);
  if (!mod) throw new Error("SPA index.html: module script not found");
  return html.replace(mod[0], `${tags}\n    ${mod[0]}`);
}

// The app never zooms, like a native app: WKWebView zooms in when an input under 16px gets focus and, with
// Capacitor's pinch disabled, can never zoom back out, so the page stays panned past the safe-area padding
// and the keyboard box (web/src/lib/visualViewport.ts) no longer matches the screen. Websites keep zoom.
const NO_ZOOM = "maximum-scale=1, user-scalable=no";

/** Locks the page's viewport meta at scale 1 (the app shell only). */
export function withAppViewport(html) {
  const meta = /(<meta name="viewport" content=")([^"]*)(")/.exec(html);
  if (!meta) throw new Error("viewport meta not found");
  if (meta[2].includes("maximum-scale")) return html;
  return html.replace(meta[0], `${meta[1]}${meta[2]}, ${NO_ZOOM}${meta[3]}`);
}

/** window.AgentTeamsBuild for host.js, the local pages (servers.js) and the SPA (web/src/lib/edition.ts). */
export const buildInfo = (version, { name, appId, privacyPage }) =>
  `window.AgentTeamsBuild = ${JSON.stringify({ version, edition: name, appId, privacyPage })};\n`;

// The edition's bundled privacy policy opens in place inside the app (the China edition links to it: a new window
// would go to Safari, which cannot open capacitor://), so it gets a way back.
const BACK_LINK = '<nav class="muted"><a href="#" onclick="history.back(); return false;">← Back · 返回</a></nav>';

/** Adds the back link at the top of a bundled privacy policy page. */
export function withBackLink(html) {
  if (!html.includes("<main>")) throw new Error("privacy page: <main> not found");
  return html.replace("<main>", `<main>\n${BACK_LINK}`);
}

export function build(webDist = defaultWebDist, ed = edition()) {
  if (!existsSync(new URL("index.html", webDist))) {
    throw new Error("web/dist/index.html is missing: build ../web before building mobile www/");
  }
  rmSync(out, { recursive: true, force: true });
  mkdirSync(out);
  cpSync(webDist, out, { recursive: true });
  cpSync(connectSrc, out, { recursive: true, filter: (p) => !/\.(d\.ts|md|html)$/.test(p) });
  cpSync(new URL("../host.js", import.meta.url), new URL("host.js", out));
  const { version } = JSON.parse(readFileSync(new URL("../package.json", import.meta.url), "utf8"));
  writeFileSync(new URL("build-info.js", out), buildInfo(version, ed));
  const privacy = new URL(ed.privacyPage, out);
  if (existsSync(privacy)) writeFileSync(privacy, withBackLink(readFileSync(privacy, "utf8")));

  const spaHtml = readFileSync(new URL("index.html", webDist), "utf8");
  writeFileSync(new URL("index.html", out), withAppViewport(withSpaHost(spaHtml)));

  for (const page of readdirSync(connectSrc).filter((f) => f.endsWith(".html"))) {
    const html = readFileSync(new URL(page, connectSrc), "utf8");
    const script = /<script src="([\w-]+-page\.js)"><\/script>/.exec(html)?.[1];
    if (!script) throw new Error(`${page}: no page script`);
    writeFileSync(new URL(page, out), withAppViewport(withHost(html, script)));
  }
}

if (import.meta.url === `file://${process.argv[1]}` || process.argv[1]?.endsWith("build-www.mjs")) build();
