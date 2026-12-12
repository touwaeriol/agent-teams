// The iOS app's icon badge follows the server's count (GET /api/me/notifications unread_total, the inbox count) when
// the app starts and each time it comes back to the front: a withdrawal sent while it was away never reached it. The
// count goes through the notifier as a badge frame (0 also clears the delivered notifications). Browsers and the
// desktop shell do nothing. Pure: badgeSync.test.ts.
import type { NotificationEventFrame } from "@/api/views";
import type { DeviceKind } from "./notifications";

export interface BadgeSyncEnv {
  kind: DeviceKind;
  /** The server's unread_total. */
  total: () => Promise<number>;
  /** The notifier (emitNotification). */
  emit: (f: NotificationEventFrame) => void;
  doc?: Pick<Document, "visibilityState" | "addEventListener" | "removeEventListener">;
}

/** Syncs now and on every return to the front; returns the stop. */
export function startBadgeSync({ kind, total, emit, doc = document }: BadgeSyncEnv): () => void {
  if (kind !== "ios") return () => {};
  const sync = () =>
    void total().then(
      (n) => emit({ op: "badge", tag: "badge", unread_total: n }),
      () => {},
    );
  const visible = () => doc.visibilityState === "visible" && sync();
  sync();
  doc.addEventListener("visibilitychange", visible);
  return () => doc.removeEventListener("visibilitychange", visible);
}
