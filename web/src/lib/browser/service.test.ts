import { describe, expect, it } from "vitest";
import { ApiError } from "@/api/client";
import { browserService, RETRY_MS } from "./service";

const unavailable = () => Promise.reject(new ApiError(503, "no", "browser_unavailable"));

describe("a console without a browser service", () => {
  it("is known from its answer and stays so", async () => {
    let now = 0;
    const s = browserService(() => now);
    expect(s.up.value).toBe(true);
    expect(await s.ask(unavailable)).toBeNull();
    expect(s.up.value).toBe(false);
    now = RETRY_MS;
    s.shown();
    expect(s.up.value).toBe(false);
  });

  it("is asked again when it speaks up, or when the user comes back after a while", async () => {
    let now = 1;
    const s = browserService(() => now);
    await s.ask(unavailable);
    s.heard();
    expect(s.up.value).toBe(true);
    await s.ask(unavailable);
    now += RETRY_MS + 1;
    s.shown();
    expect(s.up.value).toBe(true);
  });

  it("is none on an older server, which does not know the addresses", async () => {
    const s = browserService();
    expect(await s.ask(() => Promise.reject(new ApiError(404, "Not Found", "not_found")))).toBeNull();
    expect(s.up.value).toBe(false);
    const other = browserService();
    await expect(other.ask(() => Promise.reject(new ApiError(404, "任务不存在", "not_found")))).rejects.toThrow("任务不存在");
    expect(other.up.value).toBe(true);
  });
  it("is not one that only failed", async () => {
    const s = browserService();
    await expect(s.ask(() => Promise.reject(new TypeError("offline")))).rejects.toThrow("offline");
    await expect(s.ask(() => Promise.reject(new ApiError(503, "busy", "")))).rejects.toThrow("busy");
    expect(s.up.value).toBe(true);
    expect(await s.ask(() => Promise.resolve(3))).toBe(3);
  });
});
