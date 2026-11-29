// Builds www/ (Capacitor's webDir) from the shared local pages in ../clients/connect: the server
// picker becomes index.html, and both pages load host.js (window.agentTeamsHost) before their own script.
import { cpSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";

const src = new URL("../../clients/connect/", import.meta.url);
const out = new URL("../www/", import.meta.url);

/** Adds <script src="host.js"> right before the page's own script. */
export function withHost(html, pageScript) {
  const tag = `<script src="${pageScript}"></script>`;
  if (!html.includes(tag)) throw new Error(`${pageScript} not found`);
  return html.replace(tag, `<script src="host.js"></script>\n    ${tag}`);
}

export function build() {
  rmSync(out, { recursive: true, force: true });
  mkdirSync(out);
  cpSync(src, out, { recursive: true, filter: (p) => !/\.(d\.ts|md)$/.test(p) });
  cpSync(new URL("../host.js", import.meta.url), new URL("host.js", out));
  writeFileSync(new URL("index.html", out), withHost(readFileSync(new URL("connect.html", src), "utf8"), "connect-page.js"));
  rmSync(new URL("connect.html", out));
  writeFileSync(new URL("offline.html", out), withHost(readFileSync(new URL("offline.html", src), "utf8"), "offline-page.js"));
}

if (import.meta.url === `file://${process.argv[1]}`) build();
