// Sub-agent runs on a thread's panel (docs/v2/subagents.md §7), pure: status looks, counts,
// order, duration, the definition line and the result line of a card.
import type { InjectionKey } from "vue";
import { $t } from "@/i18n";
import type { components } from "@/api/schema";
import { elapsed } from "@/lib/live";
import { runtimeLabel } from "@/lib/runtimes";

export type AgentRun = components["schemas"]["AgentRunView"];
export type AgentRunDetail = components["schemas"]["AgentRunDetail"];
export type AgentRunStatus = AgentRun["status"];
export type AgentResult = NonNullable<AgentRunDetail["result"]>;

/** Where a status falls on the panel: running (holds a session), queued, or done (final). */
export type RunBucket = "running" | "queued" | "done";

interface Look {
  bucket: RunBucket;
  label: string;
  tone: string;
}

const LOOKS: Record<AgentRunStatus, Look> = {
  queued: { bucket: "queued", label: $t("排队中"), tone: "#8A877F" },
  starting: { bucket: "running", label: $t("启动中"), tone: "#2F6FDB" },
  running: { bucket: "running", label: $t("运行中"), tone: "#2F6FDB" },
  interrupted: { bucket: "running", label: $t("恢复中"), tone: "#B4530B" },
  completed: { bucket: "done", label: $t("已完成"), tone: "#2E7D4F" },
  failed: { bucket: "done", label: $t("失败"), tone: "#C0392B" },
  cancelled: { bucket: "done", label: $t("已取消"), tone: "#8A877F" },
  timed_out: { bucket: "done", label: $t("已超时"), tone: "#C0392B" },
};

export const runLook = (status: AgentRunStatus): Look => LOOKS[status];

/** Whether the run still can be cancelled (not final). */
export const runActive = (r: Pick<AgentRun, "status">) => LOOKS[r.status].bucket !== "done";

/** Whether a message can reach the run: still going, or completed (rework in the same context). */
export const runMessageable = (r: Pick<AgentRun, "status">) => runActive(r) || r.status === "completed";

const ERROR_KINDS: Record<string, string> = {
  agent_failed: $t("子代理报告失败"),
  node_lost: $t("节点掉线"),
  resume_failed: $t("会话恢复失败"),
  quota: $t("额度用完"),
  timeout: $t("运行超时"),
  cancelled_by_lead: $t("组长取消"),
  cancelled_by_user: $t("用户取消"),
  thread_ended: $t("讨论串已结束"),
};

/** Why a run ended, in words (an unknown kind from a newer server shows as it is). */
export const errorKindLabel = (kind: string) => ERROR_KINDS[kind] ?? kind;

/** Whether the run is busy right now (the dot spins). */
export const runBusy = (r: Pick<AgentRun, "status">) => r.status === "starting" || r.status === "running";

export type RunCounts = Record<RunBucket, number>;

export function runCounts(runs: Pick<AgentRun, "status">[]): RunCounts {
  const c: RunCounts = { running: 0, queued: 0, done: 0 };
  for (const r of runs) c[LOOKS[r.status].bucket]++;
  return c;
}

/** The one-line summary of the counts (运行中 2 · 排队 1 · 已完成 3), zero parts left out. */
export function countsLine(c: RunCounts): string {
  const parts = [
    c.running ? $t("运行中 {n}", { n: c.running }) : "",
    c.queued ? $t("排队 {n}", { n: c.queued }) : "",
    c.done ? $t("已结束 {n}", { n: c.done }) : "",
  ];
  return parts.filter(Boolean).join(" · ");
}

const BUCKET_ORDER: Record<RunBucket, number> = { running: 0, queued: 1, done: 2 };
const handleNo = (h: string) => Number(h.slice(1)) || 0;

/** Panel order: running, then queued, then finished; handle order (a2 before a10) inside each, the newest finished first. */
export function sortRuns<T extends Pick<AgentRun, "status" | "handle">>(runs: T[]): T[] {
  return runs.slice().sort((a, b) => {
    const ba = LOOKS[a.status].bucket;
    const bb = LOOKS[b.status].bucket;
    if (ba !== bb) return BUCKET_ORDER[ba] - BUCKET_ORDER[bb];
    const d = handleNo(a.handle) - handleNo(b.handle);
    return ba === "done" ? -d : d;
  });
}

/** How long the run has run: from its start to its end (or now); '' while it never started. */
export function runDuration(r: Pick<AgentRun, "started_at" | "finished_at">, now: number): string {
  if (!r.started_at) return "";
  return elapsed(r.started_at, r.finished_at ? Date.parse(r.finished_at) : now);
}

/** What the run is: definition · runtime · model (dev · Claude · claude-opus-5-5). */
export function defLine(r: Pick<AgentRun, "def_name" | "runtime" | "model">): string {
  return [r.def_name, r.runtime ? runtimeLabel(r.runtime) : "", r.model].filter(Boolean).join(" · ");
}

/** The card's result facts: short sha per repository, checks passed of total, merged. */
export interface ResultFacts {
  shas: string[];
  checks: string;
  checksOk: boolean;
}

export function resultFacts(res: AgentResult | null | undefined): ResultFacts | null {
  if (!res) return null;
  const shas = Object.entries(res.commits ?? {}).map(([repo, sha]) => `${repo.split("/").pop()} ${sha.slice(0, 7)}`);
  const checks = res.checks ?? [];
  const ok = checks.filter((c) => c.ok).length;
  return { shas, checks: checks.length ? $t("检查 {ok}/{n} 通过", { ok, n: checks.length }) : "", checksOk: ok === checks.length };
}

/** The live output stream of a run's session. */
export const sessionStreamPath = (sid: string) => `/api/sessions/${encodeURIComponent(sid)}/stream`;

/** Appends a stream delta to the shown output, keeping the last `max` characters. */
export function appendTail(text: string, delta: string, max = 20000): string {
  const next = text + delta;
  return next.length > max ? next.slice(next.length - max) : next;
}

/** Opens a run (by handle) in the thread's 子代理 view: provided by the thread, used by its chat's agent events. */
export const OPEN_AGENT: InjectionKey<(handle: string) => void> = Symbol("open-agent");
