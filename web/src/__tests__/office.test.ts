import { describe, expect, it } from "vitest";
import { pickChecks } from "@/lib/office";
import type { CheckView } from "@/api/views";

const check = (name: string): CheckView => ({ name, status: "completed", conclusion: "success", url: "", summary: "" });

describe("pickChecks", () => {
  it("picks the focused thread's checks, or falls back to the latest thread with checks", () => {
    const ci: Record<string, CheckView[]> = {
      "11": [check("lint")],
      "14": [check("test")],
    };
    expect(pickChecks(ci, 11).map((c) => c.name)).toEqual(["lint"]);
    expect(pickChecks(ci, 99)).toEqual([]);
    expect(pickChecks(ci, null).map((c) => c.name)).toEqual(["test"]);
  });
});
