// Sub-agent runs shared by the thread panel and the office: status looks, counts, order,
// live duration & timeout warning, timeline folding, and stitched transcript assembly.
import type { InjectionKey } from "vue";
import { $t } from "@/i18n";
import type { ActivityView, AgentRunDetailView, AgentRunUsage, AgentRunView, AgentTimelineItem } from "@/api/views";
import { elapsed } from "@/lib/live";
import { runtimeLabel } from "@/lib/runtimes";

export type AgentRun = AgentRunView;
export type AgentRunDetail = AgentRunDetailView;
export type AgentRunStatus = AgentRun["status"];
export type AgentResult = NonNullable<AgentRunDetail["result"]>;

/** Where a status falls: running (holds a session), queued, or done (final). */
export type RunBucket = "running" | "queued" | "done";

export interface RunStatusLook {
  bucket: RunBucket;
  label: string;
  tone: string;
  badgeClass: string;
}

const LOOKS: Record<AgentRunStatus, RunStatusLook> = {
  queued: { bucket: "queued", label: $t("排队中"), tone: "#8A877F", badgeClass: "bg-raised text-muted-foreground" },
  starting: { bucket: "running", label: $t("启动中"), tone: "#2F6FDB", badgeClass: "bg-[#2F6FDB]/12 text-[#2F6FDB] dark:text-[#7AA8FF]" },
  running: { bucket: "running", label: $t("运行中"), tone: "#2F6FDB", badgeClass: "bg-[#2F6FDB]/12 text-[#2F6FDB] dark:text-[#7AA8FF]" },
  interrupted: { bucket: "running", label: $t("恢复中"), tone: "#B4530B", badgeClass: "bg-[hsl(var(--warn)/0.14)] text-[hsl(var(--warn))]" },
  completed: { bucket: "done", label: $t("已完成"), tone: "#2E7D4F", badgeClass: "bg-[#2E7D4F]/12 text-[#2E7D4F] dark:text-[#5FD08A]" },
  failed: { bucket: "done", label: $t("失败"), tone: "#C0392B", badgeClass: "bg-destructive/12 text-destructive" },
  cancelled: { bucket: "done", label: $t("已取消"), tone: "#8A877F", badgeClass: "bg-raised text-muted-foreground" },
  timed_out: { bucket: "done", label: $t("已超时"), tone: "#C0392B", badgeClass: "bg-destructive/12 text-destructive" },
};

export const runLook = (status: AgentRunStatus): RunStatusLook => LOOKS[status];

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

/** Local or server-flagged timeout warning on an active run. */
export function isTimeoutWarn(r: Pick<AgentRun, "status" | "warned_at" | "timeout_at">, now: number): boolean {
  if (!runActive(r) || r.status === "queued") return false;
  if (r.warned_at) return true;
  if (!r.timeout_at) return false;
  const due = Date.parse(r.timeout_at);
  return Number.isFinite(due) && now >= due;
}

/** Remaining grace period text once timeout warning is active (server gives 1/4 of timeout_min as grace). */
export function timeoutGraceText(r: Pick<AgentRun, "timeout_at" | "timeout_min">, now: number): string {
  if (!r.timeout_at || !r.timeout_min) return $t("即将超时自动取消");
  const due = Date.parse(r.timeout_at);
  if (!Number.isFinite(due)) return $t("即将超时自动取消");
  const hardEnd = due + Math.max(1, Math.round(r.timeout_min / 4)) * 60_000;
  const leftMin = Math.max(1, Math.ceil((hardEnd - now) / 60_000));
  return hardEnd > now ? $t("{min} 分后自动取消", { min: leftMin }) : $t("即将超时自动取消");
}

export type RunCounts = Record<RunBucket, number>;

export function runCounts(runs: Pick<AgentRun, "status">[]): RunCounts {
  const c: RunCounts = { running: 0, queued: 0, done: 0 };
  for (const r of runs) c[LOOKS[r.status].bucket]++;
  return c;
}

/** The one-line summary of the counts (运行中 2 · 排队 1 · 已结束 3), zero parts left out. */
export function countsLine(c: RunCounts): string {
  const parts = [
    c.running ? $t("运行中 {n}", { n: c.running }) : "",
    c.queued ? $t("排队 {n}", { n: c.queued }) : "",
    c.done ? $t("已结束 {n}", { n: c.done }) : "",
  ];
  return parts.filter(Boolean).join(" · ");
}

const BUCKET_ORDER: Record<RunBucket, number> = { running: 0, queued: 1, done: 2 };
export const handleNo = (h: string) => Number(h.replace(/^\D+/, "")) || 0;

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

/** Running duration or queued waiting time. */
export function runTimeLabel(r: Pick<AgentRun, "status" | "created_at" | "started_at" | "finished_at">, now: number): string {
  const dur = runDuration(r, now);
  if (dur) return dur;
  if (r.status === "queued" && r.created_at) return $t("排队 {time}", { time: elapsed(r.created_at, now) });
  return "";
}

/** Formats duration in seconds (for stats avg_duration_s). */
export function formatDurationSeconds(seconds: number | null | undefined): string {
  if (!seconds || seconds <= 0) return "—";
  const s = Math.round(seconds);
  if (s < 60) return $t("{n} 秒", { n: s });
  const m = Math.floor(s / 60);
  const rem = s % 60;
  if (m < 60) return rem ? $t("{m} 分 {s} 秒", { m, s: rem }) : $t("{n} 分", { n: m });
  const h = Math.floor(m / 60);
  const rm = m % 60;
  return rm ? $t("{h} 小时 {m} 分", { h, m: rm }) : $t("{h} 小时", { h });
}

/** Formats HH:mm:ss from an ISO timestamp (or returns the string if already short). */
export function formatClockTime(iso: string | null | undefined): string {
  if (!iso) return "";
  if (/^\d{2}:\d{2}(:\d{2})?$/.test(iso)) return iso;
  const ms = Date.parse(iso);
  if (!Number.isFinite(ms)) return iso;
  const d = new Date(ms);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

/** Prompt cache hit rate percentage (0..100). */
export function cacheHitPercent(u: Partial<AgentRunUsage> | null | undefined): number {
  if (!u) return 0;
  const read = u.cache_read_tokens ?? 0;
  const base = (u.input_tokens ?? 0) + read;
  return base > 0 ? Math.round((read / base) * 100) : 0;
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

export type TimelineTone = "info" | "ok" | "warn" | "bad" | "brand" | "purple" | "muted";

export interface FoldedTimelineEntry {
  key: string;
  at: string;
  time: string;
  kind: string;
  tone: TimelineTone;
  title: string;
  detail: string;
  actor?: string;
  /** Non-empty when consecutive tool events were folded into one expandable item. */
  foldedTools?: AgentTimelineItem[];
}

const TIMELINE_META: Record<string, { tone: TimelineTone; label: () => string }> = {
  spawned: { tone: "muted", label: () => $t("组长派生子代理") },
  queued: { tone: "muted", label: () => $t("进入等待队列") },
  started: { tone: "info", label: () => $t("启动运行会话") },
  progress: { tone: "brand", label: () => $t("汇报阶段进度") },
  tool: { tone: "muted", label: () => $t("执行工具调用") },
  message: { tone: "brand", label: () => $t("收到消息") },
  question: { tone: "warn", label: () => $t("发起提问 / 权限请求") },
  deliverable: { tone: "purple", label: () => $t("发布交付物") },
  warned: { tone: "warn", label: () => $t("平台超时预警") },
  interrupted: { tone: "warn", label: () => $t("会话中断恢复") },
  finished: { tone: "ok", label: () => $t("运行结束") },
  merged: { tone: "purple", label: () => $t("组长合并分支") },
};

function synthesizeTimeline(
  run: Pick<AgentRunDetail, "created_at" | "started_at" | "warned_at" | "finished_at" | "status" | "queue_reason" | "node_name" | "merged" | "result">,
  activities: Pick<ActivityView, "at" | "text">[] = [],
): AgentTimelineItem[] {
  const items: AgentTimelineItem[] = [];
  if (run.created_at) {
    items.push({ actor: "", at: run.created_at, kind: run.started_at ? "spawned" : "queued", text: run.started_at ? "" : run.queue_reason });
  }
  if (run.started_at) {
    items.push({ actor: "", at: run.started_at, kind: "started", text: run.node_name ? $t("分配至节点 {node}", { node: run.node_name }) : "" });
  }
  for (const a of activities) {
    items.push({ actor: "", at: a.at, kind: "tool", text: a.text });
  }
  if (run.warned_at) {
    items.push({ actor: "", at: run.warned_at, kind: "warned", text: $t("已达到运行超时阈值，进入宽限期") });
  }
  if (run.finished_at) {
    items.push({ actor: "", at: run.finished_at, kind: "finished", text: run.result?.summary ?? "" });
  }
  if (run.merged && run.finished_at) {
    items.push({ actor: "", at: run.finished_at, kind: "merged", text: $t("分支已合入讨论串") });
  }
  return items.sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
}

/**
 * Folds consecutive `tool` timeline items (2 or more in a row) into one expandable group
 * while keeping milestones (`started`, `progress`, `question`, `warned`, `finished`, `merged`…) distinct.
 */
export function foldTimeline(
  raw: AgentTimelineItem[] | null | undefined,
  fallbackRun?: Pick<AgentRunDetail, "created_at" | "started_at" | "warned_at" | "finished_at" | "status" | "queue_reason" | "node_name" | "merged" | "result">,
  fallbackActivities?: Pick<ActivityView, "at" | "text">[],
): FoldedTimelineEntry[] {
  const source = raw?.length ? raw : fallbackRun ? synthesizeTimeline(fallbackRun, fallbackActivities) : [];
  const out: FoldedTimelineEntry[] = [];
  let i = 0;
  while (i < source.length) {
    const cur = source[i];
    if (cur.kind === "tool") {
      let end = i + 1;
      while (end < source.length && source[end].kind === "tool") end++;
      const slice = source.slice(i, end);
      if (slice.length >= 2) {
        const preview = slice
          .slice(0, 3)
          .map((x) => x.text)
          .filter(Boolean)
          .join(" · ");
        out.push({
          key: `tools-${i}-${cur.at}`,
          at: cur.at,
          time: formatClockTime(cur.at),
          kind: "tool_group",
          tone: "muted",
          title: $t("连续工具调用 ×{n}", { n: slice.length }),
          detail: preview,
          foldedTools: slice,
        });
        i = end;
        continue;
      }
    }
    const meta = TIMELINE_META[cur.kind] ?? { tone: "info" as TimelineTone, label: () => cur.kind };
    const failedFinish = cur.kind === "finished" && fallbackRun && ["failed", "timed_out", "cancelled"].includes(fallbackRun.status);
    out.push({
      key: `ev-${i}-${cur.at}`,
      at: cur.at,
      time: formatClockTime(cur.at),
      kind: cur.kind,
      tone: failedFinish ? "bad" : meta.tone,
      title: cur.kind === "tool" && cur.text ? cur.text : meta.label(),
      detail: cur.kind === "tool" ? "" : cur.text,
      actor: cur.actor,
    });
    i++;
  }
  return out;
}

export interface TranscriptBlock {
  key: string;
  kind: "instruction" | "message" | "timeline" | "output" | "summary";
  author: string;
  time: string;
  text: string;
  checks?: { command: string; ok: boolean }[];
}

/** Stitches a zero-migration full session view: instruction + mid-run messages + timeline + live tail + delivery summary. */
export function buildRunTranscript(
  run: Pick<AgentRunDetail, "handle" | "created_at" | "finished_at" | "instruction" | "output_tail" | "result" | "timeline" | "status" | "started_at" | "warned_at" | "queue_reason" | "node_name" | "merged">,
  liveTail = "",
  activities: Pick<ActivityView, "at" | "text">[] = [],
): TranscriptBlock[] {
  const blocks: TranscriptBlock[] = [];
  if (run.instruction) {
    blocks.push({
      key: "instruction",
      kind: "instruction",
      author: $t("组长派发指令 → {handle}", { handle: run.handle }),
      time: formatClockTime(run.created_at),
      text: run.instruction,
    });
  }
  const folded = foldTimeline(run.timeline, run, activities);
  const milestoneLines: string[] = [];
  for (const ev of folded) {
    if (ev.kind === "message" || ev.kind === "question") {
      blocks.push({
        key: ev.key,
        kind: "message",
        author: ev.actor ? `${ev.actor} → ${run.handle}` : ev.title,
        time: ev.time,
        text: ev.detail || ev.title,
      });
    } else {
      const line = [ev.time, ev.title, ev.detail].filter(Boolean).join(" · ");
      if (line) milestoneLines.push(line);
    }
  }
  if (milestoneLines.length) {
    blocks.push({
      key: "timeline",
      kind: "timeline",
      author: $t("执行轨迹摘要 ({n})", { n: milestoneLines.length }),
      time: folded[0]?.time ?? "",
      text: milestoneLines.join("\n"),
    });
  }
  const tail = liveTail || run.output_tail || "";
  if (tail) {
    blocks.push({
      key: "output",
      kind: "output",
      author: $t("{handle} · 实时输出流 / 最新回复", { handle: run.handle }),
      time: runActive(run) ? $t("实时") : formatClockTime(run.finished_at),
      text: tail,
    });
  }
  if (run.result?.summary || run.result?.checks?.length) {
    blocks.push({
      key: "summary",
      kind: "summary",
      author: $t("{handle} · 交付总结 (report_result)", { handle: run.handle }),
      time: formatClockTime(run.finished_at),
      text: run.result.summary ?? "",
      checks: run.result.checks ?? [],
    });
  }
  return blocks;
}

/** One line of a run's conversation (server `entries`, or synthesized from older fields by chatStream.ts). */
export interface AgentRunEntry {
  id: number;
  kind: "message" | "thinking" | "tool" | "system";
  /** lead | user | assistant | system | error */
  role: string;
  author: string;
  content: string;
  tool?: string;
  /** read | edit | shell | web | platform | other */
  category?: string;
  tool_use_id?: string;
  summary?: string;
  input?: string;
  output?: string;
  ok?: boolean | null;
  duration_ms?: number | null;
  created_at: string;
}

/** The server's entries of a run detail (absent before the server sends them). */
export const runEntries = (run: AgentRunDetail): AgentRunEntry[] => (run as AgentRunDetail & { entries?: AgentRunEntry[] | null }).entries ?? [];

/** The live output stream of a run's session. */
export const sessionStreamPath = (sid: string) => `/api/sessions/${encodeURIComponent(sid)}/stream`;

/** Appends a stream delta to the shown output, keeping the last `max` characters. */
export function appendTail(text: string, delta: string, max = 20000): string {
  const next = text + delta;
  return next.length > max ? next.slice(next.length - max) : next;
}

/** Opens a run (by handle) in the thread's 子代理 view: provided by the thread, used by its chat's agent events. */
export const OPEN_AGENT: InjectionKey<(handle: string) => void> = Symbol("open-agent");
