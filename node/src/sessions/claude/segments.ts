import type { SDKPartialAssistantMessage } from "@anthropic-ai/claude-agent-sdk";
import { SegmentIds } from "../textStream.js";
import type { EventFields } from "../types.js";

type StreamEvent = SDKPartialAssistantMessage["event"];

/**
 * Segment ids of a Claude turn: a text block gets one when its stream starts (content_block_start),
 * its deltas and its completed text event carry it. Text blocks complete in the order they start,
 * so completed blocks take the streamed ids first in, first out; a final result repeating the
 * last block takes that block's id.
 */
export class ClaudeSegments {
  private readonly ids = new SegmentIds();
  /** Ids of the current API message's text blocks by content index. */
  private readonly byIndex = new Map<number, string>();
  /** Streamed text blocks whose completed text has not come yet. */
  private streamed: string[] = [];
  private last: { id: string; text: string } | null = null;

  begin(turnId: string): void {
    this.ids.begin(turnId);
    this.byIndex.clear();
    this.streamed = [];
    this.last = null;
  }

  /** A stream event of the main agent → the delta it carries, with its segment, or null. */
  delta(ev: StreamEvent): { segmentId: string; text: string } | null {
    if (ev.type === "message_start") {
      // A new API message (or a retry of a failed one): blocks of an earlier one will not complete any more.
      this.byIndex.clear();
      this.streamed = [];
    }
    if (ev.type === "content_block_start" && ev.content_block.type === "text") {
      const id = this.ids.next();
      this.byIndex.set(ev.index, id);
      this.streamed.push(id);
    }
    if (ev.type !== "content_block_delta" || ev.delta.type !== "text_delta") return null;
    const segmentId = this.byIndex.get(ev.index);
    return segmentId && ev.delta.text ? { segmentId, text: ev.delta.text } : null;
  }

  /** A text event with its segment_id. */
  name(ev: EventFields): EventFields {
    if (ev.kind !== "text") return ev;
    if (ev.final) return this.last && this.last.text === ev.text ? { ...ev, segment_id: this.last.id } : ev;
    this.last = { id: this.streamed.shift() ?? this.ids.next(), text: ev.text ?? "" };
    return { ...ev, segment_id: this.last.id };
  }
}
