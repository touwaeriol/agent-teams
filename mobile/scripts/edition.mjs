// The app edition being built (AGENT_TEAMS_EDITION=global|cn, default global) and its row of
// ../editions.json: the iOS Bundle ID, display name and App Store provisioning profile name.
import { readFileSync } from "node:fs";

export const EDITIONS = JSON.parse(readFileSync(new URL("../editions.json", import.meta.url), "utf8"));
export const DEFAULT_EDITION = "global";

/** The edition's name and settings; an unknown name throws so a typo never ships the wrong app. */
export function edition(name = process.env.AGENT_TEAMS_EDITION || DEFAULT_EDITION) {
  const e = EDITIONS[name];
  if (!e) throw new Error(`unknown edition "${name}" (known: ${Object.keys(EDITIONS).join(", ")})`);
  return { name, ...e };
}

// `node scripts/edition.mjs <field> [edition]` prints one field (the iOS workflow reads iosProfile and appId).
if (import.meta.url === `file://${process.argv[1]}` || process.argv[1]?.endsWith("edition.mjs")) {
  const [field, name] = process.argv.slice(2);
  const value = edition(name)[field];
  if (typeof value !== "string") throw new Error(`usage: node scripts/edition.mjs <${Object.keys(edition()).join("|")}> [edition]`);
  console.log(value);
}
