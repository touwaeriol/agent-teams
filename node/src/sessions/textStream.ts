/** Coalescing of session.text_delta: a frame at most every FLUSH_MS, or at once when FLUSH_CHARS are waiting. */
export const FLUSH_MS = 100;
export const FLUSH_CHARS = 200;

export type DeltaFrame = (segmentId: string, seq: number, text: string) => void;

/**
 * Coalesces a session's live text into frames: one segment buffers at a time (another segment's
 * text flushes it first), seq counts frames per segment from 0. Best effort: whatever is buffered
 * goes out on flush() (before the session's next event) or reset() (the turn ended).
 */
export class TextStream {
  private segment = "";
  private buffer = "";
  private timer: NodeJS.Timeout | null = null;
  private readonly seqs = new Map<string, number>();

  constructor(private readonly frame: DeltaFrame) {}

  push(segmentId: string, text: string): void {
    if (segmentId !== this.segment) this.flush();
    this.segment = segmentId;
    this.buffer += text;
    if (this.buffer.length >= FLUSH_CHARS) return this.flush();
    this.timer ??= setTimeout(() => this.flush(), FLUSH_MS).unref();
  }

  flush(): void {
    if (this.timer) clearTimeout(this.timer);
    this.timer = null;
    if (!this.buffer) return;
    const seq = this.seqs.get(this.segment) ?? 0;
    this.seqs.set(this.segment, seq + 1);
    const text = this.buffer;
    this.buffer = "";
    this.frame(this.segment, seq, text);
  }

  /** The turn ended: what is buffered goes out and the segments are forgotten. */
  reset(): void {
    this.flush();
    this.seqs.clear();
  }
}

/** Names a turn's text segments `<turn_id>:<n>`, unique in the session as turn ids are. */
export class SegmentIds {
  private turn = "t_";
  private n = 0;
  private readonly byKey = new Map<string, string>();

  begin(turnId: string): void {
    this.turn = turnId;
    this.n = 0;
    this.byKey.clear();
  }

  next(): string {
    return `${this.turn}:${this.n++}`;
  }

  /** The segment of a runtime item (Codex agentMessage id), named when first seen in the turn. */
  of(key: string): string {
    const id = this.byKey.get(key) ?? this.next();
    this.byKey.set(key, id);
    return id;
  }
}
