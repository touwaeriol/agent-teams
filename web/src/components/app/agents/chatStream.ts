// The 对话 tab of a run: its entries (from the server, or synthesized from the older fields so both
// render the same way) turned into chat items: inbound bubbles, thinking and tool rows (runs of
// finished reads folded into one 探索 row), replies and system lines; plus the live stream's
// not-yet-saved remainder and the scroll-follow thresholds.
import { $t } from "@/i18n";
import type { ActivityView, AgentTimelineItem } from "@/api/views";
import { runActive, runBusy, runEntries, type AgentRunDetail, type AgentRunEntry } from "./agents";

export type ToolCategory = "read" | "edit" | "shell" | "web" | "platform" | "other";

const PLATFORM_PREFIX = /^mcp__?platform__?/;
const TOOL_CATEGORIES: Record<string, ToolCategory> = {
  read: "read",
  grep: "read",
  glob: "read",
  ls: "read",
  read_file: "read",
  grep_search: "read",
  find_by_name: "read",
  view_file: "read",
  list_dir: "read",
  edit: "edit",
  multiedit: "edit",
  write: "edit",
  notebookedit: "edit",
  edit_file: "edit",
  write_file: "edit",
  write_to_file: "edit",
  replace_file_content: "edit",
  apply_patch: "edit",
  bash: "shell",
  shell: "shell",
  run_command: "shell",
  exec_command: "shell",
  local_shell: "shell",
  webfetch: "web",
  websearch: "web",
  read_url_content: "web",
  search_web: "web",
};
const SEARCH_TOOLS = new Set(["grep", "glob", "grep_search", "find_by_name", "ls", "list_dir"]);

/** The tool's name as shown: the platform MCP prefix dropped. */
export const toolName = (tool: string | undefined) => (tool ?? "").replace(PLATFORM_PREFIX, "");

/** The entry's category: the server's, else guessed from the tool name. */
export function toolCategory(e: Pick<AgentRunEntry, "tool" | "category">): ToolCategory {
  if (e.category) return e.category as ToolCategory;
  if (PLATFORM_PREFIX.test(e.tool ?? "")) return "platform";
  return TOOL_CATEGORIES[toolName(e.tool).toLowerCase()] ?? "other";
}

/** A search rather than a file read (the row shows a magnifier). */
export const isSearchTool = (tool: string | undefined) => SEARCH_TOOLS.has(toolName(tool).toLowerCase());

/** A finished, successful read: the only calls folded into a 探索 row. */
export const foldableRead = (e: AgentRunEntry) => e.kind === "tool" && toolCategory(e) === "read" && e.ok === true;

/** The one-line argument summary of a tool call. */
export const toolSummary = (e: Pick<AgentRunEntry, "summary" | "input">) => e.summary || (e.input ?? "").split("\n").find((l) => l.trim()) || "";

/** Short duration for a tool call: '' under 100 ms, 0.4s, 12s, 2m5s. */
export function formatToolDuration(ms: number | null | undefined): string {
  if (!ms || ms < 100) return "";
  if (ms < 10_000) return `${(ms / 1000).toFixed(1)}s`;
  const s = Math.round(ms / 1000);
  return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m${s % 60 ? `${s % 60}s` : ""}`;
}

/** An inbound message long enough to start clamped (more than 6 lines or 280 characters). */
export const isLongText = (s: string) => s.length > 280 || s.split("\n").length > 6;

const shortPath = (s: string) => {
  const token = s.trim().split(/\s+/)[0] ?? "";
  return token.includes("/") ? token.replace(/\/+$/, "").split("/").pop() || token : s.trim();
};

export type ChatItem =
  | { type: "bubble"; key: string; entry: AgentRunEntry; long: boolean }
  | { type: "thinking"; key: string; entry: AgentRunEntry }
  | { type: "tool"; key: string; entry: AgentRunEntry }
  | { type: "explore"; key: string; tools: AgentRunEntry[]; preview: string; durationMs: number }
  | { type: "reply"; key: string; entry: AgentRunEntry; summary?: boolean }
  | { type: "system"; key: string; entry: AgentRunEntry };

const INBOUND = new Set(["lead", "user"]);
const EXPLORE_MIN = 3;

function single(e: AgentRunEntry): ChatItem {
  const key = `e${e.id}`;
  if (e.kind === "thinking") return { type: "thinking", key, entry: e };
  if (e.kind === "tool") return { type: "tool", key, entry: e };
  if (e.kind === "message" && INBOUND.has(e.role)) return { type: "bubble", key, entry: e, long: isLongText(e.content) };
  if (e.kind === "message" && e.role === "assistant") return { type: "reply", key, entry: e };
  return { type: "system", key, entry: e };
}

function explore(tools: AgentRunEntry[]): ChatItem {
  const names = [...new Set(tools.map((t) => shortPath(toolSummary(t))).filter(Boolean))];
  return {
    type: "explore",
    key: `x${tools[0].id}`,
    tools,
    preview: names.join(", "),
    durationMs: tools.reduce((n, t) => n + (t.duration_ms ?? 0), 0),
  };
}

/** Entries in order as chat items: 3+ consecutive finished reads fold into one 探索 row. */
export function chatItems(entries: AgentRunEntry[]): ChatItem[] {
  const out: ChatItem[] = [];
  let i = 0;
  while (i < entries.length) {
    let end = i;
    while (end < entries.length && foldableRead(entries[end])) end++;
    if (end - i >= EXPLORE_MIN) {
      out.push(explore(entries.slice(i, end)));
      i = end;
      continue;
    }
    out.push(single(entries[i]));
    i++;
  }
  return out;
}

/** The content of the last assistant message ('' when none). */
export function lastReply(entries: AgentRunEntry[]): string {
  for (let i = entries.length - 1; i >= 0; i--) {
    const e = entries[i];
    if (e.kind === "message" && e.role === "assistant") return e.content;
  }
  return "";
}

type SummaryRun = Pick<AgentRunDetail, "status" | "result" | "finished_at" | "handle">;

/** The 交付总结 reply of a finished run, unless the last reply already says it. */
export function summaryEntry(run: SummaryRun, entries: AgentRunEntry[]): AgentRunEntry | null {
  const summary = run.result?.summary?.trim();
  if (runActive(run) || !summary || lastReply(entries).trim() === summary) return null;
  return { id: -1_000_000, kind: "message", role: "assistant", author: run.handle, content: summary, created_at: run.finished_at ?? "" };
}

/**
 * What the live stream shows below the saved entries: its text past the last saved reply.
 * Nothing when that reply already holds it (the stream was saved, or joined mid-reply).
 */
export function streamRemainder(streamed: string, savedReply: string): string {
  const s = streamed.trim();
  const c = savedReply.trim();
  if (!s || !c) return s;
  if (c.includes(s)) return "";
  const at = streamed.lastIndexOf(c);
  return at >= 0 ? streamed.slice(at + c.length).trim() : s;
}

type SynthRun = Pick<
  AgentRunDetail,
  "handle" | "status" | "instruction" | "created_at" | "started_at" | "finished_at" | "node_name" | "timeline" | "output_tail"
>;

const SYSTEM_TEXT: Partial<Record<AgentTimelineItem["kind"], (text: string, run: SynthRun) => string>> = {
  started: (_t, run) => (run.node_name ? $t("分配至节点 {node}", { node: run.node_name }) : $t("开始运行")),
  progress: (t) => t,
  question: (t) => $t("发起提问：{text}", { text: t }),
  deliverable: (t) => $t("发布交付物 {text}", { text: t }),
  warned: () => $t("已达到运行超时阈值，进入宽限期"),
  interrupted: (t) => t || $t("会话中断，正在恢复"),
  merged: () => $t("分支已合入讨论串"),
};

/** An activity line (`read_file web/x.ts`) as a tool name and its argument. */
export function parseToolText(text: string): { tool: string; summary: string } {
  const m = /^([A-Za-z_][\w.:-]*)\s*(.*)$/s.exec(text.trim());
  return m ? { tool: m[1].replace(/:$/, ""), summary: m[2] } : { tool: "", summary: text.trim() };
}

/**
 * Entries for a run whose server sends none (older server, old runs): the instruction, the
 * timeline (or the activity lines) and the saved output tail, in time order. The newest tool of a
 * busy run is still going; the tail is left to the live stream while the run is busy.
 */
export function synthesizeEntries(run: SynthRun, activities: Pick<ActivityView, "at" | "text">[] = []): AgentRunEntry[] {
  let id = 0;
  const make = (e: Omit<AgentRunEntry, "id">): AgentRunEntry => ({ ...e, id: --id });
  const out: AgentRunEntry[] = [];
  if (run.instruction) out.push(make({ kind: "message", role: "lead", author: "lead", content: run.instruction, created_at: run.created_at }));
  const timeline = (run.timeline ?? []).slice();
  if (!timeline.some((t) => t.kind === "tool")) {
    timeline.push(...activities.map((a): AgentTimelineItem => ({ actor: "", at: a.at, kind: "tool", text: a.text })));
  }
  if (!timeline.some((t) => t.kind === "started") && run.started_at) timeline.push({ actor: "", at: run.started_at, kind: "started", text: "" });
  timeline.sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
  for (const t of timeline) {
    if (t.kind === "tool") {
      out.push(make({ kind: "tool", role: "assistant", author: run.handle, content: "", ...parseToolText(t.text), ok: true, created_at: t.at }));
    } else if (t.kind === "message") {
      out.push(make({ kind: "message", role: t.actor === "user" ? "user" : "lead", author: t.actor, content: t.text, created_at: t.at }));
    } else {
      const text = SYSTEM_TEXT[t.kind]?.(t.text, run);
      if (text) out.push(make({ kind: "system", role: t.kind === "warned" ? "error" : "system", author: "", content: text, created_at: t.at }));
    }
  }
  const busy = runBusy(run);
  const lastTool = [...out].reverse().find((e) => e.kind === "tool");
  if (busy && lastTool) lastTool.ok = undefined;
  if (!busy && run.output_tail?.trim()) {
    out.push(make({ kind: "message", role: "assistant", author: run.handle, content: run.output_tail.trim(), created_at: run.finished_at ?? out.at(-1)?.created_at ?? run.created_at }));
  }
  return out;
}

/** One `entries` frame of the session stream: a snapshot replaces the list, otherwise entries merge in. */
export interface StreamEntriesFrame {
  snapshot: boolean;
  entries: AgentRunEntry[];
}

const sameEntry = (a: AgentRunEntry, b: AgentRunEntry) => a.id === b.id || (a.kind === "tool" && b.kind === "tool" && !!a.tool_use_id && a.tool_use_id === b.tool_use_id);

/** The stream's entry list after one frame: merged by id, a tool call replaced by its tool_use_id (keeping its place), in id order. */
export function mergeStreamEntries(list: AgentRunEntry[] | null, frame: StreamEntriesFrame): AgentRunEntry[] {
  const out = frame.snapshot ? [] : (list ?? []).slice();
  for (const e of frame.entries ?? []) {
    const at = out.findIndex((x) => sameEntry(x, e));
    if (at < 0) out.push(e);
    else out[at] = { ...e, id: out[at].id };
  }
  return out.sort((a, b) => a.id - b.id);
}

export type EntriesSource = "stream" | "detail" | "synthesized";

/**
 * The run's entries: the live stream's once it sent any (kept after the end until the archive is
 * in), else the server's, else synthesized from the older fields.
 */
export function resolveEntries(
  run: AgentRunDetail,
  activities: Pick<ActivityView, "at" | "text">[] = [],
  streamEntries: AgentRunEntry[] | null = null,
): { entries: AgentRunEntry[]; synthesized: boolean; source: EntriesSource } {
  if (streamEntries?.length && (runActive(run) || run.entries_source !== "archive")) return { entries: streamEntries, synthesized: false, source: "stream" };
  const saved = runEntries(run);
  if (saved.length) return { entries: saved, synthesized: false, source: "detail" };
  return { entries: synthesizeEntries(run, activities), synthesized: true, source: "synthesized" };
}

/** How long after a run ends its archive may still be uploading (no legacy notice meanwhile). */
export const ARCHIVE_GRACE_MS = 2 * 60_000;

/** A finished run shown without its full record (only instruction, tool summaries and result survive). */
export const showsLegacyNotice = (run: Pick<AgentRunDetail, "status" | "entries_source" | "finished_at">, source: EntriesSource, now = Date.now()) =>
  !runActive(run) &&
  run.entries_source === "legacy" &&
  source !== "stream" &&
  !(run.finished_at && now - Date.parse(run.finished_at) < ARCHIVE_GRACE_MS);

/** Follow the bottom within this many px of it; past PAUSE_PX the reader is looking back (↓ shows). */
export const FOLLOW_PX = 80;
export const PAUSE_PX = 120;

/** The follow state after a scroll: true near the bottom, false far from it, unchanged in between. */
export function followAfterScroll(fromBottom: number, following: boolean): boolean {
  if (fromBottom <= FOLLOW_PX) return true;
  if (fromBottom > PAUSE_PX) return false;
  return following;
}
