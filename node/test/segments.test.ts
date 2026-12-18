import { describe, expect, it } from "vitest";
import { SegmentIds } from "../src/sessions/segmentIds.js";
import { ClaudeSegments } from "../src/sessions/claude/segments.js";
import type { SDKPartialAssistantMessage } from "@anthropic-ai/claude-agent-sdk";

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
