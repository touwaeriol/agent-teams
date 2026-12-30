// Whether this console has a browser service. Where the answer is 503 browser_unavailable nothing of the browsers shows and
// nothing asks again, until the service speaks up (a `browser` event) or the user comes back to the page a while later.
import { computed, ref } from "vue";
import { ApiError } from "@/api/client";

export const RETRY_MS = 5 * 60_000;
/** An older server's answer for an address it does not know (a task that is gone says so in its own words). */
const isUnknownAddress = (e: ApiError): boolean => e.status === 404 && e.message === "Not Found";
export const isUnavailable = (e: unknown): boolean => e instanceof ApiError && (e.code === "browser_unavailable" || isUnknownAddress(e));

export function browserService(now: () => number = Date.now) {
  const down = ref<number | null>(null);
  return {
    up: computed(() => down.value === null),
    /** Asks for something of the browsers: null when there is no service; other failures are the caller's. */
    async ask<T>(get: () => Promise<T>): Promise<T | null> {
      try {
        return await get();
      } catch (e) {
        if (!isUnavailable(e)) throw e;
        down.value = now();
        return null;
      }
    },
    heard: () => void (down.value = null),
    shown: () => void (down.value !== null && now() - down.value > RETRY_MS && (down.value = null)),
  };
}

export const service = browserService();
if (typeof document !== "undefined") document.addEventListener("visibilitychange", () => document.visibilityState === "visible" && service.shown());
