// What the rail, the outline and the chat's floating buttons share per conversation: the user
// turns on screen (tracked by ChatViewport), whether the outline is open (the rail's 打开大纲 opens
// the header's), and whether the reader follows the bottom (useChatScroll; 回到底部 shows otherwise).
import { reactive } from "vue";
import { messageAnchor } from "@/lib/forward";

const visible = reactive(new Map<string, number[]>());
const open = reactive(new Map<string, boolean>());

/** Ids of the user turns on screen (or the last one above it), oldest first. */
export const visibleTurns = (cid: string | undefined): number[] => (cid ? (visible.get(cid) ?? []) : []);
export const setVisibleTurns = (cid: string, ids: number[]) => visible.set(cid, ids);

const following = reactive(new Map<string, boolean>());

/** The reader is at the bottom (within FOLLOW_PX), so new messages scroll into view: useChatScroll's own state. */
export const isFollowing = (cid: string | undefined): boolean => !cid || following.get(cid) !== false;
export const setFollowing = (cid: string, on: boolean) => following.set(cid, on);

export const outlineOpen = (cid: string | undefined) => Boolean(cid && open.get(cid));
export const setOutlineOpen = (cid: string, on: boolean) => open.set(cid, on);

const ANCHOR = /^msg-(\d+)$/;

/** The user turns of `box` that are on screen; none on screen: the last one above it. */
export function turnsOnScreen(box: HTMLElement): number[] {
  const view = box.getBoundingClientRect();
  const on: number[] = [];
  let above: number | undefined;
  for (const el of box.querySelectorAll<HTMLElement>(`[id^="${messageAnchor("")}"]`)) {
    const id = Number(ANCHOR.exec(el.id)?.[1]);
    if (!id) continue;
    const r = el.getBoundingClientRect();
    if (r.bottom > view.top && r.top < view.bottom) on.push(id);
    else if (r.bottom <= view.top) above = id;
  }
  return on.length || above === undefined ? on : [above];
}
