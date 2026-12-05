import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { transcriptUserUuids } from "../src/sessions/claude/transcript.js";

let dir = "";
afterEach(() => rmSync(dir, { recursive: true, force: true }));

describe("transcriptUserUuids", () => {
  // Line shapes as Claude Code writes them (#117 t9, 05-resume-experiment.md §1.7).
  it("finds messages pushed between turns and ones absorbed mid-turn, not ones only removed from the queue", () => {
    dir = mkdtempSync(join(tmpdir(), "at-transcript-"));
    const path = join(dir, "s.jsonl");
    const lines = [
      { type: "user", uuid: "u-between", message: { role: "user", content: "hi" } },
      { type: "assistant", uuid: "a-1", message: { role: "assistant", content: [] } },
      { type: "queue-operation", operation: "enqueue", content: "顺便在最后加一句" },
      { type: "attachment", uuid: "att-1", parentUuid: "a-1", attachment: { type: "queued_command", prompt: "顺便在最后加一句", source_uuid: "u-midturn", delivery_id: "d-1", commandMode: "prompt" } },
      { type: "queue-operation", operation: "remove", reason: "absorbed_mid_turn", content: "顺便在最后加一句", commandUuid: "u-midturn", deliveryId: "d-1" },
      { type: "queue-operation", operation: "remove", reason: "absorbed_mid_turn", commandUuid: "u-only-op" },
      { type: "attachment", uuid: "att-2", attachment: { type: "queued_command", source_uuid: "u-only-att" } },
      { type: "attachment", uuid: "att-3", attachment: { type: "file", source_uuid: "not-a-message" } },
    ];
    writeFileSync(path, lines.map((l) => JSON.stringify(l)).join("\n") + "\n{broken \"user\"\n");
    expect([...transcriptUserUuids(path)].sort()).toEqual(["u-between", "u-midturn", "u-only-att"]);
  });
});
