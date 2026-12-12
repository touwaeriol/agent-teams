// The iOS app badge follows the server's count at start and on every return to the front; elsewhere nothing happens.
import { describe, expect, it, vi } from "vitest";
import { startBadgeSync } from "@/lib/badgeSync";

function fakeDoc() {
  const doc = new EventTarget() as EventTarget & { visibilityState: DocumentVisibilityState };
  doc.visibilityState = "visible";
  const turn = (state: DocumentVisibilityState) => {
    doc.visibilityState = state;
    doc.dispatchEvent(new Event("visibilitychange"));
  };
  return { doc, turn };
}

const flush = () => new Promise((r) => setTimeout(r));

describe("startBadgeSync", () => {
  it("syncs at start and when the app comes back to the front, until stopped", async () => {
    const { doc, turn } = fakeDoc();
    const counts = [3, 0];
    const total = vi.fn(async () => counts.shift() ?? 0);
    const emit = vi.fn();
    const stop = startBadgeSync({ kind: "ios", total, emit, doc });
    await flush();
    expect(emit).toHaveBeenLastCalledWith({ op: "badge", tag: "badge", unread_total: 3 });
    turn("hidden");
    await flush();
    expect(total).toHaveBeenCalledTimes(1);
    turn("visible");
    await flush();
    expect(emit).toHaveBeenLastCalledWith({ op: "badge", tag: "badge", unread_total: 0 });
    stop();
    turn("visible");
    await flush();
    expect(total).toHaveBeenCalledTimes(2);
  });

  it("leaves the badge alone when the count cannot be read", async () => {
    const emit = vi.fn();
    startBadgeSync({ kind: "ios", total: () => Promise.reject(new Error("offline")), emit, doc: fakeDoc().doc });
    await flush();
    expect(emit).not.toHaveBeenCalled();
  });

  it.each(["web", "desktop"] as const)("does nothing on %s", async (kind) => {
    const { doc, turn } = fakeDoc();
    const total = vi.fn(async () => 1);
    startBadgeSync({ kind, total, emit: vi.fn(), doc });
    turn("visible");
    await flush();
    expect(total).not.toHaveBeenCalled();
  });
});
