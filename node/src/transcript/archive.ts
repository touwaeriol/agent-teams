// session.archive (protocol.md §4.13): a subagent run's conversation as gzip JSONL (one RunEntry per
// line), uploaded with PUT /nodes/runs/{run_id}/transcript, answered with session.archived.
import { createHash } from "node:crypto";
import { gzipSync } from "node:zlib";
import type { RunEntry, SessionArchive, SessionArchived, SessionTranscript } from "../protocol.js";
import type { BlobUpload } from "../move/transfer.js";
import { transcriptEntries, type ArchiveSource } from "../sessions/entries.js";
import type { Logger } from "../util/log.js";
import type { TranscriptEntry } from "./entries.js";

export interface RunArchiveDeps {
  /** The runtime's record of a session (Transcriber.read). */
  read: (b: SessionTranscript) => Promise<TranscriptEntry[]>;
  upload: BlobUpload;
  log: Logger;
}

type Picked = { entries: RunEntry[]; source: NonNullable<SessionArchived["source"]> };

/** Never throws; a failure is session.archived {ok:false, error}. */
export async function archiveRun(b: SessionArchive, src: ArchiveSource | null, d: RunArchiveDeps): Promise<SessionArchived> {
  const ids = { run_id: b.run_id, session_id: b.session_id };
  try {
    const { entries, source } = await pick(b, src, d.read);
    const data = gzipSync(entries.map((e) => `${JSON.stringify(e)}\n`).join(""));
    const sha256 = createHash("sha256").update(data).digest("hex");
    await d.upload.upload(b.run_id, data, sha256);
    d.log.info({ session: b.session_id, run: b.run_id, entries: entries.length, bytes: data.length, source }, "run archived");
    return { ...ids, ok: true, size: data.length, sha256, entries: entries.length, source };
  } catch (err) {
    d.log.warn({ session: b.session_id, run: b.run_id, err: (err as Error).message }, "run archive failed");
    return { ...ids, ok: false, error: (err as Error).message.slice(0, 2000) };
  }
}

/**
 * The whole buffer when the session kept one from its start; else the runtime transcript (Antigravity
 * cannot be read while its driver runs), falling back to what the buffer has.
 */
async function pick(b: SessionArchive, src: ArchiveSource | null, read: RunArchiveDeps["read"]): Promise<Picked> {
  if (!src) throw new Error(`no session ${b.session_id} on this node`);
  if (src.entries.length && !src.partial) return { entries: src.entries, source: "buffer" };
  try {
    if (!src.spec.resume) throw new Error("the session has no runtime transcript yet");
    const lines = await read({ transcript_id: b.run_id, session_id: b.session_id, runtime: src.spec.runtime, resume: src.spec.resume, cwd: src.spec.cwd });
    return { entries: transcriptEntries(lines, src.spec.employee.name), source: "transcript" };
  } catch (err) {
    if (src.entries.length) return { entries: src.entries, source: "buffer" };
    throw err;
  }
}
