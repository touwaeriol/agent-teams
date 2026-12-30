import { proxyAuth } from "../git/exec.js";

/** Default auth/network variables passed from node.env into employee sessions (architecture.md §6.1). */
export const DEFAULT_PASS_ENV = [
  "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX",
  "AWS_*", "CLOUD_ML_REGION", "ANTHROPIC_VERTEX_PROJECT_ID", "GOOGLE_APPLICATION_CREDENTIALS",
  "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "GIT_HTTP_PROXY_AUTHMETHOD",
];
export const CODEX_PASS_ENV = ["OPENAI_API_KEY", "OPENAI_BASE_URL"];

export interface EnvInput {
  base: NodeJS.ProcessEnv;
  passList: string[];
  home: string;
  extra?: Record<string, string>;
  fixed?: Record<string, string>;
  pathPrefix?: string[];
}

/**
 * Builds a session environment item by item (the SDK env replaces, it does not merge).
 * AGENT_TEAMS_* (including the node token) is never passed, whatever the lists say.
 * A proxy URL with credentials also gets GIT_HTTP_PROXY_AUTHMETHOD=basic (proxyAuth), so the
 * employee's own git commands work through proxies that close the connection after a 407, like
 * the daemon's git jobs do (gitEnv); extra / fixed (spec.env) still win.
 */
export function buildEnv(input: EnvInput): Record<string, string> {
  const env: Record<string, string> = {
    PATH: [...(input.pathPrefix ?? []), input.base.PATH ?? "/usr/local/bin:/usr/bin:/bin"].join(":"),
    HOME: input.home,
    LANG: input.base.LANG ?? "C.UTF-8",
  };
  Object.assign(env, pickPassEnv(input.base, input.passList));
  Object.assign(env, proxyAuth(env));
  Object.assign(env, input.extra ?? {}, input.fixed ?? {});
  for (const k of Object.keys(env)) if (k.startsWith("AGENT_TEAMS_")) delete env[k];
  return env;
}

/**
 * env with 127.0.0.1 and localhost added to the proxy exceptions it already has, in either spelling:
 * the employee's programs must reach the daemon's own loopback addresses past a configured proxy.
 */
export function withoutLoopbackProxy(env: Record<string, string>): Record<string, string> {
  const names = ["NO_PROXY", "no_proxy"].filter((k) => env[k]);
  return { ...env, ...Object.fromEntries((names.length ? names : ["NO_PROXY"]).map((k) => [k, exceptLoopback(env[k] ?? "")])) };
}

function exceptLoopback(list: string): string {
  const has = list.split(/[\s,]+/);
  if (has.includes("*")) return list;
  return [list, ...["127.0.0.1", "localhost"].filter((h) => !has.includes(h))].filter(Boolean).join(",");
}

export function pickPassEnv(base: NodeJS.ProcessEnv, passList: string[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(base)) {
    if (v === undefined || k.startsWith("AGENT_TEAMS_")) continue;
    if (passList.some((p) => (p.endsWith("*") ? k.startsWith(p.slice(0, -1)) : k === p))) out[k] = v;
  }
  return out;
}

/**
 * gitIdentity names an employee's commits (employee HOMEs have no ~/.gitconfig, so a plain
 * `git commit` would fail with "Author identity unknown"). spec.env can override it.
 */
export function gitIdentity(employee: string): Record<string, string> {
  const email = `${employee.replace(/[^A-Za-z0-9._-]/g, "-")}@agent-teams.local`;
  return { GIT_AUTHOR_NAME: employee, GIT_AUTHOR_EMAIL: email, GIT_COMMITTER_NAME: employee, GIT_COMMITTER_EMAIL: email };
}
