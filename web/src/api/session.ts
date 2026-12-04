// The end of a session as the page sees it.
import type { QueryClient } from "@tanstack/vue-query";
import { clearClientSession } from "@/lib/runtimeOrigin";
import { ApiError } from "./client";
import { keys } from "./queries";

/**
 * A 401 anywhere (/api/me too: a user restored from disk) means the session ended: drop the user so
 * the app shows the login page (and the cache on disk is wiped, persistCache.ts). Returns the stop.
 */
export function endSessionOn401(qc: QueryClient): () => void {
  return qc.getQueryCache().subscribe((event) => {
    const error = event.query.state.error;
    if (event.type === "updated" && error instanceof ApiError && error.status === 401 && qc.getQueryData(keys.me) !== null) {
      clearClientSession();
      qc.setQueryData(keys.me, null);
    }
  });
}
