// Copies the shells' shared local pages (../clients/connect: server picker, offline page and their
// scripts) into dist/connect/, and the compiled Vue SPA (../web/dist) into dist/web/.
import { cpSync, existsSync, rmSync } from "node:fs";

cpSync(new URL("../../clients/connect/", import.meta.url), new URL("../dist/connect/", import.meta.url), {
  recursive: true,
  filter: (src) => !/\.(d\.ts|test\.[cm]?[jt]s|md)$/.test(src),
});

const webDist = new URL("../../web/dist/", import.meta.url);
if (!existsSync(new URL("index.html", webDist))) {
  throw new Error("web/dist/index.html is missing: build ../web before packaging desktop");
}
const outWeb = new URL("../dist/web/", import.meta.url);
rmSync(outWeb, { recursive: true, force: true });
cpSync(webDist, outWeb, { recursive: true });
