#!/usr/bin/env node
// One version for the whole repository: VERSION is the source, every place below is derived from it.
//   node scripts/version.mjs set 2.2.0   write VERSION and sync every derived place
//   node scripts/version.mjs check       exit 1 when any place differs from VERSION
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const SEMVER = /^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$/;
const PACKAGES = ["web", "desktop", "mobile", "node", "protocol"];
const UA = "AgentTeamsApp/";
const DAEMON = /(export const DAEMON_VERSION = ")([^"]*)(")/;

/** A derived place: where it lives, how to read its version, how to rewrite it. Text in, text out. */
const json = (file, get, put) => ({
  file,
  read: (text) => get(JSON.parse(text)),
  write: (text, v) => `${JSON.stringify(put(JSON.parse(text), v), null, 2)}\n`,
});
const pkg = (dir) => json(`${dir}/package.json`, (p) => p.version, (p, v) => ({ ...p, version: v }));
// npm keeps the version twice in a lock file; both must agree.
const lock = (dir) => json(`${dir}/package-lock.json`, (l) => [...new Set([l.version, l.packages?.[""]?.version])].join(" / "),
  (l, v) => ({ ...l, version: v, packages: { ...l.packages, "": { ...l.packages[""], version: v } } }));

export const PLACES = [
  ...PACKAGES.flatMap((dir) => [pkg(dir), lock(dir)]),
  json("mobile/capacitor.config.json", (c) => c.appendUserAgent?.replace(UA, ""), (c, v) => ({ ...c, appendUserAgent: UA + v })),
  { file: "node/src/version.ts", read: (text) => text.match(DAEMON)?.[2], write: (text, v) => text.replace(DAEMON, `$1${v}$3`) },
];

export const readVersion = (root) => readFileSync(join(root, "VERSION"), "utf8").trim();

/** Places whose version differs from VERSION: [{ file, found }]. */
export function mismatches(root) {
  const want = readVersion(root);
  return PLACES.map(({ file, read }) => ({ file, found: read(readFileSync(join(root, file), "utf8")) })).filter((p) => p.found !== want);
}

export function setVersion(root, v) {
  if (!SEMVER.test(v)) throw new Error(`not a version: ${v}`);
  writeFileSync(join(root, "VERSION"), `${v}\n`);
  for (const { file, write } of PLACES) {
    const path = join(root, file);
    writeFileSync(path, write(readFileSync(path, "utf8"), v));
  }
}

function main([cmd, v], root) {
  if (cmd === "set" && v) {
    setVersion(root, v);
    return console.log(`version ${v}: VERSION and ${PLACES.length} derived places`);
  }
  if (cmd !== "check") {
    console.error("usage: node scripts/version.mjs set <x.y.z> | check");
    return (process.exitCode = 2);
  }
  const bad = mismatches(root);
  for (const { file, found } of bad) console.error(`${file}: ${found ?? "(no version)"} ≠ VERSION ${readVersion(root)}`);
  if (bad.length) return (process.exitCode = 1);
  console.log(`version ${readVersion(root)}: all ${PLACES.length} places agree`);
}

if (process.argv[1] === fileURLToPath(import.meta.url)) main(process.argv.slice(2), fileURLToPath(new URL("..", import.meta.url)));
