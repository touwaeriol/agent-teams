// Builds www/ (Capacitor's webDir) from the compiled Vue SPA (`../../web/dist`) plus the shared
// connection/settings/offline pages (`../../clients/connect`). Both the SPA's `index.html` and the
// utility pages load `servers.js`, `build-info.js` and `host.js` (`window.agentTeamsHost`) before
// their own scripts.
import { cpSync, existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";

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

/** window.AgentTeamsBuild for host.js. */
export const buildInfo = (version) => `window.AgentTeamsBuild = ${JSON.stringify({ version })};\n`;

export function build(webDist = defaultWebDist) {
  if (!existsSync(new URL("index.html", webDist))) {
    throw new Error("web/dist/index.html is missing: build ../web before building mobile www/");
  }
  rmSync(out, { recursive: true, force: true });
  mkdirSync(out);
  cpSync(webDist, out, { recursive: true });
  cpSync(connectSrc, out, { recursive: true, filter: (p) => !/\.(d\.ts|md|html)$/.test(p) });
  cpSync(new URL("../host.js", import.meta.url), new URL("host.js", out));
  const { version } = JSON.parse(readFileSync(new URL("../package.json", import.meta.url), "utf8"));
  writeFileSync(new URL("build-info.js", out), buildInfo(version));

  const spaHtml = readFileSync(new URL("index.html", webDist), "utf8");
  writeFileSync(new URL("index.html", out), withSpaHost(spaHtml));

  for (const page of readdirSync(connectSrc).filter((f) => f.endsWith(".html"))) {
    const html = readFileSync(new URL(page, connectSrc), "utf8");
    const script = /<script src="([\w-]+-page\.js)"><\/script>/.exec(html)?.[1];
    if (!script) throw new Error(`${page}: no page script`);
    writeFileSync(new URL(page, out), withHost(html, script));
  }
}

if (import.meta.url === `file://${process.argv[1]}` || process.argv[1]?.endsWith("build-www.mjs")) build();
