import { describe, expect, it } from "vitest";
import { redact, summarize, truncate } from "../src/util/redact.js";

describe("redact", () => {
  it("drops NUL, which PostgreSQL text refuses, along with secrets", () => {
    expect(redact("ab\0\0c\0 ghp_abcdefghijkl")).toBe("abc ***");
  });
});

describe("truncate", () => {
  it("cuts on a character boundary, never leaving half of a multi-byte character", () => {
    expect(truncate("中文", 4)).toEqual({ text: "中", truncated: true });
    expect(truncate("a😀", 3)).toEqual({ text: "a", truncated: true });
    expect(truncate("abc", 3)).toEqual({ text: "abc", truncated: false });
  });
});

describe("summarize", () => {
  it("never ends in a lone surrogate", () => {
    const s = summarize("a".repeat(198) + "😀😀", 200);
    expect(s).toBe("a".repeat(198) + "…");
    expect(summarize("a".repeat(197) + "😀😀", 200)).toBe("a".repeat(197) + "😀…");
  });
});
