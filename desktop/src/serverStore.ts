// The one saved server (userData/servers.json) and the client settings (userData/settings.json).
// normalizeState / normalizeSettings make sure only a bare http(s) origin ever reaches the window or
// the permission checks.
import { jsonStore } from "./jsonStore";
import { servers } from "./servers";

export interface ClientSettings {
  autoUpdate: boolean;
}

/** Stored settings made safe: automatic updates are on unless switched off. */
export const normalizeSettings = (raw: unknown): ClientSettings => ({ autoUpdate: (raw as Partial<ClientSettings> | null)?.autoUpdate !== false });

export const serverStore = jsonStore("servers.json", servers.normalizeState);
export const settingsStore = jsonStore("settings.json", normalizeSettings);
