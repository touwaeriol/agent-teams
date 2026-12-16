// session.transcript (protocol.md §4.12): read a session's runtime record with the runtime's reader,
// upload it as JSONL (PUT /nodes/transcripts/{id}) and answer session.transcribed.
import { createHash } from "node:crypto";
import type { SessionTranscribed, SessionTranscript } from "../protocol.js";
import type { BlobUpload } from "../move/transfer.js";
import type { Logger } from "../util/log.js";
import { resolveInRoot } from "../util/paths.js";
import { toJsonl, type TranscriptEntry } from "./entries.js";
import type { TranscriptReader } from "./reader.js";

export interface TranscriberDeps {
  root: string;
  readers: Record<SessionTranscript["runtime"], TranscriptReader>;
  upload: BlobUpload;
  log: Logger;
}

export class Transcriber {
  constructor(private readonly d: TranscriberDeps) {}

  /** The session's runtime record; throws (no reader, not found, busy) with the reason. */
  async read(b: SessionTranscript): Promise<TranscriptEntry[]> {
    const read = this.d.readers[b.runtime];
    if (!read) throw new Error(`runtime ${String(b.runtime)} has no transcript reader`);
    return read(b, resolveInRoot(this.d.root, b.cwd));
  }

  /** Never throws; a failure is session.transcribed {ok:false, error}. */
  async transcribe(b: SessionTranscript): Promise<SessionTranscribed> {
    const ids = { transcript_id: b.transcript_id, session_id: b.session_id };
    try {
      const entries = await this.read(b);
      const data = Buffer.from(toJsonl(entries), "utf8");
      const sha256 = createHash("sha256").update(data).digest("hex");
      await this.d.upload.upload(b.transcript_id, data, sha256);
      this.d.log.info({ session: b.session_id, transcript: b.transcript_id, entries: entries.length, bytes: data.length }, "session transcribed");
      return { ...ids, ok: true, size: data.length, sha256, entries: entries.length };
    } catch (err) {
      this.d.log.warn({ session: b.session_id, transcript: b.transcript_id, err: (err as Error).message }, "session transcript failed");
      return { ...ids, ok: false, error: (err as Error).message.slice(0, 2000) };
    }
  }
}
