// Antigravity CLI (agy) detection, each step a separate function (thread #41); the CLI detection
// framework (RuntimeMonitor) runs them through AntigravityAdapter.detect in sessions/registry.ts.
// detectInstalled finds the binary, detectVersion runs `agy --version` (offline, no login), detectLogin reads env names and token-file metadata.
// A token file is confirmed with `agy -p /usage --output-format json` (no model call, ~1.4 s with
// agy 1.5.19). Without any login that command waits 60 s for an OAuth code, so it only runs when a
// token file is there.
import { execFile } from "node:child_process";
import { accessSync, constants, existsSync, mkdirSync, readdirSync, readFileSync, statSync, unlinkSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { delimiter, dirname, join } from "node:path";
import type { AntigravityRuntime } from "../../protocol.js";
import type { ModelOption } from "../../protocol.js";
import type { Logger } from "../../util/log.js";
import { listModels as agyModels, parseModels as parseAgyModels, quotaAuthFailed, readQuota } from "../../agy-sdk/index.js";

export type AgyAuth = NonNullable<AntigravityRuntime["auth"]>;

/** Session-independent environment names agy reads (doc: Gemini API key, base URL, ADC / Vertex). */
export const AGY_PASS_ENV = ["GEMINI_API_KEY", "GOOGLE_GEMINI_BASE_URL", "AGY_ADC_AUTH", "GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION", "GOOGLE_CLOUD_QUOTA_PROJECT"];

/**
 * Files an OAuth login may leave under agy's HOME; the first is where agy 1.5.16+ keeps it (measured
 * after `agy acp --login`, file-based token storage). Any of these, non-empty, counts as logged in.
 */
export const AGY_TOKEN_FILES = [
  ".gemini/antigravity-cli/antigravity-oauth-token",
  ".gemini/antigravity-cli/oauth_creds.json",
  ".gemini/antigravity-cli/credentials.json",
  ".gemini/antigravity-cli/token.json",
  ".gemini/oauth_creds.json",
  ".config/antigravity/oauth_creds.json",
  ".config/antigravity/credentials.json",
  ".config/antigravity/token.json",
];

/**
 * The oldest agy the stream-json driver supports (official changelog): stream-json output 1.1.8,
 * --input-format stream-json 1.1.15, -p /usage with --output-format json 1.1.11, PreToolUse hooks
 * with auto_approve and the hook's toolCall.id/cwd by 1.5.4–1.5.7, --settings by 1.5.8; 1.5.13 stopped
 * reporting a retried success as status ERROR and 1.5.14 kills a cancelled hook's whole process group
 * (no hook left waiting after an interrupt). Measured end to end with 1.5.19.
 */
export const AGY_MIN_VERSION = "1.5.14";

/** Why this agy is too old for the daemon (node.runtimes error, prefixed "outdated:"), null when it is recent enough (or the version is not x.y.z). */
export function agyOutdated(version: string): string | null {
  const parse = (v: string) => /^(\d+)\.(\d+)\.(\d+)/.exec(v)?.slice(1).map(Number);
  const [have, min] = [parse(version), parse(AGY_MIN_VERSION)!];
  if (!have) return null;
  const i = have.findIndex((n, k) => n !== min[k]);
  if (i < 0 || have[i]! > min[i]!) return null;
  return `outdated: agy ${version} 版本过低（最低 ${AGY_MIN_VERSION}）：用节点的 agy HOME 运行 agy update（HOME=<agy-home> agy update），或重跑安装脚本，然后点重新检测`;
}

/**
 * The agy executable: an explicit path (AGENT_TEAMS_AGY_BIN), else `agy` on PATH, else where the
 * install script puts it (~/.local/bin/agy of the daemon user or of agy's own HOME). null: not installed.
 */
export function detectInstalled(o: { explicit?: string; path?: string; homes?: string[] } = {}): string | null {
  const candidates = [
    ...(o.explicit ? [o.explicit] : []),
    ...(o.path ?? process.env.PATH ?? "").split(delimiter).filter(Boolean).map((d) => join(d, "agy")),
    ...(o.homes ?? [homedir()]).map((h) => join(h, ".local", "bin", "agy")),
  ];
  return candidates.find(executable) ?? null;
}

function executable(p: string): boolean {
  try {
    accessSync(p, constants.X_OK);
    return statSync(p).isFile();
  } catch {
    return false;
  }
}

/** `agy --version` (5 s, offline): "1.5.14", or null when it does not answer with a version. */
export function detectVersion(command: string[], env: Record<string, string>, timeoutMs = 5000): Promise<string | null> {
  const [cmd, ...pre] = command;
  return new Promise((resolve) => {
    execFile(cmd!, [...pre, "--version"], { env, timeout: timeoutMs, maxBuffer: 64 * 1024 }, (err, stdout) => {
      if (err) return resolve(null);
      resolve(/\d+\.\d+(\.\d+)?([-+][0-9A-Za-z.-]+)?/.exec(String(stdout))?.[0] ?? null);
    });
  });
}

/**
 * The login kind without a network call: GEMINI_API_KEY (with modelProvider gemini, which the
 * daemon's settings add), AGY_ADC_AUTH, or a non-empty token file under agy's HOME. Only file
 * metadata is read, never a token. null: none of them (maybe still logged in through the keyring).
 */
export function detectLogin(home: string, env: Record<string, string | undefined>): AgyAuth | null {
  if (env.GEMINI_API_KEY) return "api_key";
  if (env.AGY_ADC_AUTH && env.AGY_ADC_AUTH !== "false" && env.AGY_ADC_AUTH !== "0") return "adc";
  return AGY_TOKEN_FILES.some((f) => nonEmpty(join(home, f))) ? "oauth" : null;
}

function nonEmpty(p: string): boolean {
  try {
    const s = statSync(p);
    return s.isFile() && s.size > 0;
  } catch {
    return false;
  }
}

/**
 * Confirms an OAuth login with `agy -p /usage --output-format json`: agy answers from its quota
 * API without a model call or a conversation. "none" when agy says the login failed; null when it
 * cannot tell (timeout, no JSON): the token file stands.
 */
export async function probeUsage(command: string[], env: Record<string, string>, cwd: string, timeoutMs = 15_000): Promise<AgyAuth | null> {
  // Only a login error means logged out; any other failure (network, quota API) leaves the token file's word.
  const q = await readQuota(command, env, cwd, timeoutMs);
  return q.status === "SUCCESS" ? "oauth" : quotaAuthFailed(q) ? "none" : null;
}

/** agy's models (`agy models`) as session.opened options (agy has no separate effort: it is part of the id). */
export async function listModels(command: string[], env: Record<string, string>, timeoutMs = 15_000): Promise<ModelOption[]> {
  return (await agyModels(command, env, timeoutMs)).map(asOption);
}

export function parseModels(text: string): ModelOption[] {
  return parseAgyModels(text).map(asOption);
}

const asOption = (m: { id: string; name: string }): ModelOption => ({ ...m, efforts: [] });

export interface AgyProbeOptions {
  /** agy's HOME (the node-level agy home; logins and settings live there). */
  home: string;
  env: Record<string, string>;
  /** The resolved agy command (detectInstalled), null when not installed. */
  command: string[] | null;
  log: Logger;
  /** Confirm a token file with `agy -p /usage` (default true). */
  confirm?: boolean;
  /** Budget of the whole probe (RuntimeMonitor's probeTimeoutMs); default 5 s for the version plus 15 s for the usage check. */
  timeoutMs?: number;
}

/** hello.runtimes.antigravity: installed, version and login kind (reported even when not installed). */
export async function probeAntigravity(o: AgyProbeOptions): Promise<AntigravityRuntime> {
  if (!o.command) return { cli: "", auth: "none", installed: false };
  const start = Date.now();
  const cli = (await detectVersion(o.command, o.env, o.timeoutMs ? Math.min(5000, Math.max(1000, Math.floor(o.timeoutMs / 3))) : 5000)) ?? "";
  if (!cli) return { cli: "", auth: "none", installed: false };
  // Too old to drive: not schedulable (auth none in hello), and no login check that could hang.
  if (agyOutdated(cli)) return { cli, auth: "none", installed: true };
  let auth = detectLogin(o.home, o.env);
  const left = o.timeoutMs ? Math.max(1000, o.timeoutMs - (Date.now() - start)) : 15_000;
  if (auth === "oauth" && o.confirm !== false) {
    const seen = await probeUsage(o.command, o.env, scratchDir(o.home), left);
    if (seen === "none") o.log.warn("agy has a token file but its login does not work");
    auth = seen ?? auth;
  }
  return { cli, auth: auth ?? "none", installed: true };
}

/**
 * Every agy run writes ~/.gemini/antigravity-cli/log/cli-<time>.log; the 5-minute quota read would
 * pile them up, so cli-*.log files older than a day are removed. Never throws.
 */
export function pruneAgyLogs(home: string, now = Date.now(), maxAgeMs = 24 * 60 * 60_000): void {
  const dir = join(home, ".gemini", "antigravity-cli", "log");
  let names: string[];
  try {
    names = readdirSync(dir);
  } catch {
    return;
  }
  for (const n of names) {
    if (!/^cli-.*\.log$/.test(n)) continue;
    try {
      const p = join(dir, n);
      if (now - statSync(p).mtimeMs > maxAgeMs) unlinkSync(p);
    } catch { /* gone or not ours */ }
  }
}

export function scratchDir(home: string): string {
  const d = join(home, "probe");
  mkdirSync(d, { recursive: true, mode: 0o700 });
  return d;
}

/** agy's user settings file under its HOME (doc: ~/.gemini/antigravity-cli/settings.json). */
export function agySettingsFile(home: string): string {
  return join(home, ".gemini", "antigravity-cli", "settings.json");
}

/**
 * Pins the settings the daemon relies on, keeping whatever else an admin put there: every write
 * and command goes through a permission request (toolPermission request-review, agentMode not
 * auto), nothing outside the workspace, no surveys, the platform MCP tools pre-allowed, and
 * modelProvider gemini when an API key is used. Key names come from the docs (not yet verified
 * against a logged-in agy).
 */
export function writeAgySettings(home: string, env: Record<string, string | undefined>, log?: Logger): boolean {
  const file = agySettingsFile(home);
  let cur: Record<string, unknown> = {};
  try {
    if (existsSync(file)) cur = JSON.parse(readFileSync(file, "utf8")) as Record<string, unknown>;
    if (!cur || typeof cur !== "object" || Array.isArray(cur)) throw new Error("not a JSON object");
  } catch (err) {
    // Not ours to fix (comments, hand edits): left alone rather than replaced.
    log?.warn({ file, err: (err as Error).message }, "agy settings.json not rewritten: cannot parse it");
    return false;
  }
  const perms = (cur.permissions && typeof cur.permissions === "object" ? cur.permissions : {}) as Record<string, unknown>;
  const allow = Array.isArray(perms.allow) ? (perms.allow as unknown[]).filter((x) => typeof x === "string") as string[] : [];
  const next: Record<string, unknown> = {
    ...cur,
    agentMode: "",
    toolPermission: "request-review",
    allowNonWorkspaceAccess: false,
    showFeedbackSurvey: false,
    permissions: { ...perms, allow: allow.includes("mcp(platform/*)") ? allow : [...allow, "mcp(platform/*)"] },
    ...(env.GEMINI_API_KEY ? { modelProvider: "gemini" } : {}),
  };
  mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
  writeFileSync(file, JSON.stringify(next, null, 2) + "\n", { mode: 0o600 });
  return true;
}

/** The deny rules of agy's settings.json (a session's --settings repeats them: it replaces the list). */
export function agySettingsDeny(home: string): string[] {
  try {
    const s = JSON.parse(readFileSync(agySettingsFile(home), "utf8")) as { permissions?: { deny?: unknown } };
    const deny = s.permissions?.deny;
    return Array.isArray(deny) ? deny.filter((x): x is string => typeof x === "string") : [];
  } catch {
    return [];
  }
}
