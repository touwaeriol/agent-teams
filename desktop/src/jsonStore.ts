// A small JSON file in userData. Every read and write goes through `normalize`, so only clean
// values reach the app; an unreadable file reads as normalize(null).
import { app } from "electron";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

export function jsonStore<T>(name: string, normalize: (raw: unknown) => T) {
  const file = () => join(app.getPath("userData"), name);
  const load = (): T => {
    try {
      return normalize(JSON.parse(readFileSync(file(), "utf8")));
    } catch {
      return normalize(null);
    }
  };
  const save = (value: unknown): T => {
    const clean = normalize(value);
    try {
      writeFileSync(file(), JSON.stringify(clean));
    } catch {
      // The choice still holds for this run.
    }
    return clean;
  };
  return { load, save };
}
