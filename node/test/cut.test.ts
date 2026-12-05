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

describe("cutOf with shell commands", () => {
  const cwd = "/home/agent/projects/p1/threads/12/dev-1/acme__app";
  it("drops a leading cd <dir> && and writes the session's cwd relative", () => {
    expect(cutOf("Bash", { command: `cd ${cwd} && npm test`, description: "tests" }, cwd)).toEqual({ tool: "Bash", input_digest: '{"command":"npm test","description":"tests"}' });
    expect(cutOf("shell", `cd "/tmp/other dir" && make && cd sub && ls`).input_digest).toBe("make && cd sub && ls");
    expect(cutOf("Read", { file_path: `${cwd}/src/a.ts` }, cwd).input_digest).toBe('{"file_path":"src/a.ts"}');
    expect(cutOf("Bash", { command: `ls ${cwd}` }, cwd).input_digest).toBe('{"command":"ls ."}');
    expect(cutOf("Bash", { command: "echo cd x && y" }).input_digest).toBe('{"command":"echo cd x && y"}');
  });
});
