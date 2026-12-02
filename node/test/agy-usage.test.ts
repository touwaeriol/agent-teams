// agy's quota (`agy -p /usage --output-format json`), read outside sessions for node.usage.
import { describe, expect, it } from "vitest";
import { parseQuota, quotaAuthFailed, windowOf } from "../src/agy-sdk/index.js";

describe("agy quota (agy -p /usage --output-format json)", () => {
  it("parses the print-mode TSV response of agy 1.5.x", () => {
    const out = JSON.stringify({ conversation_id: "", status: "SUCCESS", response: "Gemini Models\tWeekly Limit Remaining\t97%\nGemini Models\t5-Hour Limit Remaining\t40%\t2026-11-29T15:00:00Z\nClaude and GPT models\tWeekly Limit Remaining\t12.5%\nnoise\n" });
    expect(parseQuota(`Loading...\n${out}\n`)).toEqual({
      status: "SUCCESS",
      groups: [
        { name: "Gemini Models", buckets: [{ window: "weekly", remaining: 0.97, resetsAt: null }, { window: "five_hour", remaining: 0.4, resetsAt: "2026-11-29T15:00:00.000Z" }] },
        { name: "Claude and GPT models", buckets: [{ window: "weekly", remaining: 0.125, resetsAt: null }] },
      ],
    });
  });

  it("parses the command result shape with groups and buckets", () => {
    const out = JSON.stringify({ command: { name: "usage", data: { groups: [
      { name: "Gemini Models", buckets: [{ id: "gemini-weekly", window: "weekly", remaining_fraction: 0.31, reset_time: "2026-12-01T00:00:00Z" }, { id: "gemini-5h", window: "5h", remaining_fraction: 1.4, reset_time: "1970-01-01T00:00:00Z" }, { id: "x", remaining_fraction: "bad" }] },
      { name: "", buckets: [{ id: "a-weekly", remaining_fraction: 0.5 }] },
    ] } } });
    expect(parseQuota(out)).toEqual({ status: "SUCCESS", groups: [{ name: "Gemini Models", buckets: [{ window: "weekly", remaining: 0.31, resetsAt: "2026-12-01T00:00:00.000Z" }, { window: "five_hour", remaining: 1, resetsAt: null }] }] });
  });

  it("tells a login failure from other errors and from no output", () => {
    const err = (error: string) => parseQuota(JSON.stringify({ status: "ERROR", response: "", error }));
    expect(quotaAuthFailed(err("authentication failed or timed out"))).toBe(true);
    expect(quotaAuthFailed(err("UNAVAILABLE: failed to connect"))).toBe(false);
    expect(parseQuota("")).toEqual({ status: null, groups: [] });
    expect(windowOf("Weekly Limit Remaining")).toBe("weekly");
    expect(windowOf("five hour")).toBe("five_hour");
    expect(windowOf("Daily")).toBe("Daily");
  });
});
