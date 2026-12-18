// Streamed drafts of the coordinator's and leads' replies (lib/liveDeltas, #169).
import { beforeEach, describe, expect, it } from "vitest";
import { QueryClient } from "@tanstack/vue-query";
import { applyProjectEvent } from "@/api/events";
import { keys } from "@/api/queries";
import {
  addFrame,
  draftsOf,
  draftText,
  dropDraftsOf,
  isStreaming,
  settleDraft,
  takeDelta,
  unsettled,
  withDrafts,
  type LiveDraft,
  type MessageDelta,
} from "@/lib/liveDeltas";
import { message } from "./fixtures";

const frame = (seq: number, text: string, patch: Partial<MessageDelta> = {}): MessageDelta => ({
  project_id: "p",
  thread_id: "t1",
  thread_no: 1,
  employee_id: "e1",
  author: "lead-1",
  segment_id: "turn1:0",
  seq,
  text,
  at: "2026-12-18T10:00:00Z",
  ...patch,
});

const fold = (frames: MessageDelta[]): LiveDraft[] => frames.reduce<LiveDraft[]>(addFrame, []);

describe("live drafts", () => {
  beforeEach(() => {
    for (const id of ["e1", "e2"]) dropDraftsOf(id);
  });

  it("joins frames in seq order, keeps the first copy of a seq and leaves gaps as gaps", () => {
    const drafts = fold([frame(1, "世界"), frame(0, "你好，"), frame(1, "重复"), frame(3, "！")]);
    expect(drafts).toHaveLength(1);
    expect(draftText(drafts[0])).toBe("你好，世界！");
    expect(fold([frame(0, "a"), frame(0, "b", { segment_id: "turn1:1" })]).map(draftText)).toEqual(["a", "b"]);
  });

  it("draws drafts after the messages until the message with their segment id is there", () => {
    const drafts = fold([frame(0, "**草稿**"), frame(0, "下一段", { segment_id: "turn1:1" })]);
    const shown = withDrafts([message("1", { role: "user" })], drafts);
    expect(shown.map((m) => [m.id, m.role, m.author, m.content])).toEqual([
      ["1", "user", "leader", "hi"],
      ["live-turn1:0", "leader", "lead-1", "**草稿**"],
      ["live-turn1:1", "leader", "lead-1", "下一段"],
    ]);
    const stored = message("2", { meta: { segment: true, segment_id: "turn1:0" } });
    expect(unsettled(drafts, [stored]).map((d) => d.segment)).toEqual(["turn1:1"]);
    expect(withDrafts([stored], [])).toEqual([stored]);
  });

  it("keeps drafts per conversation; a message settles one, the end of the turn drops the employee's", () => {
    takeDelta("t1", frame(0, "a"));
    takeDelta("t1", frame(0, "b", { segment_id: "turn1:1" }));
    takeDelta("c", frame(0, "c", { employee_id: "e2", segment_id: "x:0" }));
    expect(isStreaming("t1", [])).toBe(true);
    settleDraft("t1", "turn1:0");
    expect(draftsOf("t1").map((d) => d.segment)).toEqual(["turn1:1"]);
    expect(isStreaming("t1", [message("9", { meta: { segment_id: "turn1:1" } })])).toBe(false);
    dropDraftsOf("e1");
    expect(draftsOf("t1")).toEqual([]);
    expect(draftsOf("c")).toHaveLength(1);
    expect(isStreaming(undefined, [])).toBe(false);
  });

  it("follows the project stream: message_delta, the paragraph's message, and the employee going idle", () => {
    const qc = new QueryClient();
    qc.setQueryData(keys.coordinator("p"), { conversation_id: "conv", employee: { id: "e2" } });
    applyProjectEvent(qc, "p", "message_delta", frame(0, "统筹", { thread_id: null, thread_no: null, employee_id: "e2", segment_id: "c:0" }));
    applyProjectEvent(qc, "p", "message_delta", frame(0, "组长"));
    expect(draftsOf("conv").map(draftText)).toEqual(["统筹"]);
    expect(draftsOf("t1").map(draftText)).toEqual(["组长"]);
    applyProjectEvent(qc, "p", "message", { conversation_id: "t1", message: message("5", { meta: { segment_id: "turn1:0" } }) });
    expect(draftsOf("t1")).toEqual([]);
    applyProjectEvent(qc, "p", "status", { seq: 1, at: "", employee: { id: "e2" }, status: { state: "thinking" } });
    expect(draftsOf("conv")).toHaveLength(1);
    applyProjectEvent(qc, "p", "status", { seq: 2, at: "", employee: { id: "e2" }, status: { state: "idle" } });
    expect(draftsOf("conv")).toEqual([]);
  });
});
