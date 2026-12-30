// Runtime configuration for bundled client shells (Desktop Electron `app://bundle` and Mobile
// Capacitor `capacitor://localhost` / `https://localhost`).
//
// In a regular web browser `window.agentTeamsHost` is absent: `isNativeClient()` is false,
// `apiOrigin()` is `""` (same-origin relative URLs), and cookies + CSRF work as usual.
// Inside a bundled client shell `initClientRuntime()` loads the saved server origin, Bearer
// session token and short-lived media ticket from `window.agentTeamsHost` before Vue mounts.

export interface ClientAuth {
  token: string | null;
  ticket?: string | null;
}

export interface ClientHostState {
  server: string | null;
  token?: string | null;
  ticket?: string | null;
}

export interface RuntimeHost {
  getState(): Promise<ClientHostState>;
  setAuth?(auth: ClientAuth): Promise<void> | void;
  showConnect(): void;
  showSettings?(): void;
  openExternal?(url: string): void;
}

export interface RuntimeWindow {
  agentTeamsHost?: RuntimeHost;
  localStorage?: Pick<Storage, "getItem" | "setItem" | "removeItem">;
}

const AUTH_STORAGE_KEY = "agentTeams.auth";

let nativeMode = false;
let serverOrigin = "";
let sessionTok = "";
let mediaTok = "";
let activeHost: RuntimeHost | null = null;
let fallbackStorage: RuntimeWindow["localStorage"] | undefined;

function readFallbackAuth(storage: RuntimeWindow["localStorage"], server: string): ClientAuth {
  if (!storage) return { token: null, ticket: null };
  try {
    const raw = JSON.parse(storage.getItem(AUTH_STORAGE_KEY) || "null") as { server?: string; token?: string; ticket?: string } | null;
    if (!raw || raw.server !== server) return { token: null, ticket: null };
    return { token: typeof raw.token === "string" ? raw.token : null, ticket: typeof raw.ticket === "string" ? raw.ticket : null };
  } catch {
    return { token: null, ticket: null };
  }
}

function writeFallbackAuth(storage: RuntimeWindow["localStorage"], server: string, auth: ClientAuth): void {
  if (!storage) return;
  try {
    if (!auth.token) storage.removeItem(AUTH_STORAGE_KEY);
    else storage.setItem(AUTH_STORAGE_KEY, JSON.stringify({ server, token: auth.token, ticket: auth.ticket ?? "" }));
  } catch {
    // In-memory state still holds for this run.
  }
}

/**
 * Loads the saved server and Bearer credentials when running inside a bundled desktop/mobile shell.
 * Returns `false` when no server is configured yet (after asking the shell to open the server picker).
 */
export async function initClientRuntime(win: RuntimeWindow = typeof window !== "undefined" ? (window as unknown as RuntimeWindow) : {}): Promise<boolean> {
  const host = win.agentTeamsHost;
  if (!host) {
    nativeMode = false;
    serverOrigin = "";
    sessionTok = "";
    mediaTok = "";
    activeHost = null;
    fallbackStorage = undefined;
    return true;
  }
  nativeMode = true;
  activeHost = host;
  fallbackStorage = win.localStorage;
  const state = await host.getState();
  const origin = typeof state?.server === "string" ? state.server.trim().replace(/\/+$/, "") : "";
  if (!origin) {
    host.showConnect();
    return false;
  }
  serverOrigin = origin;
  const fallback = readFallbackAuth(fallbackStorage, origin);
  sessionTok = typeof state.token === "string" ? state.token : (fallback.token ?? "");
  mediaTok = typeof state.ticket === "string" ? state.ticket : (fallback.ticket ?? "");
  return true;
}

export const isNativeClient = (): boolean => nativeMode;
export const apiOrigin = (): string => serverOrigin;
export const bearerToken = (): string => sessionTok;
export const mediaTicket = (): string => mediaTok;

/** Resolves a server-relative path (`/api/…`, `/office/…`, `/files/…`) against the active server origin. */
export function apiUrl(path: string): string {
  if (!serverOrigin || !path || /^[a-z][a-z0-9+.-]*:/i.test(path) || path.startsWith("//")) return path;
  return `${serverOrigin}${path.startsWith("/") ? "" : "/"}${path}`;
}

/** The WebSocket address of a server path, on the client's server or this site. */
export function socketUrl(path: string, loc?: { protocol: string; host: string }): string {
  const target = !loc && serverOrigin ? new URL(serverOrigin) : (loc ?? location);
  return `${target.protocol === "https:" ? "wss:" : "ws:"}//${target.host}${path}`;
}

/** Who opens a WebSocket, as a subprotocol (it takes no headers): the client's session, else this site's CSRF token beside its cookie. */
export const socketAuth = (csrf: string): string => (nativeMode && sessionTok ? `bearer.${sessionTok}` : `csrf.${csrf}`);

/** Resolves a GET media/download URL and attaches `?ticket=` when running in Bearer mode. */
export function mediaUrl(path: string): string {
  const base = apiUrl(path);
  if (!nativeMode || !mediaTok || !base) return base;
  const sep = base.includes("?") ? "&" : "?";
  return `${base}${sep}ticket=${encodeURIComponent(mediaTok)}`;
}

export function setClientSession(token: string | null, ticket?: string | null): void {
  sessionTok = token ?? "";
  mediaTok = token ? (ticket ?? mediaTok) : "";
  if (activeHost?.setAuth) void activeHost.setAuth({ token: sessionTok || null, ticket: mediaTok || null });
  if (serverOrigin) writeFallbackAuth(fallbackStorage, serverOrigin, { token: sessionTok || null, ticket: mediaTok || null });
}

export function setMediaTicket(ticket: string): void {
  if (!ticket || ticket === mediaTok) return;
  mediaTok = ticket;
  if (sessionTok) {
    if (activeHost?.setAuth) void activeHost.setAuth({ token: sessionTok, ticket: mediaTok });
    if (serverOrigin) writeFallbackAuth(fallbackStorage, serverOrigin, { token: sessionTok, ticket: mediaTok });
  }
}

export function clearClientSession(): void {
  if (!nativeMode) return;
  setClientSession(null, null);
}

/** Test-only helper to configure or reset client runtime state synchronously. */
export function configureRuntimeForTests(opts?: { native?: boolean; origin?: string; token?: string; ticket?: string; host?: RuntimeHost | null }): void {
  nativeMode = opts?.native ?? false;
  serverOrigin = (opts?.origin ?? "").replace(/\/+$/, "");
  sessionTok = opts?.token ?? "";
  mediaTok = opts?.ticket ?? "";
  activeHost = opts?.host ?? null;
  fallbackStorage = undefined;
}
