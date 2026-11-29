// Builds www/ (Capacitor's webDir) from the shared local pages in ../clients/connect: the server page
// becomes index.html, every page loads host.js (window.agentTeamsHost) and what it needs before its
// own script, and build-info.js records this build's version (shown on the settings page; new
// versions come from the app stores).
import { cpSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";

const src = new URL("../../clients/connect/", import.meta.url);
const out = new URL("../www/", import.meta.url);
const HOST_SCRIPTS = ["build-info.js", "host.js"];

/** Adds the host scripts the page does not load yet right before the page's own script. */
export function withHost(html, pageScript) {
  const tag = `<script src="${pageScript}"></script>`;
  if (!html.includes(tag)) throw new Error(`${pageScript} not found`);
  const missing = HOST_SCRIPTS.filter((s) => !html.includes(`<script src="${s}">`));
  return html.replace(tag, [...missing.map((s) => `<script src="${s}"></script>`), tag].join("\n    "));
}

/** window.AgentTeamsBuild for host.js. */
export const buildInfo = (version) => `window.AgentTeamsBuild = ${JSON.stringify({ version })};\n`;

export function build() {
  rmSync(out, { recursive: true, force: true });
  mkdirSync(out);
  cpSync(src, out, { recursive: true, filter: (p) => !/\.(d\.ts|md|html)$/.test(p) });
  cpSync(new URL("../host.js", import.meta.url), new URL("host.js", out));
  const { version } = JSON.parse(readFileSync(new URL("../package.json", import.meta.url), "utf8"));
  writeFileSync(new URL("build-info.js", out), buildInfo(version));
  for (const page of readdirSync(src).filter((f) => f.endsWith(".html"))) {
    const html = readFileSync(new URL(page, src), "utf8");
    const script = /<script src="([\w-]+-page\.js)"><\/script>/.exec(html)?.[1];
    if (!script) throw new Error(`${page}: no page script`);
    writeFileSync(new URL(page === "connect.html" ? "index.html" : page, out), withHost(html, script));
  }
}

if (import.meta.url === `file://${process.argv[1]}`) build();
