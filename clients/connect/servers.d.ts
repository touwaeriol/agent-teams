// Types for servers.js (plain JS so that the shells' local pages can load it without a build step).
export interface ServerState {
  server: string | null;
}
export type OriginResult = { origin: string; insecure: boolean; error?: undefined } | { error: "empty" | "invalid" | "scheme"; origin?: undefined; insecure?: undefined };
export type HealthResult = { version: string; error?: undefined } | { error: "notAgentTeams"; status: number };

export interface EditionPages {
  official: string | null;
  lead: string;
  privacy: { href: string; target: string };
}

export const OFFICIAL: string;
export function edition(build: unknown): EditionPages;
export function toOrigin(input: unknown): OriginResult;
export function checkHealth(status: number, body: string): HealthResult;
export function normalizeState(raw: unknown): ServerState;
