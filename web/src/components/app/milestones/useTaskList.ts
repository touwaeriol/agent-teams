// What the task rows of one list share (#176): the tasks picked, the menu at the pointer, the keyboard, and running an
// action on one task or many (threadBatch.ts says on which). MilestoneList provides it; the rows and TaskOverlays use it.
import { useQueryClient } from "@tanstack/vue-query";
import { computed, inject, nextTick, provide, ref, shallowReactive, shallowRef, watch, type ComputedRef, type InjectionKey, type Ref } from "vue";
import { useRouter } from "vue-router";
import { threads as api } from "@/api/actions";
import { errorText } from "@/api/mutations";
import { currentUserId, keys, waitingKeys } from "@/api/queries";
import type { ThreadView, WaitingItem } from "@/api/views";
import { batchConfirm, batchDone, INVERSE, planBatch, type BatchAction, type BatchConfirm, type BatchPlan } from "@/components/app/threadBatch";
import { STEPS } from "@/components/app/threadLifecycle";
import { menuItems, threadLink } from "@/components/app/threadMenu";
import type { ThreadSwipeKey } from "@/components/app/threadSwipe";
import type { MenuPoint } from "@/components/common/PointMenu.vue";
import { useSingleColumn } from "@/components/shell/nav";
import { $t } from "@/i18n";
import { useSubtreeActive } from "@/lib/active";
import { haptic } from "@/lib/haptics";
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
  const asking = shallowRef<{ plan: BatchPlan; text: BatchConfirm } | null>(null);
  const plan = (action: BatchAction, tasks: ThreadView[]) => planBatch(action, tasks, [...known.value.values()]);

  /** Runs an action on these tasks, asking first when it stops unfinished work (`always`: in any case). */
  function act(action: BatchAction, tasks: ThreadView[], always = false) {
    const p = plan(action, tasks);
    const text = batchConfirm(p, always);
    if (text) asking.value = { plan: p, text };
    else void run(p);
  }

  function refresh(ids: string[]) {
    const pid = o.pid();
    for (const queryKey of [keys.threads(pid), keys.milestones(pid), ...waitingKeys(pid), ...ids.map(keys.thread)]) void qc.invalidateQueries({ queryKey });
  }
  async function send(action: BatchAction, ids: string[]) {
    try {
      const result = await api.batch(o.pid(), action, ids);
      refresh(result.done.map((t) => t.id));
      return result;
    } catch (e) {
      toast.error(errorText(e));
      return null;
    }
  }

  let busy = false;
  async function run(p: BatchPlan) {
    if (busy) return;
    if (!p.apply.length) return void (p.waiting.length && toast.info(batchDone(p.action, 0, p.waiting, 0), look(p.waiting)));
    busy = true;
    const result = await send(p.action, p.apply.map((t) => t.id)).finally(() => (busy = false));
    if (!result) return;
    if (p.action === "archive") result.done.forEach((t) => forgetThread(currentUserId(qc), o.pid(), t.no));
    if (p.apply.some((t) => isPicked(t.no))) clear();
    tell(p, result.done, result.skipped.map((t) => t.no));
  }

  const look = (tasks: ThreadView[]): ToastAction => ({ label: $t("查看"), onClick: () => (o.reveal(tasks), void nextTick(() => (selection.value = setMany(NOTHING, tasks.map((t) => t.no), true)))) });
  const SINGLE: Partial<Record<BatchAction, (no: number) => string>> = { complete: STEPS.resolve.done, archive: STEPS.archive.done, reopen: STEPS.reopen.done, unarchive: STEPS.unarchive.done };
  /** One toast for the whole batch, with 撤销 and, for what was skipped, 查看. */
  function tell(p: BatchPlan, done: { id: string; no: number }[], refused: number[]) {
    const back = INVERSE[p.action];
    const left = [...p.waiting, ...refused.flatMap((no) => known.value.get(no) ?? [])];
    const actions: ToastAction[] = [
      ...(back && done.length ? [{ label: $t("撤销"), onClick: () => void undo(back, done.map((t) => t.id)) }] : []),
      ...(left.length && o.selectable() ? [look(left)] : []),
    ];
    const one = done.length === 1 && !left.length ? SINGLE[p.action]?.(done[0].no) : undefined;
    const text = one ?? batchDone(p.action, done.length, p.waiting, refused.length);
    if (done.length) toast.success(text, actions);
    else toast.info(text, actions);
  }
  async function undo(action: BatchAction, ids: string[]) {
    const result = await send(action, ids);
    if (!result) return;
    if (result.skipped.length) toast.info(batchDone(action, result.done.length, [], result.skipped.length));
    else toast.success($t("已撤销"));
  }

  const waitingUrl = (t: ThreadView) => o.waiting().get(t.no)?.url || `/projects/${t.project_id}/threads/${t.no}`;
  /** What a row's menu asks of the list, for v-on. */
  const menuOn = (t: ThreadView) => ({
    open: () => o.open(t.no),
    goto: () => void router.push(waitingUrl(t)),
    accept: () => (accepting.value = t),
    select: () => toggle(t.no),
    rename: () => (renaming.value = t.no),
    act: (action: BatchAction) => act(action, [t]),
    toggle: (open: boolean) => (menuNo.value = open ? t.no : null),
  });
  const SWIPE: Record<Exclude<ThreadSwipeKey, "accept" | "pin">, BatchAction> = { resolve: "complete", archive: "archive", reopen: "reopen", unarchive: "unarchive" };
  function swipe(t: ThreadView, key: ThreadSwipeKey) {
    if (key === "accept") return void (accepting.value = t);
    act(key === "pin" ? (t.pinned_at ? "unpin" : "pin") : SWIPE[key], [t]);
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
    act(reopens ? "reopen" : action, tasks);
  }
  /** Keys that work on what is picked wherever the focus is; the others need the focus in the list. */
  const ANYWHERE: readonly TaskKey[] = ["archive", "complete", "clear"];
  function onKey(e: KeyboardEvent) {
    const key = taskKey(e);
    if (!key || e.defaultPrevented || inTextField(e.target) || (e.target as Element).closest?.(LAYERS) || asking.value) return;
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
    single, order, known, picked, picking, menu, menuNo, renaming, accepting, asking,
    selectable: o.selectable, isPicked, toggle, pickMany, pickAll, clear, click, hold, openMenu, plan, act, run, menuOn, swipe, copyLinks,
    /** A group says what it shows (null: it is gone). */
    show: (group: string, s: Shown | null) => void (s ? shown.set(group, s) : shown.delete(group)),
  };
  provide(KEY, list);
  return list;
}
