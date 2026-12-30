// What a project's pages looked like when the user left them (types, defaults, reading a stored entry, and the address
// that brings a page back). Pure; the store around it is projectUi.ts.
import type { RouteLocationRaw } from "vue-router";
import { TASK_FILTERS, type TaskFilter } from "@/components/app/milestones/milestones";
import type { Rect, Spot } from "@/lib/browser/floating";
import type { Shape } from "@/lib/browser/requests";
import { detailViewOf } from "@/components/app/thread/detail";
import type { ThreadViewId } from "@/components/app/threadMenu";
import { threadPath } from "@/pages/main/logic";
import { isPanelView, type PanelView } from "@/pages/main/panelView";

/** The project pages an entry link returns to; `chat` is the coordinator's page. The settings dialog, a deliverable or a task in full screen are not among them. */
const PAGES = ["chat", "overview", "observer", "deliverables", "office", "files"] as const;
export type ProjectPage = (typeof PAGES)[number];
/** The task open beside the coordinator chat, and the view open over it. */
export interface OpenThread {
  no: number;
  view: ThreadViewId | null;
}
/** A milestone list: its filter, the milestones opened or closed by hand (the others follow their status), and the groups showing all their finished tasks. */
export interface MilestoneListUi {
  filter: TaskFilter;
  expanded: Record<string, boolean>;
  unfolded: Record<string, boolean>;
}
/** The project home's list and the coordinator panel's are two views, each left as it was. */
export type MilestoneListId = "home" | "panel";

/** Optional fields are absent until the user chose something: the reader has the default. */
export interface ProjectUi {
  page?: ProjectPage;
  thread: OpenThread | null;
  panelOpen?: boolean;
  panelView?: PanelView;
  panelWidth?: number;
  milestones: Record<MilestoneListId, MilestoneListUi>;
  /** Parents in the task list whose subtasks are folded. */
  foldedSubs: number[];
  /** Where the employees' browser floats, and what it showed when the user left it open (null: closed). */
  browserWindow?: Rect;
  browserIcon?: Spot;
  browserOpen?: BrowserOpen | null;
  /** Requests for help the user put away (question ids, the newest last): they do not come up again. */
  browserDismissed: string[];
}
export interface BrowserOpen {
  cid: string;
  key: string;
  shape: Shape;
}
const DISMISSED_MAX = 100;

/** Only what changes: other fields, other lists and other milestones stay as they are. */
export type ProjectUiChange = Partial<Omit<ProjectUi, "milestones">> & { milestones?: Partial<Record<MilestoneListId, Partial<MilestoneListUi>>> };

const changedList = (list: MilestoneListUi, change?: Partial<MilestoneListUi>): MilestoneListUi => ({
  ...list,
  ...change,
  expanded: { ...list.expanded, ...change?.expanded },
  unfolded: { ...list.unfolded, ...change?.unfolded },
});
export const changed = (ui: ProjectUi, { milestones, ...change }: ProjectUiChange): ProjectUi => ({
  ...ui,
  ...change,
  browserDismissed: [...new Set([...ui.browserDismissed, ...(change.browserDismissed ?? [])])].slice(-DISMISSED_MAX),
  milestones: { home: changedList(ui.milestones.home, milestones?.home), panel: changedList(ui.milestones.panel, milestones?.panel) },
});

type Json = Record<string, unknown>;
const record = (v: unknown): Json => (v && typeof v === "object" && !Array.isArray(v) ? (v as Json) : {});
const isNo = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) > 0;
const flags = (v: unknown) => Object.fromEntries(Object.entries(record(v)).filter((e): e is [string, boolean] => typeof e[1] === "boolean"));

function threadOf(v: unknown): OpenThread | null {
  const { no, view } = record(v);
  return isNo(no) ? { no, view: detailViewOf(view) } : null;
}

const isNumber = (v: unknown): v is number => typeof v === "number" && Number.isFinite(v);
function spotOf(v: unknown): Spot | undefined {
  const { x, y } = record(v);
  return isNumber(x) && isNumber(y) ? { x, y } : undefined;
}
function rectOf(v: unknown): Rect | undefined {
  const at = spotOf(v);
  const { w } = record(v);
  return at && isNumber(w) ? { ...at, w } : undefined;
}
const SHAPES: readonly Shape[] = ["small", "large", "icon"];
function browserOpenOf(v: unknown): BrowserOpen | undefined {
  const { cid, key, shape } = record(v);
  return typeof cid === "string" && cid && typeof key === "string" ? { cid, key, shape: SHAPES.find((s) => s === shape) ?? "small" } : undefined;
}

function milestoneList(v: unknown): MilestoneListUi {
  const { filter, expanded, unfolded } = record(v);
  return { filter: TASK_FILTERS.find((f) => f.id === filter)?.id ?? "all", expanded: flags(expanded), unfolded: flags(unfolded) };
}

/** A stored entry, field by field: what is missing or broken is its default. */
export function parseProjectUi(raw: string | null): ProjectUi {
  let v: Json = {};
  try {
    v = record(JSON.parse(raw ?? "{}"));
  } catch {
    // not JSON: all defaults
  }
  const page = PAGES.find((p) => p === v.page);
  const lists = record(v.milestones);
  const browserWindow = rectOf(v.browserWindow);
  const browserIcon = spotOf(v.browserIcon);
  const browserOpen = browserOpenOf(v.browserOpen);
  return {
    ...(page && { page }),
    thread: threadOf(v.thread),
    ...(typeof v.panelOpen === "boolean" && { panelOpen: v.panelOpen }),
    ...(isPanelView(v.panelView) && { panelView: v.panelView }),
    ...(typeof v.panelWidth === "number" && Number.isFinite(v.panelWidth) && v.panelWidth > 0 && { panelWidth: v.panelWidth }),
    milestones: { home: milestoneList(lists.home), panel: milestoneList(lists.panel) },
    foldedSubs: Array.isArray(v.foldedSubs) ? v.foldedSubs.filter(isNo) : [],
    ...(browserWindow && { browserWindow }),
    ...(browserIcon && { browserIcon }),
    ...(browserOpen && { browserOpen }),
    browserDismissed: Array.isArray(v.browserDismissed) ? v.browserDismissed.filter((x) => typeof x === "string") : [],
  };
}

/** What visiting `path` leaves to come back to; null for a page that is not kept. The coordinator's bare address has no task open; other pages keep the one it had. */
export function visitOf(path: string): { pid: string; change: ProjectUiChange } | null {
  const [, pid, rest = ""] = /^\/projects\/([^/]+)(?:\/(.*?))?\/?$/.exec(path) ?? [];
  if (!pid || pid === "new") return null;
  if (!rest) return { pid, change: { page: "chat", thread: null } };
  const [, no, tab] = /^threads\/(\d+)(?:\/([^/]+))?$/.exec(rest) ?? [];
  if (no) return tab === "full" ? null : { pid, change: { page: "chat", thread: threadOf({ no: Number(no), view: tab }) } };
  const page = PAGES.find((p) => p === rest && p !== "chat");
  return page ? { pid, change: { page } } : null;
}

/** On the history entry of a task opened from memory, not by a link that names it: when it is gone the board just closes it. */
export const RESTORED = { restored: true };

/** The coordinator's page as it was left. Only beside the chat (`wide`) with its task: elsewhere a task is a page of its own, and landing on it would upset 返回. */
export const chatPlace = (pid: string, ui: ProjectUi, wide: boolean): RouteLocationRaw =>
  wide && ui.thread ? { path: threadPath(pid, ui.thread.no, ui.thread.view), state: RESTORED } : `/projects/${pid}`;

/** The project page the user was last on; the project home the first time. */
export function lastPlace(pid: string, ui: ProjectUi, wide: boolean): RouteLocationRaw {
  return ui.page === "chat" ? chatPlace(pid, ui, wide) : `/projects/${pid}/${ui.page ?? "overview"}`;
}
