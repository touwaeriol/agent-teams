// Copies the shells' shared local pages (../clients/connect: server picker, offline page and their
// scripts) into dist/connect/, next to the compiled main process.
import { cpSync } from "node:fs";

cpSync(new URL("../../clients/connect/", import.meta.url), new URL("../dist/connect/", import.meta.url), {
  recursive: true,
  filter: (src) => !/\.(d\.ts|test\.[cm]?[jt]s|md)$/.test(src),
});
