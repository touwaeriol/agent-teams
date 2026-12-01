// Semantic data-ctx* attributes on messages, threads and deliverables. Harmless in browsers;
// desktop shells read them on right-click without web/ knowing anything about Electron.
import type { ThreadView } from "@/api/views";
import { threadFullPath, threadLink } from "@/components/app/threadMenu";
import { deliverablePath } from "./library";

export type ContextKind = "message" | "thread" | "deliverable";

export interface ContextAttrs {
  "data-ctx": ContextKind;
  "data-ctx-url"?: string;
  "data-ctx-open-url"?: string;
  "data-ctx-id"?: string;
}

/** Project-chat path that scrolls to message `id` (`CoordinatorChat.vue` `?msg=` jump). */
export const projectMessagePath = (pid: string, id: number | string) => `/projects/${pid}?msg=${encodeURIComponent(String(id))}`;

/** Root attributes for a chat message bubble or turn. */
export function ctxMessage(opts: { id?: number | string; url?: string } = {}): ContextAttrs {
  return {
    "data-ctx": "message",
    ...(opts.id !== undefined ? { "data-ctx-id": String(opts.id) } : {}),
    ...(opts.url ? { "data-ctx-url": opts.url } : {}),
  };
}

/** Root attributes for a thread row, card, chip or header capsule. */
export function ctxThread(t: Pick<ThreadView, "project_id" | "no">): ContextAttrs | Record<string, never> {
  if (!t.project_id || !t.no) return {};
  return {
    "data-ctx": "thread",
    "data-ctx-url": threadLink(t, ""),
    "data-ctx-open-url": threadFullPath(t),
  };
}

/** Root attributes for a deliverable card, chip, row, tile or viewer header. */
export function ctxDeliverable(pid: string, id: string): ContextAttrs | Record<string, never> {
  if (!pid || !id) return {};
  return {
    "data-ctx": "deliverable",
    "data-ctx-url": deliverablePath(pid, id),
  };
}

/** Marks the inner body element of a message whose text should be copied (omitting headers/chips). */
export const CTX_BODY_ATTR = { "data-ctx-body": "" } as const;
