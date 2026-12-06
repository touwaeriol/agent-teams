import { describe, expect, it } from "vitest";
import { checkResult, formatBytes, nextStatus, progressOf, type UpdateStatus } from "./updateState";

describe("checkResult", () => {
  const url = "https://github.com/x/releases";
  it("is latest when nothing newer is out", () => {
    expect(checkResult("0.1.0", null, true, url)).toEqual({ state: "latest", version: "0.1.0" });
    expect(checkResult("0.1.0", "0.1.0", true, url)).toEqual({ state: "latest", version: "0.1.0" });
  });
  it("downloads when the build can install, else links to the release", () => {
    expect(checkResult("0.1.0", "0.2.0", true, url)).toEqual({ state: "available", version: "0.2.0", downloading: true });
    expect(checkResult("0.1.0", "0.2.0", false, url)).toEqual({ state: "available", version: "0.2.0", url });
  });
});

describe("formatBytes / progressOf", () => {
  it("formats sizes with one decimal below 100", () => {
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(1536)).toBe("1.5 KB");
    expect(formatBytes(150 * 1024 * 1024)).toBe("150 MB");
    expect(formatBytes(12.34 * 1024 * 1024)).toBe("12.3 MB");
  });
  it("floors the percent and leaves the speed out when unknown", () => {
    expect(progressOf({ percent: 42.9, transferred: 1024 * 1024, total: 80 * 1024 * 1024, bytesPerSecond: 2.5 * 1024 * 1024 })).toEqual({ percent: 42, done: "1.0 MB", total: "80.0 MB", speed: "2.5 MB/s" });
    expect(progressOf({ percent: 0, transferred: 0, total: 100, bytesPerSecond: 0 })).toEqual({ percent: 0, done: "0 B", total: "100 B" });
  });
});

describe("nextStatus", () => {
  const idle: UpdateStatus = { state: "idle" };
  const tick = { type: "progress", percent: 50, transferred: 50, total: 100, bytesPerSecond: 10 } as const;
  it("follows a download from start to finish", () => {
    const started = nextStatus(idle, { type: "downloading", version: "0.2.2" });
    expect(started).toEqual({ state: "downloading", version: "0.2.2" });
    const half = nextStatus(started, tick);
    expect(half).toMatchObject({ state: "downloading", version: "0.2.2", progress: { percent: 50 } });
    expect(nextStatus(half, { type: "downloading", version: "0.2.2" })).toBe(half);
    expect(nextStatus(half, { type: "downloaded", version: "0.2.2" })).toEqual({ state: "downloaded", version: "0.2.2" });
  });
  it("turns an error while downloading into failed, and a retry starts over", () => {
    const failed = nextStatus({ state: "downloading", version: "0.2.2" }, { type: "error", message: "net" });
    expect(failed).toEqual({ state: "failed", version: "0.2.2", message: "net" });
    expect(nextStatus(failed, tick)).toBe(failed);
    expect(nextStatus(failed, { type: "downloading", version: "0.2.2" })).toEqual({ state: "downloading", version: "0.2.2" });
  });
  it("ignores progress and errors when not downloading, and keeps a finished download", () => {
    expect(nextStatus(idle, tick)).toBe(idle);
    expect(nextStatus(idle, { type: "error", message: "offline" })).toBe(idle);
    const ready: UpdateStatus = { state: "downloaded", version: "0.2.2" };
    expect(nextStatus(ready, { type: "error", message: "x" })).toBe(ready);
    expect(nextStatus(ready, { type: "downloading", version: "0.2.3" })).toBe(ready);
    expect(nextStatus(ready, { type: "downloaded", version: "0.2.3" })).toEqual({ state: "downloaded", version: "0.2.3" });
  });
});
