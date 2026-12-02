// agy's quota: `agy -p /usage --output-format json` (agy ≥ 1.1.11) answers from its quota API with no
// model call and no conversation; agy reads and refreshes its own login, the caller never sees a token.
// Two shapes are known: a print-mode result whose `response` is TSV lines "group<TAB>bucket<TAB>NN%[<TAB>reset]"
// (agy 1.5.x, e.g. "Gemini Models\tWeekly Limit Remaining\t97%"), and a command result
// {command: {name: "usage", data: {groups: [{name, buckets: [{id, window ("5h" | "weekly"), remaining_fraction, reset_time}]}]}}}.
import { execFile } from "node:child_process";

/** One quota bucket of a model group: the share still available (0..1) and when it refills. */
export interface AgyQuotaBucket {
  /** five_hour, weekly, or agy's own name when the length is not recognised. */
  window: string;
  remaining: number;
  resetsAt: string | null;
}

export interface AgyQuotaGroup {
  /** agy's group name, e.g. "Gemini Models", "Claude and GPT models". */
  name: string;
  buckets: AgyQuotaBucket[];
}

/** status: agy's result status (null: no JSON); error: agy's error text on ERROR. */
export interface AgyQuota {
  status: string | null;
  error?: string;
  groups: AgyQuotaGroup[];
}

/** Runs `agy -p /usage --output-format json` in cwd; resolves with whatever agy printed (never rejects). */
export function runUsage(command: string[], env: Record<string, string>, cwd: string, timeoutMs = 15_000, signal?: AbortSignal): Promise<string> {
  const [cmd, ...pre] = command;
  return new Promise((resolve) => {
    const child = execFile(cmd!, [...pre, "-p", "/usage", "--output-format", "json"], { env, cwd, timeout: timeoutMs, maxBuffer: 1024 * 1024, ...(signal ? { signal } : {}) }, (_err, stdout) => resolve(String(stdout ?? "")));
    child.stdin?.end();
  });
}

export async function readQuota(command: string[], env: Record<string, string>, cwd: string, timeoutMs?: number, signal?: AbortSignal): Promise<AgyQuota> {
  return parseQuota(await runUsage(command, env, cwd, timeoutMs, signal));
}

/** True when agy says its login does not work (as opposed to a network or quota API failure). */
export function quotaAuthFailed(q: AgyQuota): boolean {
  return q.status === "ERROR" && isAuthError(q.error ?? "");
}

export function parseQuota(stdout: string): AgyQuota {
  const obj = lastJson(stdout);
  if (!obj) return { status: null, groups: [] };
  const groups = commandGroups(obj) ?? tsvGroups(typeof obj.response === "string" ? obj.response : "");
  const status = typeof obj.status === "string" ? obj.status : groups.length ? "SUCCESS" : null;
  return { status, ...(typeof obj.error === "string" && obj.error ? { error: obj.error } : {}), groups };
}

/** The last line of stdout that is a JSON object (agy prints one; anything before it is ignored). */
function lastJson(stdout: string): Record<string, unknown> | null {
  for (const line of stdout.trim().split("\n").reverse()) {
    try {
      const v: unknown = JSON.parse(line);
      if (v && typeof v === "object" && !Array.isArray(v)) return v as Record<string, unknown>;
    } catch { /* not this line */ }
  }
  try {
    const v: unknown = JSON.parse(stdout);
    return v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : null;
  } catch {
    return null;
  }
}

type Raw = Record<string, unknown>;

function commandGroups(obj: Raw): AgyQuotaGroup[] | null {
  const data = (obj.command as Raw | undefined)?.data as Raw | undefined;
  if (!Array.isArray(data?.groups)) return null;
  return (data.groups as Raw[]).flatMap((g) => {
    const name = typeof g?.name === "string" ? g.name.trim() : "";
    const buckets = (Array.isArray(g?.buckets) ? (g.buckets as Raw[]) : []).flatMap((b): AgyQuotaBucket[] => {
      const remaining = fraction(b?.remaining_fraction);
      if (remaining === null) return [];
      return [{ window: windowOf(`${str(b.window)} ${str(b.id)}`), remaining, resetsAt: iso(b.reset_time) }];
    });
    return name && buckets.length ? [{ name, buckets }] : [];
  });
}

/** "group<TAB>bucket<TAB>NN%[<TAB>reset]" lines; NN is what remains. */
function tsvGroups(text: string): AgyQuotaGroup[] {
  const out: AgyQuotaGroup[] = [];
  for (const line of text.split("\n")) {
    const [group, bucket, pct, reset] = line.split("\t").map((s) => s.trim());
    const m = /^(\d+(?:\.\d+)?)\s*%$/.exec(pct ?? "");
    if (!group || !bucket || !m) continue;
    const b = { window: windowOf(bucket), remaining: Math.min(1, Number(m[1]) / 100), resetsAt: iso(reset) };
    const g = out.find((x) => x.name === group);
    if (g) g.buckets.push(b);
    else out.push({ name: group, buckets: [b] });
  }
  return out;
}

/** five_hour / weekly from agy's bucket id, window or title ("gemini-weekly", "Weekly Limit Remaining", "5-hour"). */
export function windowOf(s: string): string {
  if (/week|7[\s_-]?d/i.test(s)) return "weekly";
  if (/(5|five)[\s_-]*h/i.test(s)) return "five_hour";
  return s.trim().slice(0, 40);
}

function fraction(v: unknown): number | null {
  return typeof v === "number" && Number.isFinite(v) ? Math.min(1, Math.max(0, v)) : null;
}

/** ISO time, null when absent; agy gives 1970-01-01 for a bucket not used yet (no reset pending). */
function iso(v: unknown): string | null {
  if (typeof v !== "string" || !v) return null;
  const t = Date.parse(v);
  return Number.isNaN(t) || t <= 86_400_000 ? null : new Date(t).toISOString();
}

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

/** agy's wording for a missing or failed login ("authentication failed or timed out", "authentication required"). */
export function isAuthError(text: string): boolean {
  return /auth(entication)? (required|failed)|not logged in|unauthenticated/i.test(text);
}
