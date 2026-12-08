// Turns the checked-out iOS project (committed as the global edition) into another edition before a
// build: the App target's Bundle ID and the home-screen name in Info.plist and every language's
// InfoPlist.strings. Run on a CI checkout (or locally, then `git checkout ios`); global changes nothing.
//   node scripts/apply-edition.mjs <edition>
import { readFileSync, readdirSync, writeFileSync } from "node:fs";
import { DEFAULT_EDITION, edition } from "./edition.mjs";

const app = new URL("../ios/App/", import.meta.url);
const base = edition(DEFAULT_EDITION);

/** project.pbxproj with every PRODUCT_BUNDLE_IDENTIFIER of the committed app set to `appId`. */
export function withBundleId(pbx, appId) {
  const from = `PRODUCT_BUNDLE_IDENTIFIER = ${base.appId};`;
  if (!pbx.includes(from)) throw new Error(`project.pbxproj: ${from} not found`);
  return pbx.replaceAll(from, `PRODUCT_BUNDLE_IDENTIFIER = ${appId};`);
}

const xmlEscape = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");

/** Info.plist with CFBundleDisplayName set to `name` (XML-escaped; UTF-8 text such as Chinese is kept as is). */
export function withPlistDisplayName(plist, name) {
  const re = /(<key>CFBundleDisplayName<\/key>\s*<string>)[^<]*(<\/string>)/;
  if (!re.test(plist)) throw new Error("Info.plist: CFBundleDisplayName not found");
  return plist.replace(re, (_, open, close) => `${open}${xmlEscape(name)}${close}`);
}

/** An InfoPlist.strings with CFBundleDisplayName set to `name` (added when the language has none). */
export function withStringsDisplayName(strings, name) {
  const line = `"CFBundleDisplayName" = ${JSON.stringify(name)};`;
  const re = /^"CFBundleDisplayName" = .*;$/m;
  if (re.test(strings)) return strings.replace(re, () => line);
  return `${strings.replace(/\n*$/, "\n")}${line}\n`;
}

function rewrite(url, fn) {
  writeFileSync(url, fn(readFileSync(url, "utf8")));
}

/** Applies `name`'s Bundle ID and display name to the iOS project under `root` (ios/App/). */
export function applyEdition(name, root = app) {
  const e = edition(name);
  if (e.name === DEFAULT_EDITION) return [];
  const files = [new URL("App.xcodeproj/project.pbxproj", root), new URL("App/Info.plist", root)];
  rewrite(files[0], (s) => withBundleId(s, e.appId));
  rewrite(files[1], (s) => withPlistDisplayName(s, e.displayName));
  const lprojs = readdirSync(new URL("App/", root)).filter((d) => d.endsWith(".lproj") && d !== "Base.lproj");
  for (const dir of lprojs) {
    const url = new URL(`App/${dir}/InfoPlist.strings`, root);
    rewrite(url, (s) => withStringsDisplayName(s, e.displayName));
    files.push(url);
  }
  return files;
}

if (import.meta.url === `file://${process.argv[1]}` || process.argv[1]?.endsWith("apply-edition.mjs")) {
  const name = process.argv[2];
  if (!name) throw new Error("usage: node scripts/apply-edition.mjs <edition>");
  const files = applyEdition(name);
  console.log(files.length ? `edition ${name}: rewrote ${files.length} files` : `edition ${name}: nothing to change`);
}
