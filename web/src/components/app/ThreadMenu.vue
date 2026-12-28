<script setup lang="ts">
// The ⋯ menu of a thread, laid out like the Claude app's (icons left, shortcuts right in grey):
//   上一个 / 下一个任务 (Alt+↑ / Alt+↓; the header only, with `nav`)
//   在新窗口中打开 · 全屏打开 (with `fullHref`) · 复制链接
//   任务 / 交付物 / 成员 (with `withViews`)
//   重命名 · 置顶 / 取消置顶 · 添加提醒 ▸ (1 小时后 / 今天晚些时候 / 明天上午 9 点 / 下周一 9 点 / 自定义… / 取消提醒)
//   标记为已解决 (status done; Ctrl+Alt+Enter) or 重新打开 · 暂停 / 继续 · 归档 / 取消归档 — no confirm,
//   the toast offers 撤销 (threadLifecycle)
//   发送反馈 · 删除 (asks first)
// In a task list (`row`): 去处理 or 去验收 · 验收通过… first, 打开, then the same, 选择 before 删除, no feedback; the list runs
// 解决 / 归档 / … itself (`act`), as it does for several tasks. With `at` it opens at that point (right click), without a button.
// With `shortcuts` (the open thread's header) the keys work while the thread is shown.
import { $t } from "@/i18n";
import {
  Archive,
  ArchiveRestore,
  ArrowDown,
  ArrowUp,
  ArrowUpRight,
  BellOff,
  BellPlus,
  Bot,
  ChevronRight,
  CircleCheck,
  CircleCheckBig,
  ExternalLink,
  Link,
  Maximize2,
  MessageSquareWarning,
  MoreHorizontal,
  Package,
  Pause,
  Pencil,
  Pin,
  PinOff,
  Play,
  SquareCheck,
  RotateCcw,
  Trash2,
  Users,
} from "lucide-vue-next";
import { useQueryClient } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { threads as threadActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { currentUserId, keys, waitingKeys } from "@/api/queries";
import type { BatchAction, ThreadView } from "@/api/views";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import IconMenu from "@/components/common/IconMenu.vue";
import PointMenu, { type MenuPoint } from "@/components/common/PointMenu.vue";
import { useSubtreeActive } from "@/lib/active";
import { askNotificationPermission } from "@/lib/reminders";
import { useMountOnce } from "@/lib/mountOnce";
import { forgetThread } from "@/stores/projectUi";
import { keyLabel, threadShortcut } from "@/lib/shortcuts";
import { reminderLabel, reminderPresets } from "@/lib/threadList";
import { toast } from "@/lib/toast";
import FeedbackDialog from "./thread/FeedbackDialog.vue";
import ReminderDialog from "./thread/ReminderDialog.vue";
import { pinThread, useThreadLifecycle } from "./threadLifecycle";
import { menuItems, rowMenuItems, THREAD_VIEWS, threadFullPath, threadLink, type ThreadViewId } from "./threadMenu";

const props = defineProps<{
  thread: ThreadView;
  fullHref?: string;
  withViews?: boolean;
  /** Routes of the threads before and after this one in the list (null at an end). */
  nav?: { prev: string | null; next: string | null };
  /** Listen for Alt+↑ / Alt+↓ / Ctrl+Alt+Enter (the open thread's header). */
  shortcuts?: boolean;
  /** A task's row in a list (see above). */
  row?: boolean;
  /** 选择 is offered (the list can pick several). */
  selectable?: boolean;
  /** Open here instead of under a button; a new point opens it again. */
  at?: MenuPoint | null;
  class?: string;
  /** The trigger's look instead of the ⋯ icon button (the default slot then replaces the ⋯ icon). */
  buttonClass?: string;
}>();
const emit = defineEmits<{ deleted: []; view: [view: ThreadViewId]; rename: []; open: []; goto: []; accept: []; select: []; act: [action: BatchAction]; toggle: [open: boolean] }>();
const router = useRouter();
const qc = useQueryClient();
const forget = () => forgetThread(currentUserId(qc), props.thread.project_id, props.thread.no);
const menu = ref<{ close: () => void } | null>(null);
const confirm = ref<"delete" | null>(null);
const customReminder = ref(false);
const feedback = ref(false);
const invalidate = () => [keys.threads(props.thread.project_id), keys.thread(props.thread.id), ...waitingKeys(props.thread.project_id)];
const no = computed(() => props.thread.no);
const update = useAction((status: "paused" | "running") => threadActions.update(props.thread.id, { status }), { invalidate });
const remind = useAction((at: Date) => threadActions.remind(props.thread.id, at), {
  invalidate,
  success: (t) => $t("会在 {reminderLabel} 提醒你 #{no}", { reminderLabel: reminderLabel(t.remind_at ?? ""), no: no.value }),
});
const clearReminder = useAction(() => threadActions.clearReminder(props.thread.id), { invalidate, success: $t("已取消 #{no} 的提醒", { no: props.thread.no }) });
const life = useThreadLifecycle(() => props.thread, { archive: forget });
const remove = useAction(() => threadActions.remove(props.thread.id), {
  invalidate,
  success: $t("#{no} 已删除", { no: props.thread.no }),
  onSuccess: () => {
    forget();
    emit("deleted");
  },
});
const items = computed(() => menuItems(props.thread));
const rowItems = computed(() => (props.row ? rowMenuItems(props.thread) : null));
/** The submenu's times, from when it was last opened. */
const now = ref(new Date());
const presets = computed(() => reminderPresets(now.value));
const VIEW_ICON = { agents: Bot, deliverables: Package, members: Users } as const;
const KEYS = { prev: keyLabel("Alt+↑"), next: keyLabel("Alt+↓"), resolve: keyLabel("Ctrl+Alt+Enter") };
const ACTS: readonly string[] = ["complete", "archive", "unarchive", "reopen"] satisfies BatchAction[];

async function copyLink() {
  try {
    await navigator.clipboard.writeText(threadLink(props.thread));
    toast.success($t("已复制链接"));
  } catch {
    toast.error($t("复制失败，请从地址栏复制"));
  }
}

function setReminder(at: Date) {
  void askNotificationPermission();
  remind.mutate(at);
}

const go = (path: string | null | undefined) => path && void router.push(path);

function resolve() {
  if (items.value.complete) void life.run("resolve");
  else if (items.value.reopen) void life.run("reopen");
}

const COMMANDS: Record<string, () => void> = {
  open: () => emit("open"),
  goto: () => emit("goto"),
  accept: () => emit("accept"),
  select: () => emit("select"),
  prev: () => go(props.nav?.prev),
  next: () => go(props.nav?.next),
  window: () => window.open(threadFullPath(props.thread), "_blank", "noopener"),
  full: () => go(props.fullHref),
  copy: () => void copyLink(),
  rename: () => emit("rename"),
  pin: () => void pinThread(qc, props.thread, true),
  unpin: () => void pinThread(qc, props.thread, false),
  complete: () => void life.run("resolve"),
  reopen: () => void life.run("reopen"),
  pause: () => update.mutate("paused"),
  resume: () => update.mutate("running"),
  archive: () => void life.run("archive"),
  unarchive: () => void life.run("unarchive"),
  feedback: () => (feedback.value = true),
  delete: () => (confirm.value = "delete"),
};
function run(command: string) {
  if (command.startsWith("view:")) return emit("view", command.slice(5) as ThreadViewId);
  if (props.row && ACTS.includes(command)) return emit("act", command as BatchAction);
  COMMANDS[command]?.();
}

/** A pick in the 添加提醒 submenu; the parent menu closes too. */
function pickReminder(command: string) {
  menu.value?.close();
  if (command === "custom") return void (customReminder.value = true);
  if (command === "clear") return clearReminder.mutate();
  const preset = reminderPresets(new Date()).find((p) => p.id === command);
  if (preset) setReminder(preset.at);
}

/** The delete confirm is mounted the first time it is asked for (a list has a menu per row). */
const confirming = useMountOnce(() => confirm.value !== null);

const SHORTCUT: Record<string, () => void> = { prev: () => go(props.nav?.prev), next: () => go(props.nav?.next), resolve };
function onKey(e: KeyboardEvent) {
  const which = threadShortcut(e);
  if (!which || confirm.value) return;
  e.preventDefault();
  e.stopPropagation();
  if (e.repeat && which === "resolve") return; // held down it would solve and reopen in turn
  SHORTCUT[which]();
}
const shortcutsActive = useSubtreeActive(() => Boolean(props.shortcuts));
watch(
  shortcutsActive,
  (on, _prev, onCleanup) => {
    if (!on) return;
    window.addEventListener("keydown", onKey, true);
    onCleanup(() => window.removeEventListener("keydown", onKey, true));
  },
  { immediate: true },
);

defineExpose({ resolve });
</script>

<template>
  <component
    :is="at === undefined ? IconMenu : PointMenu"
    ref="menu"
    :label="$t('任务 #{no} 的操作', { no: thread.no })"
    :popper-class="row ? 'at-task-menu w-64' : 'w-64'"
    v-bind="at === undefined ? { class: props.class, buttonClass } : { at, onOpen: (v: boolean) => emit('toggle', v) }"
    @command="run"
  >
    <slot><MoreHorizontal :stroke-width="1.8" /></slot>
    <template #menu>
      <!-- Read-only lines above the commands (the phone header's node status). -->
      <slot name="info" />
      <template v-if="nav">
        <el-dropdown-item command="prev" :disabled="!nav.prev"><ArrowUp /> {{ $t("上一个任务") }}<kbd class="at-kbd">{{ KEYS.prev }}</kbd></el-dropdown-item>
        <el-dropdown-item command="next" :disabled="!nav.next"><ArrowDown /> {{ $t("下一个任务") }}<kbd class="at-kbd">{{ KEYS.next }}</kbd></el-dropdown-item>
      </template>
      <template v-if="rowItems">
        <el-dropdown-item v-if="rowItems.decide" command="goto"><ArrowUpRight /> {{ $t("去处理") }}</el-dropdown-item>
        <el-dropdown-item v-if="rowItems.review" command="goto"><ArrowUpRight /> {{ $t("去验收") }}</el-dropdown-item>
        <el-dropdown-item v-if="rowItems.review" command="accept"><CircleCheckBig /> {{ $t("验收通过…") }}</el-dropdown-item>
        <el-dropdown-item command="open" :divided="rowItems.decide || rowItems.review"><Maximize2 /> {{ $t("打开") }}<kbd class="at-kbd">Enter</kbd></el-dropdown-item>
      </template>
      <el-dropdown-item command="window" :divided="Boolean(nav || $slots.info)"><ExternalLink /> {{ $t("在新窗口中打开") }}</el-dropdown-item>
      <el-dropdown-item v-if="fullHref" command="full"><Maximize2 /> {{ $t("全屏打开") }}</el-dropdown-item>
      <el-dropdown-item command="copy"><Link /> {{ $t("复制链接") }}</el-dropdown-item>
      <template v-if="withViews">
        <el-dropdown-item v-for="([id, label], i) in THREAD_VIEWS" :key="id" :command="`view:${id}`" :divided="i === 0"><component :is="VIEW_ICON[id]" /> {{ label }}</el-dropdown-item>
      </template>
      <el-dropdown-item command="rename" divided><Pencil /> {{ $t("重命名") }}</el-dropdown-item>
      <el-dropdown-item v-if="items.pin" command="pin"><Pin /> {{ $t("置顶") }}</el-dropdown-item>
      <el-dropdown-item v-if="items.unpin" command="unpin"><PinOff /> {{ $t("取消置顶") }}</el-dropdown-item>
      <li v-if="items.remind" role="none" class="at-submenu">
        <el-dropdown trigger="hover" placement="left-start" popper-class="at-menu w-60" :show-arrow="false" :show-timeout="80" @command="pickReminder" @visible-change="(v: boolean) => v && (now = new Date())">
          <span role="menuitem" tabindex="-1" class="el-dropdown-menu__item w-full" data-submenu="reminder">
            <BellPlus /> {{ thread.remind_at ? $t("修改提醒") : $t("添加提醒") }}
            <span v-if="thread.remind_at" class="at-kbd">{{ reminderLabel(thread.remind_at) }}</span>
            <ChevronRight :class="thread.remind_at ? '!ml-1' : 'ml-auto'" class="text-muted-foreground" />
          </span>
          <template #dropdown>
            <el-dropdown-menu :aria-label="$t('添加提醒')">
              <el-dropdown-item v-for="p in presets" :key="p.id" :command="p.id">{{ p.label }}<span class="at-kbd">{{ reminderLabel(p.at.toISOString()) }}</span></el-dropdown-item>
              <el-dropdown-item command="custom" divided>{{ $t("自定义…") }}</el-dropdown-item>
              <el-dropdown-item v-if="items.clearReminder" command="clear" divided><BellOff /> {{ thread.remind_at ? $t("取消提醒") : $t("清除提醒") }}</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </li>
      <el-dropdown-item v-if="items.complete" command="complete" divided><CircleCheck /> {{ $t("标记为已解决") }}<kbd class="at-kbd">{{ KEYS.resolve }}</kbd></el-dropdown-item>
      <el-dropdown-item v-if="items.reopen" command="reopen" divided><RotateCcw /> {{ $t("重新打开") }}<kbd class="at-kbd">{{ KEYS.resolve }}</kbd></el-dropdown-item>
      <el-dropdown-item v-if="items.pause" command="pause" :divided="!items.complete && !items.reopen"><Pause /> {{ $t("暂停") }}</el-dropdown-item>
      <el-dropdown-item v-if="items.resume" command="resume"><Play /> {{ $t("继续") }}</el-dropdown-item>
      <el-dropdown-item v-if="items.archive" command="archive" :divided="!items.complete && !items.reopen && !items.pause"><Archive /> {{ $t("归档") }}<kbd v-if="row" class="at-kbd">E</kbd></el-dropdown-item>
      <el-dropdown-item v-if="items.unarchive" command="unarchive" divided><ArchiveRestore /> {{ $t("取消归档") }}</el-dropdown-item>
      <el-dropdown-item v-if="row && selectable" command="select" divided><SquareCheck /> {{ $t("选择") }}<kbd class="at-kbd">X</kbd></el-dropdown-item>
      <el-dropdown-item v-if="!row" command="feedback" divided><MessageSquareWarning /> {{ $t("发送反馈") }}</el-dropdown-item>
      <el-dropdown-item command="delete" :divided="row" class="is-destructive"><Trash2 /> {{ $t("删除") }}</el-dropdown-item>
    </template>
  </component>
  <template v-if="confirming">
    <ConfirmAction
      :open="confirm === 'delete'"
      :title="$t('删除 #{no} {title}？', { no: thread.no, title: thread.title })"
      :description="$t('会关掉员工的会话、停掉没做完的工作、删掉节点上的工作目录（包括未推送的改动）和成员分支，对话、工作和审批记录一并删除，不能恢复。它做的交付物会留在资料库里。')"
      :confirm-label="$t('删除')"
      @update:open="(o) => (confirm = o ? 'delete' : null)"
      @confirm="remove.mutate()"
    />
  </template>
  <ReminderDialog v-if="customReminder" v-model:open="customReminder" :thread="thread" @pick="setReminder" />
  <FeedbackDialog v-if="feedback" v-model:open="feedback" :thread="thread" />
</template>
