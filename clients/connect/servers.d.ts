// Types for servers.js (plain JS so that the shells' local pages can load it without a build step).
export interface ServerState {
  current: string | null;
  servers: string[];
}
export type OriginResult = { origin: string; insecure: boolean; error?: undefined } | { error: "empty" | "invalid" | "scheme"; origin?: undefined; insecure?: undefined };
export type HealthResult = { version: string; error?: undefined } | { error: "notAgentTeams"; status: number };

export const OFFICIAL: string;
export const MAX_SERVERS: number;
export function toOrigin(input: unknown): OriginResult;
export function checkHealth(status: number, body: string): HealthResult;
export function normalizeState(raw: unknown): ServerState;
export function remember(state: ServerState, origin: string): ServerState;
export function forget(state: ServerState, origin: string): ServerState;
