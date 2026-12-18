import { createHash } from "node:crypto";
import { gunzipSync } from "node:zlib";
import { afterEach, describe, expect, it } from "vitest";
import { claudeOpen, startHarness, type Harness } from "./helpers/daemon.js";
import type { BlobUpload } from "../src/move/transfer.js";
import { ENTRIES_MAX, newestWithin, RunEntries, slimEvent, transcriptEntries } from "../src/sessions/entries.js";
import { archiveRun } from "../src/transcript/archive.js";
import type { RunEntry, SessionOpen } from "../src/protocol.js";
import { silentLogger } from "../src/util/log.js";

describe("RunEntries", () => {
  it("keeps the last 500 entries with increasing seq", () => {
    const log = new RunEntries();
    for (let i = 1; i <= ENTRIES_MAX + 10; i++) log.message({ text: `m${i}`, kind: "user" });
    const all = log.all();
    expect(all).toHaveLength(ENTRIES_MAX);
    expect(all[0]).toMatchObject({ seq: 11, kind: "message", role: "user", content: "m11" });
    expect(all.at(-1)!.seq).toBe(ENTRIES_MAX + 10);
  });

  it("fills in a tool entry when its call ends and leaves an evicted one alone", () => {
    const log = new RunEntries();
    const started = log.event({ kind: "tool_started", tool: "mcp__platform__report_progress", tool_use_id: "t1", category: "platform", input: '{"text":"hi"}' }, "a1")!;
    expect(started).toMatchObject({ seq: 1, kind: "tool", role: "assistant", author: "a1", tool: "report_progress", summary: "report_progress", input: '{"text":"hi"}' });
    expect(started.ok).toBeUndefined();
    const ended = log.event({ kind: "tool_ended", tool_use_id: "t1", ok: false, duration_ms: 42, output: "denied" }, "a1")!;
    expect(ended).toMatchObject({ seq: 1, ok: false, duration_ms: 42, output: "denied" });
    expect(log.all()).toHaveLength(1);
    for (let i = 0; i < ENTRIES_MAX; i++) log.message({ text: "x" });
    expect(log.event({ kind: "tool_ended", tool_use_id: "t1", ok: true }, "a1")).toBeNull();
    expect(log.event({ kind: "tool_ended", tool_use_id: "nope", ok: true }, "a1")).toBeNull();
  });

  it("maps texts, thinking and notices, skips the repeated final text and what shows nothing", () => {
    const log = new RunEntries();
    log.event({ kind: "thinking", text: "hmm" }, "a1");
    log.event({ kind: "thinking" }, "a1");
    log.event({ kind: "text", text: "done", final: false }, "a1");
    log.event({ kind: "text", text: "done", final: true }, "a1");
    log.event({ kind: "turn_ended", duration_ms: 1 }, "a1");
    log.event({ kind: "notification", message: "Waiting for approval: Bash", notification_type: "approval_wait" }, "a1");
    log.event({ kind: "error", code: "protocol", message: "boom", fatal: false }, "a1");
    log.event({ kind: "rate_limited", detail: "five_hour" }, "a1");
    expect(log.all().map(({ at: _at, ...e }) => e)).toEqual([
      { seq: 1, kind: "thinking", role: "assistant", author: "a1", content: "hmm" },
      { seq: 2, kind: "message", role: "assistant", author: "a1", content: "done" },
      { seq: 3, kind: "system", role: "system", author: "platform", content: "Waiting for approval: Bash" },
      { seq: 4, kind: "system", role: "error", author: "platform", content: "boom" },
      { seq: 5, kind: "system", role: "error", author: "platform", content: "限速中：five_hour" },
    ]);
  });

  it("records a message under its sender by session.send kind", () => {
    const log = new RunEntries();
    const of = (kind?: "user" | "task" | "mail" | "answer" | "system") => {
      const e = log.message({ text: "hi", ...(kind ? { kind } : {}) })!;
      return [e.kind, e.role, e.author];
    };
    expect(of("user")).toEqual(["message", "user", undefined]);
    expect(of("task")).toEqual(["message", "lead", "lead"]);
    expect(of("mail")).toEqual(["message", "lead", "lead"]);
    expect(of("answer")).toEqual(["message", "lead", "lead"]);
    expect(of("system")).toEqual(["system", "system", "platform"]);
    expect(of()).toEqual(["system", "system", "platform"]);
  });

  it("redacts and truncates every text field to its schema limit", () => {
    const log = new RunEntries();
    const e = log.event({ kind: "tool_started", tool: "Bash", tool_use_id: "t", summary: "s".repeat(2000), input: `ghp_abcdefghijkl ${"i".repeat(9000)}` }, "a1")!;
    log.event({ kind: "tool_ended", tool_use_id: "t", ok: true, output: "o".repeat(9000) }, "a1");
    const m = log.message({ text: "c".repeat(20_000) })!;
    expect(e.input!.startsWith("*** ")).toBe(true);
    expect(e.input!.length).toBe(4096);
    expect(e.output!.length).toBe(4096);
    expect(e.summary!.length).toBe(1000);
    expect(m.content!.length).toBe(8192);
  });

  it("maps a runtime transcript", () => {
    const e = transcriptEntries([
      { role: "user", text: "do it", at: "2026-12-16T00:00:00Z" },
      { role: "thinking", text: "plan" },
      { role: "tool", tool: "Bash", input: '{"command":"ls"}', output: "a.txt", ok: true },
      { role: "compact", text: "Summary" },
      { role: "assistant", text: "ok" },
    ], "a1");
    expect(e.map(({ at: _at, ...x }) => x)).toEqual([
      { seq: 1, kind: "message", role: "user", content: "do it" },
      { seq: 2, kind: "thinking", role: "assistant", author: "a1", content: "plan" },
      { seq: 3, kind: "tool", role: "assistant", author: "a1", tool: "Bash", summary: '{"command":"ls"}', input: '{"command":"ls"}', output: "a.txt", ok: true },
      { seq: 4, kind: "system", role: "system", author: "platform", content: "Summary" },
      { seq: 5, kind: "message", role: "assistant", author: "a1", content: "ok" },
    ]);
    expect(e[0]!.at).toBe("2026-12-16T00:00:00Z");
  });
});

describe("newestWithin and slimEvent", () => {
  it("drops the oldest entries over the byte budget", () => {
    const entries: RunEntry[] = [1, 2, 3].map((seq) => ({ seq, kind: "message", content: "x".repeat(100), at: "2026-12-16T00:00:00Z" }));
    const one = Buffer.byteLength(JSON.stringify(entries[0])) + 1;
    expect(newestWithin(entries, one * 2).map((e) => e.seq)).toEqual([2, 3]);
    expect(newestWithin(entries, one * 3)).toHaveLength(3);
  });

  it("leaves tool input, output and thinking text out", () => {
    expect(slimEvent({ kind: "tool_started", tool: "Bash", summary: "ls", input: "ls -la" })).toEqual({ kind: "tool_started", tool: "Bash", summary: "ls" });
    expect(slimEvent({ kind: "tool_ended", tool_use_id: "t", ok: true, output: "x" })).toEqual({ kind: "tool_ended", tool_use_id: "t", ok: true });
    expect(slimEvent({ kind: "thinking", text: "hmm" })).toEqual({ kind: "thinking" });
    expect(slimEvent({ kind: "text", text: "done", final: true })).toEqual({ kind: "text", text: "done", final: true });
  });
});

function memoryUpload(): BlobUpload & { store: Map<string, Buffer> } {
  const store = new Map<string, Buffer>();
  return {
    store,
    async upload(id, data, sha) {
      expect(createHash("sha256").update(data).digest("hex")).toBe(sha);
      store.set(id, data);
    },
  };
}

const lines = (gz: Buffer) => gunzipSync(gz).toString("utf8").trimEnd().split("\n").map((l) => JSON.parse(l) as RunEntry);

describe("archiveRun", () => {
  const b = { run_id: "ar_01jd3v00000000000000000000", session_id: "s_R" };
  const spec = claudeOpen("s_R", 1, { resume: { sdk_session_id: "sdk-1" } }) as unknown as SessionOpen;
  const entry: RunEntry = { seq: 1, kind: "message", role: "user", content: "hi", at: "2026-12-16T00:00:00Z" };

  it("falls back to the runtime transcript when the buffer misses the start, else to what the buffer has", async () => {
    const up = memoryUpload();
    const read = async () => [{ role: "assistant" as const, text: "from transcript" }];
    const r = await archiveRun(b, { entries: [entry], partial: true, spec }, { read, upload: up, log: silentLogger });
    expect(r).toMatchObject({ ok: true, entries: 1, source: "transcript" });
    expect(lines(up.store.get(b.run_id)!)[0]).toMatchObject({ kind: "message", role: "assistant", author: "dev-2", content: "from transcript" });

    const failing = async () => { throw new Error("antigravity session still running"); };
    expect(await archiveRun(b, { entries: [entry], partial: true, spec }, { read: failing, upload: up, log: silentLogger })).toMatchObject({ ok: true, source: "buffer", entries: 1 });
    expect(await archiveRun(b, { entries: [], partial: true, spec }, { read: failing, upload: up, log: silentLogger })).toEqual({ ...b, ok: false, error: "antigravity session still running" });
  });

  it("answers ok=false when the session is unknown or the upload fails", async () => {
    const up = memoryUpload();
    up.upload = async () => { throw new Error("upload: HTTP 503 no storage"); };
    const read = async () => [];
    expect(await archiveRun(b, null, { read, upload: up, log: silentLogger })).toEqual({ ...b, ok: false, error: "no session s_R on this node" });
    expect(await archiveRun(b, { entries: [entry], partial: false, spec }, { read, upload: up, log: silentLogger })).toEqual({ ...b, ok: false, error: "upload: HTTP 503 no storage" });
  });
});

describe("run entries in the daemon", () => {
  let h: Harness | undefined;
  afterEach(async () => {
    if (!h) return;
    const invalid = [...h.console.invalid];
    await h.close();
    h = undefined;
    expect(invalid).toEqual([]);
  });

  const runId = "ar_01jd3v00000000000000000001";

  async function openRun(id: string) {
    h!.console.command("session.open", claudeOpen(id, 1, { run: true }));
    await h!.console.waitType("session.opened", (b) => b.session_id === id);
    h!.console.command("session.release", { session_id: id, open_gen: 1 });
  }

  const turnEnded = (id: string, n = 1) => h!.console.waitFor(() => h!.console.ofType("session.event").filter((f) => f.body.session_id === id && f.body.kind === "turn_ended").length >= n, 5000, "turn_ended");
  const entriesOf = (id: string) => h!.console.ofType("session.entries").filter((f) => f.body.session_id === id);

  it("advertises run_entries, sends a snapshot on watch and then one frame per new or updated entry, outside the outbox", async () => {
    h = await startHarness();
    expect(h.console.ofType("hello")[0]!.body.features).toContain("run_entries");
    await openRun("s_W");
    h.console.command("session.send", { session_id: "s_W", msg_id: "m_1", kind: "user", text: "hello" });
    await turnEnded("s_W");
    expect(entriesOf("s_W")).toEqual([]);

    h.console.command("session.watch", { session_id: "s_W", on: true });
    const snap = await h.console.waitType("session.entries", (b) => b.session_id === "s_W" && b.snapshot);
    expect(snap.seq).toBeUndefined();
    expect(snap.body.entries.map((e: RunEntry) => [e.seq, e.kind, e.role, e.content])).toEqual([[1, "message", "user", "hello"], [2, "message", "assistant", "echo: hello"]]);

    h.console.command("session.send", { session_id: "s_W", msg_id: "m_2", kind: "user", text: 'builtin Grep {"pattern":"needle"}' });
    await turnEnded("s_W", 2);
    const deltas = entriesOf("s_W").filter((f) => !f.body.snapshot);
    expect(deltas.every((f) => f.seq === undefined && f.body.entries.length === 1)).toBe(true);
    const tool = deltas.map((f) => f.body.entries[0] as RunEntry).filter((e) => e.kind === "tool");
    expect(tool).toHaveLength(2);
    expect(tool[0]).toMatchObject({ seq: 4, tool: "Grep", input: expect.stringContaining("needle") });
    expect(tool[0]!.ok).toBeUndefined();
    expect(tool[1]).toMatchObject({ seq: 4, ok: true });
    expect(deltas[0]!.body.entries[0]).toMatchObject({ seq: 3, role: "user" });

    h.console.command("session.watch", { session_id: "s_W", on: false });
    const before = entriesOf("s_W").length;
    h.console.command("session.send", { session_id: "s_W", msg_id: "m_3", kind: "user", text: "quiet" });
    await turnEnded("s_W", 3);
    expect(entriesOf("s_W")).toHaveLength(before);
  });

  it("keeps input, output and thinking out of session.event when the console has run_entries, not otherwise", async () => {
    h = await startHarness();
    await openRun("s_O");
    h.console.command("session.send", { session_id: "s_O", msg_id: "m_1", kind: "user", text: 'builtin Grep {"pattern":"needle"}' });
    await turnEnded("s_O");
    const started = h.console.ofType("session.event").find((f) => f.body.session_id === "s_O" && f.body.kind === "tool_started")!;
    expect(started.body.input).toContain("needle");
    expect(h.console.ofType("session.text_delta").filter((f) => f.body.session_id === "s_O")).toEqual([]); // a run's live text is session.entries

    h.console.welcomeDrop = [];
    await h.restart();
    await h.console.waitFor(() => h!.console.ofType("sessions.report").length >= 2, 5000, "reconnect");
    await openRun("s_S");
    h.console.command("session.send", { session_id: "s_S", msg_id: "m_2", kind: "user", text: 'builtin Grep {"pattern":"needle"}' });
    await turnEnded("s_S");
    const events = h.console.ofType("session.event").filter((f) => f.body.session_id === "s_S");
    expect(events.find((f) => f.body.kind === "tool_started")!.body).toMatchObject({ tool: "Grep", tool_use_id: expect.any(String), summary: expect.any(String) });
    expect(events.some((f) => f.body.input !== undefined || f.body.output !== undefined)).toBe(false);
    expect(events.find((f) => f.body.kind === "tool_ended")!.body).toMatchObject({ ok: true });
  });

  it("archives the buffer as gzip JSONL even with the session.close right behind it, then the transcript once it is closed", async () => {
    const up = memoryUpload();
    h = await startHarness({ runArchiveUpload: up });
    await openRun("s_A");
    h.console.command("session.send", { session_id: "s_A", msg_id: "m_1", kind: "user", text: "first" });
    await turnEnded("s_A");
    h.console.command("session.archive", { run_id: runId, session_id: "s_A" });
    h.console.command("session.close", { session_id: "s_A", open_gen: 1, reason: "thread_done" });
    const r = (await h.console.waitType("session.archived")).body;
    await h.console.waitType("session.closed", (b) => b.session_id === "s_A");
    const data = up.store.get(runId)!;
    expect(r).toEqual({ run_id: runId, session_id: "s_A", ok: true, size: data.length, sha256: createHash("sha256").update(data).digest("hex"), entries: 2, source: "buffer" });
    expect(lines(data).map((e) => [e.seq, e.role, e.content])).toEqual([[1, "user", "first"], [2, "assistant", "echo: first"]]);

    // Closed: the buffer is gone, the persisted record still says where the runtime transcript is.
    const again = "ar_01jd3v00000000000000000002";
    h.console.command("session.archive", { run_id: again, session_id: "s_A" });
    expect((await h.console.waitType("session.archived", (b) => b.run_id === again)).body).toMatchObject({ ok: true, source: "transcript", entries: 1 });
    expect(lines(up.store.get(again)!).map((e) => [e.role, e.content])).toEqual([["user", "first"]]); // the fake runtime writes only user lines
    h.console.command("session.archive", { run_id: "ar_01jd3v00000000000000000003", session_id: "s_none" });
    expect((await h.console.waitType("session.archived", (b) => b.run_id === "ar_01jd3v00000000000000000003")).body).toMatchObject({ ok: false, error: "no session s_none on this node" });
  });

  it("archives a reworked run again under a new envelope, a resent envelope stays deduplicated", async () => {
    const up = memoryUpload();
    let uploads = 0;
    h = await startHarness({ runArchiveUpload: { upload: (id, data, sha) => (uploads++, up.upload(id, data, sha)) } });
    await openRun("s_R");
    h.console.command("session.send", { session_id: "s_R", msg_id: "m_1", kind: "user", text: "first" });
    await turnEnded("s_R");
    const first = h.console.command("session.archive", { run_id: runId, session_id: "s_R" });
    expect((await h.console.waitType("session.archived")).body).toMatchObject({ ok: true, entries: 2 });

    h.console.command("session.send", { session_id: "s_R", msg_id: "m_2", kind: "user", text: "rework" });
    await turnEnded("s_R", 2);
    h.console.command("session.archive", { run_id: runId, session_id: "s_R" });
    await h.console.waitFor(() => h!.console.ofType("session.archived").length >= 2, 5000, "second archive");
    expect(h.console.ofType("session.archived")[1]!.body).toMatchObject({ ok: true, entries: 4 });
    expect(lines(up.store.get(runId)!).map((e) => e.content)).toEqual(["first", "echo: first", "rework", "echo: rework"]);
    expect(uploads).toBe(2);

    h.console.command("session.archive", first.body, { id: first.id });
    await h.console.waitFor(() => h!.console.ofType("session.archived").length >= 3, 5000, "resent archive answered");
    expect(h.console.ofType("session.archived")[2]!.body).toMatchObject({ ok: true, entries: 2 });
    expect(uploads).toBe(2);
  });

  it("goes on with the conversation and the watch when the session reopens", async () => {
    h = await startHarness();
    await openRun("s_G");
    h.console.command("session.send", { session_id: "s_G", msg_id: "m_1", kind: "user", text: "one" });
    await turnEnded("s_G");
    h.console.command("session.watch", { session_id: "s_G", on: true });
    await h.console.waitType("session.entries", (b) => b.session_id === "s_G" && b.snapshot);
    h.console.command("session.open", claudeOpen("s_G", 2, { run: true }));
    await h.console.waitType("session.opened", (b) => b.session_id === "s_G" && b.open_gen === 2);
    h.console.command("session.release", { session_id: "s_G", open_gen: 2 });
    h.console.command("session.send", { session_id: "s_G", msg_id: "m_2", kind: "user", text: "two" });
    const d = await h.console.waitType("session.entries", (b) => b.session_id === "s_G" && b.open_gen === 2 && !b.snapshot);
    expect(d.body.entries[0]).toMatchObject({ seq: 3, role: "user", content: "two" });
  });

  it("shows the brief (first_message kind task) whole as the lead's", async () => {
    h = await startHarness();
    const brief = "## 任务\n调研三家供应商\n".repeat(3);
    h.console.command("session.open", claudeOpen("s_B", 1, { run: true, first_message: { msg_id: "m_1", text: brief, kind: "task" } }));
    await h.console.waitType("session.opened", (b) => b.session_id === "s_B");
    h.console.command("session.release", { session_id: "s_B", open_gen: 1 });
    await turnEnded("s_B");
    h.console.command("session.watch", { session_id: "s_B", on: true });
    const snap = await h.console.waitType("session.entries", (b) => b.session_id === "s_B" && b.snapshot);
    expect(snap.body.entries[0]).toMatchObject({ seq: 1, kind: "message", role: "lead", author: "lead", content: brief });
  });
});
