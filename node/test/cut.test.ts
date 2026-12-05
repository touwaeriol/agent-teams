import { describe, expect, it } from "vitest";
import { cutOf } from "../src/sessions/session.js";

describe("cutOf", () => {
  it("names the tool with a redacted one-line digest of its input, clipped to 200 characters", () => {
    expect(cutOf("Bash", { command: "git push https://x:ghp_abcdefghijkl@github.com/o/r" })).toEqual({ tool: "Bash", input_digest: '{"command":"git push https://x:***@github.com/o/r"}' });
    expect(cutOf("shell", "make\n  test")).toEqual({ tool: "shell", input_digest: "make test" });
    expect(cutOf("x", undefined).input_digest).toBe("{}");
    const long = cutOf("Write", { content: "a".repeat(500) }).input_digest;
    expect(long).toHaveLength(200);
    expect(long.endsWith("…")).toBe(true);
  });
});
