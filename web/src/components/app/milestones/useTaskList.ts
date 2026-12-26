// What the task rows of one list share (#176): the tasks picked, the menu at the pointer, the keyboard, and running an
// action on one task or many (threadBatch.ts says on which). MilestoneList provides it; the rows and TaskOverlays use it.
import { useQueryClient } from "@tanstack/vue-query";
import { computed, inject, nextTick, provide, ref, shallowReactive, shallowRef, watch, type ComputedRef, type InjectionKey, type Ref } from "vue";
import { useRouter } from "vue-router";
import { threads as api } from "@/api/actions";
import { errorText } from "@/api/mutations";
import { currentUserId, keys, waitingKeys } from "@/api/queries";
import type { BatchAction, ThreadBatchResult, ThreadView, WaitingItem } from "@/api/views";
import { atRest, batchDone, batchUndone, INVERSE, planBatch, stoppedOf, type BatchPlan } from "@/components/app/threadBatch";
import { STEPS } from "@/components/app/threadLifecycle";
import { menuItems, threadLink } from "@/components/app/threadMenu";
import type { ThreadSwipeKey } from "@/components/app/threadSwipe";
import type { MenuPoint } from "@/components/common/PointMenu.vue";
import { useSingleColumn } from "@/components/shell/nav";
import { $t } from "@/i18n";
import { useSubtreeActive } from "@/lib/active";
import { haptic } from "@/lib/haptics";
import { routeMissing } from "@/lib/oldServer";
import { forgetThread } from "@/lib/recentNav";
import { inTextField } from "@/lib/shortcuts";
import { toast, type ToastAction } from "@/lib/toast";
import { clickMeans, extendTo, NOTHING, setMany, stepFrom, taskKey, toggleOne, type Selection, type TaskKey } from "./taskSelect";

/** A milestone's tasks: all of them as far as they were fetched, and the rows on screen in order. */
interface Shown {
  all: ThreadView[];
  rows: ThreadView[];
}

interface Options {
  pid: () => string;
  /** The tasks the page has. */
  threads: () => ThreadView[];
  waiting: () => Map<number, WaitingItem>;
  /** Several can be picked (the home; not the narrow panel). */
  selectable: () => boolean;
  /** The groups in the list's order, by the key they show() under. */
  groups: () => string[];
  /** Every task the current filter keeps, fetched when the page left them out. */
  everything: () => Promise<ThreadView[]>;
  /** Makes these tasks visible (a filter that hides them, a closed milestone). */
  reveal: (tasks: ThreadView[]) => void;
  /** The list's element. */
  root: Ref<HTMLElement | null>;
  open: (no: number) => void;
}

export type TaskList = ReturnType<typeof provideTaskList>;
const KEY: InjectionKey<TaskList> = Symbol("task-list");
export const useTaskList = (): TaskList => inject(KEY)!;

/** The most ids one call takes. */
const BATCH_MAX = 200;

/** Keys pressed in a dialog or a menu are theirs. */
const LAYERS = "[role=dialog], [role=alertdialog], [role=menu]";

export function provideTaskList(o: Options) {
  const qc = useQueryClient();
  const router = useRouter();
  const single = useSingleColumn();

  const shown = shallowReactive(new Map<string, Shown>());
  const order = computed(() => o.groups().flatMap((g) => shown.get(g)?.rows.map((t) => t.no) ?? []));
  const known = computed(() => new Map([...o.threads(), ...[...shown.values()].flatMap((s) => s.all)].map((t) => [t.no, t])));

  const selection = shallowRef<Selection>(NOTHING);
  const picked = computed(() => [...selection.value.picked].flatMap((no) => known.value.get(no) ?? []));
  const picking = computed(() => picked.value.length > 0);
  const clear = () => (selection.value = NOTHING);
  const isPicked = (no: number) => selection.value.picked.has(no);
  const toggle = (no: number) => o.selectable() && (selection.value = toggleOne(selection.value, no));
  const pickMany = (nos: number[], on: boolean) => (selection.value = setMany(selection.value, nos, on));
  const pickAll = async () => pickMany((await o.everything()).map((t) => t.no), true);

  /** A row was clicked: `touch` = by a finger (while picking it picks, as phones do). */
  function click(t: ThreadView, e: MouseEvent, touch: boolean) {
    const means = o.selectable() ? clickMeans(e, touch && picking.value) : "open";
    if (means === "open") return o.open(t.no);
    selection.value = means === "toggle" ? toggleOne(selection.value, t.no) : extendTo(selection.value, order.value, t.no);
  }
  function hold(t: ThreadView) {
    if (!o.selectable() || picking.value) return;
    haptic("medium");
    toggle(t.no);
  }

  // The menu at the pointer: one task's, or (task null) that of all picked ones.
  const menu = shallowRef<{ task: ThreadView | null; at: MenuPoint } | null>(null);
  const menuNo = ref<number | null>(null);
  function openMenu(t: ThreadView | null, at: MenuPoint) {
    const many = !t || (isPicked(t.no) && picked.value.length > 1);
    menu.value = { task: many ? null : t, at };
  }

  const renaming = ref<number | null>(null);
  const accepting = ref<ThreadView | null>(null);
  const plan = (action: BatchAction, tasks: ThreadView[]) => planBatch(action, tasks, [...known.value.values()]);

  function refresh(ids: string[]) {
    const pid = o.pid();
    for (const queryKey of [keys.threads(pid), keys.milestones(pid), ...waitingKeys(pid), ...ids.map(keys.thread)]) void qc.invalidateQueries({ queryKey });
  }
  const numberOf = (id: string) => [...known.value.values()].find((t) => t.id === id)?.no ?? 0;
  /** Sends the ids, at most BATCH_MAX in a call; null when nothing was done. When a later call fails, its tasks and the rest count as skipped. */
  async function send(action: BatchAction, ids: string[]): Promise<ThreadBatchResult | null> {
    const sum: ThreadBatchResult = { done: [], skipped: [] };
    for (let i = 0; i < ids.length; i += BATCH_MAX) {
      try {
        const { done, skipped } = await api.batch(o.pid(), action, ids.slice(i, i + BATCH_MAX));
        sum.done.push(...done);
        sum.skipped.push(...skipped);
      } catch (e) {
        toast.error(routeMissing(e) ? $t("服务端版本过旧，还不支持在这里归档、解决任务。请先更新服务端，再试一次。") : errorText(e));
        if (!i) return null;
        sum.skipped.push(...ids.slice(i).map((id) => ({ id, no: numberOf(id), code: "failed", reason: "" })));
        break;
      }
    }
    refresh(sum.done.map((t) => t.id));
    return sum;
  }
  /** What the server did not do; a task that was so already (taken along with its parent, changed by someone else) is no failure. */
  function refusedIn({ done, skipped }: ThreadBatchResult): number[] {
    const changed = new Set(done.map((t) => t.id));
    return skipped.filter((t) => t.code !== "unchanged" && !changed.has(t.id)).map((t) => t.no);
  }

  let busy = false;
  /** Runs an action on these tasks at once: 撤销 is the way back. */
  async function act(action: BatchAction, tasks: ThreadView[]) {
    if (busy) return;
    const p = plan(action, tasks);
    if (!p.apply.length) return void (p.waiting.length && toast.info(batchDone(p, 0, 0, 0), look(p.waiting)));
    busy = true;
    const result = await send(action, p.apply.map((t) => t.id)).finally(() => (busy = false));
    if (!result) return;
    if (action === "archive") result.done.forEach((t) => forgetThread(currentUserId(qc), o.pid(), t.no));
    if (p.apply.some((t) => isPicked(t.no))) clear();
    tell(p, result);
  }

  const look = (tasks: ThreadView[]): ToastAction[] =>
    o.selectable() ? [{ label: $t("查看"), onClick: () => (o.reveal(tasks), void nextTick(() => (selection.value = setMany(NOTHING, tasks.map((t) => t.no), true)))) }] : [];
  const SINGLE: Partial<Record<BatchAction, (no: number) => string>> = { complete: STEPS.resolve.done, archive: STEPS.archive.done, reopen: STEPS.reopen.done, unarchive: STEPS.unarchive.done };
  /** One toast for the whole batch, with 撤销 and, for what was skipped, 查看. */
  function tell(p: BatchPlan, result: ThreadBatchResult) {
    const { done } = result;
    const refused = refusedIn(result);
    const stopped = stoppedOf(p, new Set(done.map((t) => t.no)));
    const halted = stopped.filter((t) => !atRest(t)).length;
    const back = INVERSE[p.action];
    const left = [...p.waiting, ...refused.flatMap((no) => known.value.get(no) ?? [])];
    const undoing = back && done.length ? [{ label: $t("撤销"), onClick: () => void undo(p.action, back, done.map((t) => t.id), stopped) }] : [];
    const alone = done.length === 1 && !left.length && !(halted && p.action === "archive");
    const text = (alone && SINGLE[p.action]?.(done[0].no)) || batchDone(p, done.length, halted, refused.length);
    const actions = [...undoing, ...(left.length ? look(left) : [])];
    if (done.length) toast.success(text, actions);
    else toast.info(text, actions);
  }
  async function undo(action: BatchAction, back: BatchAction, ids: string[], stopped: ThreadView[]) {
    const result = await send(back, ids);
    if (!result) return;
    const returned = new Set(result.done.map((t) => t.no));
    const text = batchUndone(action, returned.size, stopped.filter((t) => returned.has(t.no)), refusedIn(result).length);
    if (returned.size) toast.success(text);
    else toast.info(text);
  }

  const waitingUrl = (t: ThreadView) => o.waiting().get(t.no)?.url || `/projects/${t.project_id}/threads/${t.no}`;
  /** What a row's menu asks of the list, for v-on. */
  const menuOn = (t: ThreadView) => ({
    open: () => o.open(t.no),
    goto: () => void router.push(waitingUrl(t)),
    accept: () => (accepting.value = t),
    select: () => toggle(t.no),
    rename: () => (renaming.value = t.no),
    act: (action: BatchAction) => void act(action, [t]),
    toggle: (open: boolean) => (menuNo.value = open ? t.no : null),
  });
  const SWIPE: Record<Exclude<ThreadSwipeKey, "accept" | "pin">, BatchAction> = { resolve: "complete", archive: "archive", reopen: "reopen", unarchive: "unarchive" };
  function swipe(t: ThreadView, key: ThreadSwipeKey) {
    if (key === "accept") return void (accepting.value = t);
    void act(key === "pin" ? (t.pinned_at ? "unpin" : "pin") : SWIPE[key], [t]);
  }
  async function copyLinks(tasks: ThreadView[]) {
    try {
      await navigator.clipboard.writeText(tasks.map((t) => threadLink(t)).join("\n"));
      toast.success(tasks.length > 1 ? $t("已复制 {n} 个链接", { n: tasks.length }) : $t("已复制链接"));
    } catch {
      toast.error($t("复制失败，请从地址栏复制"));
    }
  }

  // The keyboard: on the row with the focus, or on the picked tasks wherever the focus is.
  const rowOf = (el: EventTarget | null) => (el instanceof Element && o.root.value?.contains(el) ? el.closest<HTMLElement>("[data-task]") : null);
  const focusRow = (no: number | null) => no !== null && o.root.value?.querySelector<HTMLElement>(`[data-task-row="${no}"]`)?.focus();
  function move(from: number | null, by: 1 | -1, extend: boolean) {
    const to = stepFrom(order.value, from, by);
    if (to === null) return;
    if (extend && o.selectable()) {
      const s = selection.value.anchor === null && from !== null ? { ...selection.value, anchor: from } : selection.value;
      selection.value = extendTo(s, order.value, to);
    }
    focusRow(to);
  }
  const KEYS: Record<TaskKey, (at: number | null) => void> = {
    archive: (at) => actOn("archive", at),
    complete: (at) => actOn("complete", at),
    toggle: (at) => at !== null && toggle(at),
    down: (at) => move(at, 1, false),
    up: (at) => move(at, -1, false),
    extendDown: (at) => move(at, 1, true),
    extendUp: (at) => move(at, -1, true),
    all: () => o.selectable() && void pickAll(),
    clear,
  };
  function actOn(action: BatchAction, at: number | null) {
    const focused = at === null ? undefined : known.value.get(at);
    const tasks = picking.value ? picked.value : focused ? [focused] : [];
    if (!tasks.length) return;
    // The menu shows the same key at 重新打开 of a finished task.
    const reopens = action === "complete" && tasks.length === 1 && menuItems(tasks[0]).reopen;
    void act(reopens ? "reopen" : action, tasks);
  }
  /** Keys that work on what is picked wherever the focus is; the others need the focus in the list. */
  const ANYWHERE: readonly TaskKey[] = ["archive", "complete", "clear"];
  function onKey(e: KeyboardEvent) {
    const key = taskKey(e);
    if (!key || e.defaultPrevented || inTextField(e.target) || (e.target as Element).closest?.(LAYERS)) return;
    const row = rowOf(e.target);
    const inList = e.target instanceof Element && Boolean(o.root.value?.contains(e.target));
    if (key === "clear" ? !picking.value : !(row || (inList && key === "all") || (picking.value && ANYWHERE.includes(key)))) return;
    e.preventDefault();
    KEYS[key](row ? Number(row.dataset.task) : null);
  }
  const active: ComputedRef<boolean> = useSubtreeActive();
  watch(active, (on, _was, off) => {
    if (!on) return clear();
    window.addEventListener("keydown", onKey);
    off(() => window.removeEventListener("keydown", onKey));
  }, { immediate: true });
  watch(o.pid, clear);

  const list = {
    single, order, known, picked, picking, menu, menuNo, renaming, accepting,
    selectable: o.selectable, isPicked, toggle, pickMany, pickAll, clear, click, hold, openMenu, plan, act, menuOn, swipe, copyLinks,
    /** A group says what it shows (null: it is gone). */
    show: (group: string, s: Shown | null) => void (s ? shown.set(group, s) : shown.delete(group)),
  };
  provide(KEY, list);
  return list;
}
