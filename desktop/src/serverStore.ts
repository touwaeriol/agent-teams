// The one saved server (userData/servers.json), the client settings (userData/settings.json) and
// the site page to come back to (userData/last-page.json, lastPage.ts).
// normalizeState / normalizeSettings make sure only a bare http(s) origin ever reaches the window or
// the permission checks.
import { jsonStore } from "./jsonStore";
import { normalizeLastPage } from "./lastPage";
import { servers } from "./servers";

export interface ClientSettings {
  autoUpdate: boolean;
}

/** Stored settings made safe: automatic updates are on unless switched off. */
export const normalizeSettings = (raw: unknown): ClientSettings => ({ autoUpdate: (raw as Partial<ClientSettings> | null)?.autoUpdate !== false });

export interface StoredAuth {
  server: string | null;
  /** Sealed base64 (`enc:<b64>`) when safeStorage is available, or `plain:<token>` fallback. */
  sealedToken: string | null;
  ticket: string | null;
}

export const normalizeAuth = (raw: unknown): StoredAuth => {
  const r = (raw as Partial<StoredAuth> | null) ?? {};
  const server = servers.normalizeState({ server: r.server }).server;
  const sealedToken = typeof r.sealedToken === "string" && r.sealedToken ? r.sealedToken : null;
  const ticket = typeof r.ticket === "string" && r.ticket ? r.ticket : null;
  return server && sealedToken ? { server, sealedToken, ticket } : { server: null, sealedToken: null, ticket: null };
};

export const serverStore = jsonStore("servers.json", servers.normalizeState);
export const settingsStore = jsonStore("settings.json", normalizeSettings);
export const authStore = jsonStore("auth.json", normalizeAuth);
export const lastPageStore = jsonStore("last-page.json", normalizeLastPage);
