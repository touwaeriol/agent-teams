// What the task rows of one list share (#176): the tasks picked, the menu at the pointer, the keyboard, and running an
// action on one task or many (threadBatch.ts says on which). MilestoneList provides it; the rows and TaskOverlays use it.
import { useQueryClient } from "@tanstack/vue-query";
import { computed, inject, nextTick, onBeforeUnmount, provide, ref, shallowReactive, shallowRef, watch, type ComputedRef, type InjectionKey, type Ref } from "vue";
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
import { pushOverlay } from "@/lib/overlay";
import { forgetThread } from "@/stores/projectUi";
import { appKey, inTextField } from "@/lib/shortcuts";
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
  /** The rows are on screen (not the editor in their place). */
  visible: () => boolean;
  /** The current filter keeps this task. */
  keeps: (t: ThreadView) => boolean;
  /** The list has little room: the panel, phones. */
  narrow: ComputedRef<boolean>;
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
type TaskRef = ThreadBatchResult["done"][number];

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
  const letGo = () => (selection.value = NOTHING);
  // Bumped by 取消 / Esc and by another filter or project: what was asked for before that is not used any more.
  let round = 0;
  let asking = 0;
  function clear() {
    round++;
    letGo();
  }
  /** `then` with what a request brings, unless the round is over by then. */
  async function ifStill<T>(request: Promise<T>, then: (found: T) => void) {
    const mine = round;
    asking++;
    const found = await request.finally(() => asking--);
    if (mine === round) then(found);
  }
  // A picked task that the filter no longer keeps has left the screen: it is let go (one that is only folded stays).
  watch(known, (now) => {
    const { picked: nos, anchor, base } = selection.value;
    const left = new Set([...nos].filter((no) => now.has(no) && !o.keeps(now.get(no)!)));
    if (left.size) selection.value = { picked: new Set([...nos].filter((no) => !left.has(no))), anchor, base: new Set([...base].filter((no) => !left.has(no))) };
  }, { flush: "sync" });
  const isPicked = (no: number) => selection.value.picked.has(no);
  const toggle = (no: number) => o.selectable() && (selection.value = toggleOne(selection.value, no));
  const pickMany = (nos: number[], on: boolean) => (selection.value = setMany(selection.value, nos, on));
  const pickAll = () => ifStill(o.everything(), (found) => pickMany(found.map((t) => t.no), true));

  /** A row was clicked: `touch` = by a finger (while picking it picks, as phones do). */
  function click(t: ThreadView, e: MouseEvent, touch: boolean) {
    const means = o.selectable() ? clickMeans(e, touch && picking.value) : "open";
    if (means === "open") return o.open(t.no);
    selection.value = means === "toggle" ? toggleOne(selection.value, t.no) : extendTo(selection.value, order.value, t.no);
  }
  function hold(t: ThreadView) {
    if (!o.selectable()) return;
    haptic("medium");
    toggle(t.no);
  }

  // The menu at the pointer: one task's, or (task null) that of all picked ones.
  const menu = shallowRef<{ task: ThreadView | null; at: MenuPoint } | null>(null);
  const menuNo = ref<number | null>(null);
  function openMenu(t: ThreadView | null, at: MenuPoint) {
    const many = !t || (isPicked(t.no) && picked.value.length > 1);
    menuNo.value = null; // the menu this one replaces is gone without saying so
    menu.value = { task: many ? null : t, at };
  }

  const renaming = ref<number | null>(null);
  const accepting = ref<ThreadView | null>(null);
  /** `alone`: the user chose this one task (planBatch). */
  const plan = (action: BatchAction, tasks: ThreadView[], alone: boolean) => planBatch(action, tasks, [...known.value.values()], alone);
  const planPicked = (action: BatchAction) => plan(action, picked.value, picked.value.length === 1);

  function refresh(pid: string, ids: string[]) {
    for (const queryKey of [keys.threads(pid), keys.milestones(pid), ...waitingKeys(pid), ...ids.map(keys.thread)]) void qc.invalidateQueries({ queryKey });
  }
  /** Sends the tasks, at most BATCH_MAX in a call; null when nothing was done. When a later call fails, its tasks and the rest count as skipped. */
  async function send(pid: string, action: BatchAction, tasks: TaskRef[]): Promise<ThreadBatchResult | null> {
    const sum: ThreadBatchResult = { done: [], skipped: [] };
    for (let i = 0; i < tasks.length; i += BATCH_MAX) {
      try {
        const { done, skipped } = await api.batch(pid, action, tasks.slice(i, i + BATCH_MAX).map((t) => t.id));
        sum.done.push(...done);
        sum.skipped.push(...skipped);
      } catch (e) {
        toast.error(routeMissing(e) ? $t("服务端版本过旧，还不支持在这里归档、解决任务。请先更新服务端，再试一次。") : errorText(e));
        if (!i) return null;
        sum.skipped.push(...tasks.slice(i).map(({ id, no }) => ({ id, no, code: "failed", reason: "" })));
        break;
      }
    }
    refresh(pid, sum.done.map((t) => t.id));
    return sum;
  }
  /** What the server did not do; a task that was so already (taken along with its parent, changed by someone else) is no failure. */
  function refusedIn({ done, skipped }: ThreadBatchResult): number[] {
    const changed = new Set(done.map((t) => t.id));
    return skipped.filter((t) => t.code !== "unchanged" && !changed.has(t.id)).map((t) => t.no);
  }

  /** The tasks being changed now: pressing twice does nothing more, other tasks can go on. */
  const busy = new Set<string>();
  /** Runs an action on these tasks at once (`alone`: see plan): 撤销 is the way back. It stays with the project it began in. Says whether anything changed. */
  async function act(action: BatchAction, tasks: ThreadView[], alone: boolean): Promise<boolean> {
    const pid = o.pid();
    const free = tasks.filter((t) => !busy.has(t.id));
    if (!free.length) return false;
    const p = plan(action, free, alone);
    if (!p.apply.length) {
      if (p.waiting.length) toast.info(batchDone(p, 0, 0, 0), look(pid, p.waiting));
      return false;
    }
    p.apply.forEach((t) => busy.add(t.id));
    const result = await send(pid, action, p.apply).finally(() => p.apply.forEach((t) => busy.delete(t.id)));
    if (!result) return false;
    if (action === "archive") result.done.forEach((t) => forgetThread(currentUserId(qc), pid, t.no));
    if (o.pid() === pid && p.apply.some((t) => isPicked(t.no))) letGo();
    tell(pid, p, result);
    return result.done.length > 0;
  }
  const actPicked = (action: BatchAction) => act(action, picked.value, picked.value.length === 1);

  function lookAt(pid: string, tasks: ThreadView[]) {
    if (o.pid() !== pid || !o.visible()) return;
    o.reveal(tasks);
    void nextTick(() => (selection.value = setMany(NOTHING, tasks.map((t) => t.no), true)));
  }
  const look = (pid: string, tasks: ThreadView[]): ToastAction[] => (o.selectable() ? [{ label: $t("查看"), onClick: () => lookAt(pid, tasks) }] : []);
  const SINGLE: Partial<Record<BatchAction, (no: number) => string>> = { complete: STEPS.resolve.done, archive: STEPS.archive.done, reopen: STEPS.reopen.done, unarchive: STEPS.unarchive.done };
  /** One toast for the whole batch, with 撤销 and, for what was skipped, 查看. */
  function tell(pid: string, p: BatchPlan, result: ThreadBatchResult) {
    const { done } = result;
    const refused = refusedIn(result);
    const stopped = stoppedOf(p, new Set(done.map((t) => t.no)));
    const halted = stopped.filter((t) => !atRest(t)).length;
    const back = INVERSE[p.action];
    const left = [...p.waiting, ...[...p.apply, ...p.along].filter((t) => refused.includes(t.no))];
    const undoing = back && done.length ? [{ label: $t("撤销"), onClick: () => void undo(pid, p.action, back, done, stopped) }] : [];
    const alone = done.length === 1 && !left.length && !(halted && p.action === "archive");
    const text = (alone && SINGLE[p.action]?.(done[0].no)) || batchDone(p, done.length, halted, refused.length);
    const actions = [...undoing, ...(left.length ? look(pid, left) : [])];
    if (done.length) toast.success(text, actions);
    else toast.info(text, actions);
  }
  async function undo(pid: string, action: BatchAction, back: BatchAction, tasks: TaskRef[], stopped: ThreadView[]) {
    const result = await send(pid, back, tasks);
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
    act: (action: BatchAction) => void act(action, [t], true),
    toggle: (open: boolean) => {
      if (open) menuNo.value = t.no;
      else if (menuNo.value === t.no) menuNo.value = null;
    },
  });
  const SWIPE: Record<Exclude<ThreadSwipeKey, "accept" | "pin">, BatchAction> = { resolve: "complete", archive: "archive", reopen: "reopen", unarchive: "unarchive" };
  function swipe(t: ThreadView, key: ThreadSwipeKey) {
    if (key === "accept") return void (accepting.value = t);
    void act(key === "pin" ? (t.pinned_at ? "unpin" : "pin") : SWIPE[key], [t], true);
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
    archive: (at) => void actOn("archive", at),
    complete: (at) => void actOn("complete", at),
    toggle: (at) => at !== null && toggle(at),
    down: (at) => move(at, 1, false),
    up: (at) => move(at, -1, false),
    extendDown: (at) => move(at, 1, true),
    extendUp: (at) => move(at, -1, true),
    all: () => o.selectable() && void pickAll(),
    clear,
  };
  // The focused row leaves (or moves) once its task has changed, and the focus with it: a row that is still there takes it.
  let heirs: number[] = [];
  watch(order, (now) => {
    if (!heirs.length || document.activeElement !== document.body) return;
    focusRow(heirs.find((no) => now.includes(no)) ?? null);
    heirs = [];
  }, { flush: "post" });
  async function actOn(action: BatchAction, at: number | null) {
    const focused = at === null ? undefined : known.value.get(at);
    const tasks = picking.value ? picked.value : focused ? [focused] : [];
    if (!tasks.length) return;
    // The menu shows the same key at 重新打开 of a finished task.
    const reopens = action === "complete" && tasks.length === 1 && menuItems(tasks[0]).reopen;
    const i = at === null ? -1 : order.value.indexOf(at);
    heirs = i < 0 ? [] : [...order.value.slice(i), ...order.value.slice(0, i).reverse()];
    if (!(await act(reopens ? "reopen" : action, tasks, tasks.length === 1))) heirs = [];
  }
  /** Keys that work on what is picked wherever the focus is; the others need the focus in the list. */
  const ANYWHERE: readonly TaskKey[] = ["archive", "complete", "clear"];
  /** Keys that go on while held down; the others would undo or repeat themselves. */
  const HELD: readonly TaskKey[] = ["down", "up", "extendDown", "extendUp"];
  function onKey(e: KeyboardEvent) {
    const key = taskKey(e);
    if (!key || !appKey(e) || e.defaultPrevented || inTextField(e.target) || (e.target as Element).closest?.(LAYERS)) return;
    const row = rowOf(e.target);
    const inList = e.target instanceof Element && Boolean(o.root.value?.contains(e.target));
    if (key === "clear" ? !picking.value && !asking : !(row || (inList && key === "all") || (picking.value && ANYWHERE.includes(key)))) return;
    e.preventDefault();
    if (e.repeat && !HELD.includes(key)) return;
    KEYS[key](row ? Number(row.dataset.task) : null);
  }
  const active: ComputedRef<boolean> = useSubtreeActive(o.visible);
  watch(active, (on, _was, off) => {
    if (!on) return clear();
    window.addEventListener("keydown", onKey);
    off(() => window.removeEventListener("keydown", onKey));
  }, { immediate: true });
  watch(o.pid, clear, { flush: "sync" });
  onBeforeUnmount(clear);
  // The Android back button lets go of what is picked before it goes back a page.
  watch(picking, (on, _was, off) => on && off(pushOverlay(clear)));

  const list = {
    single, narrow: o.narrow, order, known, picked, picking, menu, menuNo, renaming, accepting,
    selectable: o.selectable, isPicked, toggle, pickMany, pickAll, clear, ifStill, click, hold, openMenu, planPicked, act, actPicked, menuOn, swipe, copyLinks,
    /** A group says what it shows (null: it is gone). */
    show: (group: string, s: Shown | null) => void (s ? shown.set(group, s) : shown.delete(group)),
  };
  provide(KEY, list);
  return list;
}
