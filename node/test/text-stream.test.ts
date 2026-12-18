import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FLUSH_CHARS, FLUSH_MS, SegmentIds, TextStream } from "../src/sessions/textStream.js";
import { ClaudeSegments } from "../src/sessions/claude/segments.js";
import type { SDKPartialAssistantMessage } from "@anthropic-ai/claude-agent-sdk";

type Frame = [string, number, string];

function stream() {
  const frames: Frame[] = [];
  return { frames, s: new TextStream((id, seq, text) => frames.push([id, seq, text])) };
}

describe("TextStream", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("coalesces a segment's deltas into one frame per FLUSH_MS, seq from 0", () => {
    const { frames, s } = stream();
    s.push("t_1:0", "Hel");
    s.push("t_1:0", "lo");
    expect(frames).toEqual([]);
    vi.advanceTimersByTime(FLUSH_MS);
    expect(frames).toEqual([["t_1:0", 0, "Hello"]]);
    s.push("t_1:0", " world");
    vi.advanceTimersByTime(FLUSH_MS);
    expect(frames).toEqual([["t_1:0", 0, "Hello"], ["t_1:0", 1, " world"]]);
  });

  it("sends at once when FLUSH_CHARS are waiting", () => {
    const { frames, s } = stream();
    s.push("t_1:0", "a".repeat(FLUSH_CHARS - 1));
    expect(frames).toEqual([]);
    s.push("t_1:0", "b");
    expect(frames).toEqual([["t_1:0", 0, `${"a".repeat(FLUSH_CHARS - 1)}b`]]);
    vi.advanceTimersByTime(FLUSH_MS);
    expect(frames).toHaveLength(1);
  });

  it("flushes the previous segment when another one starts; each counts its own seq", () => {
    const { frames, s } = stream();
    s.push("t_1:0", "one");
    s.push("t_1:1", "two");
    expect(frames).toEqual([["t_1:0", 0, "one"]]);
    s.flush();
    expect(frames).toEqual([["t_1:0", 0, "one"], ["t_1:1", 0, "two"]]);
  });

  it("flush and reset send what is buffered; reset forgets the seqs and nothing is left on the timer", () => {
    const { frames, s } = stream();
    s.push("t_1:0", "a");
    s.flush();
    s.flush();
    s.push("t_1:0", "b");
    s.reset();
    s.push("t_1:0", "c");
    s.reset();
    vi.advanceTimersByTime(FLUSH_MS * 2);
    expect(frames).toEqual([["t_1:0", 0, "a"], ["t_1:0", 1, "b"], ["t_1:0", 0, "c"]]);
  });
});

describe("SegmentIds", () => {
  it("names a turn's segments <turn>:<n>, an item keeps its id, a new turn starts at 0", () => {
    const ids = new SegmentIds();
    ids.begin("t_A");
    expect([ids.next(), ids.of("msg_1"), ids.of("msg_1"), ids.of("msg_2")]).toEqual(["t_A:0", "t_A:1", "t_A:1", "t_A:2"]);
    ids.begin("t_B");
    expect(ids.of("msg_1")).toBe("t_B:0");
  });
});

describe("ClaudeSegments", () => {
  type Ev = SDKPartialAssistantMessage["event"];
  const start = (index: number, type = "text") => ({ type: "content_block_start", index, content_block: { type, text: "" } }) as unknown as Ev;
  const delta = (index: number, text: string) => ({ type: "content_block_delta", index, delta: { type: "text_delta", text } }) as unknown as Ev;
  const messageStart = { type: "message_start", message: {} } as unknown as Ev;
  const text = (t: string, final = false) => ({ kind: "text" as const, text: t, final });

  it("gives each streamed text block an id its deltas and its completed text share; the final takes the last one's", () => {
    const c = new ClaudeSegments();
    c.begin("t_A");
    c.delta(messageStart);
    c.delta(start(0, "thinking"));
    expect(c.delta({ type: "content_block_delta", index: 0, delta: { type: "thinking_delta", thinking: "hm" } } as unknown as Ev)).toBeNull();
    c.delta(start(1));
    expect(c.delta(delta(1, "first"))).toEqual({ segmentId: "t_A:0", text: "first" });
    c.delta(start(2));
    expect(c.delta(delta(2, "second"))).toEqual({ segmentId: "t_A:1", text: "second" });
    expect(c.name(text("first"))).toMatchObject({ segment_id: "t_A:0" });
    expect(c.name(text("second"))).toMatchObject({ segment_id: "t_A:1" });
    expect(c.name(text("second", true))).toMatchObject({ final: true, segment_id: "t_A:1" });
    expect(c.name(text("other", true))).not.toHaveProperty("segment_id");
    expect(c.name({ kind: "turn_ended", result_subtype: "success", is_error: false, num_turns: 1, duration_ms: 1, usage: {} })).not.toHaveProperty("segment_id");
  });

  it("drops the blocks of a message that never completed (a retry) and names unstreamed text itself", () => {
    const c = new ClaudeSegments();
    c.begin("t_B");
    c.delta(messageStart);
    c.delta(start(0));
    c.delta(delta(0, "cut off"));
    c.delta(messageStart);
    c.delta(start(0));
    expect(c.delta(delta(0, "whole"))?.segmentId).toBe("t_B:1");
    expect(c.name(text("whole")).segment_id).toBe("t_B:1");
    expect(c.name(text("not streamed")).segment_id).toBe("t_B:2");
  });
});
