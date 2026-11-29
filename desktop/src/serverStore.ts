// Reads and writes the chosen servers (userData/servers.json); every read and write goes through
// normalizeState, so only bare http(s) origins ever reach the window or the permission checks.
import { app } from "electron";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { servers, type ServerState } from "./servers";

const file = () => join(app.getPath("userData"), "servers.json");

export function loadServers(): ServerState {
  try {
    return servers.normalizeState(JSON.parse(readFileSync(file(), "utf8")));
  } catch {
    return { current: null, servers: [] };
  }
}

export function saveServers(state: unknown): ServerState {
  const clean = servers.normalizeState(state);
  try {
    writeFileSync(file(), JSON.stringify(clean));
  } catch {
    // The choice still holds for this run.
  }
  return clean;
}
