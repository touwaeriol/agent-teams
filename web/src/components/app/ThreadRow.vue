<script setup lang="ts">
// One row of the panel list. Rich (等你处理 / 进行中): mark, "#N 标题" (PR icon when it opened
// one), the node icon and last activity on the right (⋯ menu on hover, beside it on touch screens), a grey one-line
// progress, then small tags: plan "2/7" and "N 个交付物" (opens the thread's deliverables), and
// the step being worked on (one line); with cards waiting on the user, 「去处理 · N」 leads to the
// newest of them (?card=), a link of its own beside the tags, not inside the row's button. The "2/7" tag is a button that unfolds the whole plan
// as a checklist card under the row.
// Compact (已暂停 / 已完成 / 已归档): mark, title and time on one short line.
// A pin marks a pinned thread; "提醒" a reminder that fired, "提醒 明天 09:00" one still to come.
// A subthread under its parent is indented; one whose parent is elsewhere says "#n 的子任务";
// a parent with subthreads right under it gets a "n 个子任务" toggle that folds them.
import { $t } from "@/i18n";
import { ArrowUp, Bell, ChevronDown, CornerDownRight, GitPullRequest, ListChecks, Package, Pin } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import { usePrefetchThread } from "@/api/prefetch";
import type { QuestionView, ThreadView } from "@/api/views";
import { useSingleColumn } from "@/components/shell/nav";
import { ctxThread } from "@/lib/contextAttrs";
import { cardLink, landingCard } from "@/lib/pending";
import { threadTip } from "@/lib/titles";
import { cn } from "@/lib/utils";
import { currentStep, deliverableCount, lastActivity, mainProgress, MARK_LABEL, reminderLabel, shortAgo, type RowMark, type RowNest } from "@/lib/threadList";
import PlanChecklist from "./plan/PlanChecklist.vue";
import NodeStatus from "./NodeStatus.vue";
import InlineTitle from "@/components/common/InlineTitle.vue";
import { useRenameThread } from "./rename";
import ThreadMark from "./ThreadMark.vue";
import ThreadMenu from "./ThreadMenu.vue";

const props = defineProps<{ thread: ThreadView; line: string; menu: boolean; mark: RowMark; now: number; compact?: boolean; nest?: RowNest; subsFolded?: boolean; cards?: QuestionView[]; selected?: boolean }>();
const emit = defineEmits<{ open: [no: number]; toggleSubs: [] }>();
const at = computed(() => lastActivity(props.thread));
const ago = computed(() => shortAgo(at.value, props.now));
const tip = computed(() => threadTip(props.thread, MARK_LABEL[props.mark], at.value, props.line || undefined));
const renaming = ref(false);
const rename = useRenameThread(() => props.thread);
const reminder = computed(() => (props.thread.remind_at ? $t("提醒 {reminderLabel}", { reminderLabel: reminderLabel(props.thread.remind_at, props.now) }) : ""));
const progress = computed(() => mainProgress(props.thread));
const delivered = computed(() => deliverableCount(props.thread));
const step = computed(() => currentStep(props.thread.main_tasks));
const planOpen = ref(false);
/** 去处理: the newest waiting card, and how many wait in this thread. */
const landing = computed(() => landingCard(props.cards));
const prefetch = usePrefetchThread(() => props.thread.id);
/** Not the `single:` variant: on phones the list is in a sheet, outside the shell's [data-single]. */
const single = useSingleColumn();
const TAG = "inline-flex h-5 items-center gap-1 rounded-md border bg-panel px-1.5 text-[11px] leading-none text-muted-foreground";
</script>

<template>
  <div
    :class="cn('group -mx-2 rounded-lg hover:bg-background', compact && 'rounded-md', nest?.nested && 'ml-3', selected && 'bg-accent hover:bg-accent')"
    data-row=""
    :aria-current="selected ? 'page' : undefined"
    v-bind="ctxThread(thread)"
    v-on="prefetch"
    :data-compact="compact ? '' : undefined"
    :data-subthread="thread.parent_no ?? undefined"
  >
    <div :class="cn('flex', compact ? 'items-center' : 'items-start')">
      <CornerDownRight v-if="nest?.nested" aria-hidden="true" :class="cn('ml-1 size-3.5 shrink-0 text-[#B7B3AA]', compact ? '' : 'mt-2.5')" :stroke-width="1.8" />
      <div v-if="renaming" :class="cn('flex min-w-0 flex-1 items-center gap-2.5 pl-2 pr-1', compact ? 'py-0.5' : 'py-1')">
        <ThreadMark :thread="thread" :mark="mark" />
        <InlineTitle :value="thread.title" :label="$t('重命名 #{no}', { no: thread.no })" @save="rename.mutate" @done="renaming = false" />
      </div>
      <button v-else-if="compact" type="button" class="flex h-8 min-w-0 flex-1 items-center gap-2.5 pl-2 pr-1 text-left" :title="tip" @click="emit('open', thread.no)">
        <ThreadMark :thread="thread" :mark="mark" class="!mt-0" />
        <Pin v-if="thread.pinned_at" class="size-3 shrink-0 rotate-45 text-muted-foreground" :stroke-width="2" :aria-label="$t('已置顶')" />
        <span :class="cn('truncate text-[13px]', mark === 'archived' || mark === 'done' ? 'text-foreground/70' : 'text-foreground/85')">#{{ thread.no }} {{ thread.title }}</span>
        <span v-if="nest?.parentElsewhere" class="shrink-0 text-[11px] text-muted-foreground" data-parent-tag="">{{ $t("#{parentElsewhere} 的子任务", { parentElsewhere: nest.parentElsewhere }) }}</span>
        <Bell v-if="thread.remind_at" class="size-3 shrink-0 text-muted-foreground" :stroke-width="1.8" :aria-label="reminder" data-reminder="" />
      </button>
      <button v-else type="button" :class="cn('flex min-w-0 flex-1 gap-2.5 pl-2 pr-1 text-left', single ? 'py-1.5' : 'py-2')" :title="tip" @click="emit('open', thread.no)">
        <ThreadMark :thread="thread" :mark="mark" />
        <span class="flex min-w-0 flex-1 flex-col gap-[3px]">
          <span :class="cn('flex min-w-0 gap-1.5 text-sm font-medium', single ? 'items-start' : 'items-center')">
            <Pin v-if="thread.pinned_at" :class="cn('size-3 shrink-0 rotate-45 text-muted-foreground', single && 'mt-1')" :stroke-width="2" :aria-label="$t('已置顶')" />
            <span :class="single ? 'at-wrap line-clamp-2 leading-[19px]' : 'truncate'" data-row-title="">#{{ thread.no }} {{ thread.title }}</span>
            <span v-if="nest?.parentElsewhere" class="shrink-0 text-[11px] font-normal text-muted-foreground" data-parent-tag="">{{ $t("#{parentElsewhere} 的子任务", { parentElsewhere: nest.parentElsewhere }) }}</span>
            <GitPullRequest v-if="thread.pr_number" :class="cn('size-3.5 shrink-0 text-muted-foreground', single && 'mt-0.5')" :stroke-width="1.8" :aria-label="$t('有 PR')" />
            <span v-if="thread.reminded_at" :class="cn('inline-flex shrink-0 items-center gap-0.5 rounded bg-warn/10 px-1 text-[11px] font-medium leading-4 text-warn', single && 'mt-0.5')">
              <Bell class="size-2.5" :stroke-width="2.2" />{{ $t("提醒") }}
            </span>
          </span>
          <span v-if="line" class="truncate text-xs leading-[18px] text-muted-foreground">{{ line }}</span>
          <span v-if="reminder" class="flex items-center gap-1 text-xs leading-[18px] text-muted-foreground" data-reminder="">
            <Bell class="size-3 shrink-0" :stroke-width="1.8" />{{ reminder }}
          </span>
        </span>
      </button>
      <span :class="cn('relative flex shrink-0 items-center justify-end gap-2 pr-2', compact ? 'h-8 min-w-12' : ['min-w-14', single ? 'h-8' : 'h-9'])">
        <span class="flex items-center gap-2 group-focus-within:invisible group-hover:invisible touch:group-focus-within:visible">
          <NodeStatus v-if="!compact" :thread="thread" :size="13" />
          <time :datetime="at" :title="new Date(at).toLocaleString('zh-CN')" class="text-xs text-muted-foreground">{{ ago }}</time>
        </span>
        <ThreadMenu
          v-if="menu"
          :thread="thread"
          :class="cn('absolute right-0.5 opacity-0 focus-visible:opacity-100 group-focus-within:opacity-100 group-hover:opacity-100 has-[[aria-expanded=true]]:opacity-100 touch:static touch:opacity-100', compact ? 'top-0' : 'top-0.5')"
          @rename="renaming = true"
        />
      </span>
    </div>
    <div v-if="!compact && (progress || delivered > 0 || landing)" :class="cn('-mt-1 flex min-w-0 items-center gap-1.5 pl-[34px] pr-2', single ? 'pb-1.5' : 'pb-2')" data-tags="">
      <template v-if="progress">
        <button
          v-if="thread.main_tasks.length"
          type="button"
          :class="cn(TAG, 'shrink-0 hover:border-input hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring', planOpen && 'border-input text-foreground')"
          :title="$t('步骤完成 {label}，{n}计划', { label: progress.label, n: planOpen ? $t('收起') : $t('展开') })"
          :aria-expanded="planOpen"
          data-plan-toggle=""
          @click.stop="planOpen = !planOpen"
        >
          <ListChecks class="size-3" :stroke-width="1.8" />{{ progress.label }}
        </button>
        <span v-else :class="cn(TAG, 'shrink-0')" :title="$t('步骤完成 {label}', { label: progress.label })"><ListChecks class="size-3" :stroke-width="1.8" />{{ progress.label }}</span>
      </template>
      <RouterLink
        v-if="landing"
        :to="cardLink(landing, { id: thread.project_id })"
        :class="cn(TAG, 'shrink-0 border-warn/35 bg-warn/[0.06] text-warn hover:bg-warn/15')"
        :title="$t('定位到待处理卡片')"
        data-go-card=""
      >
        <ArrowUp class="size-3" :stroke-width="2" />{{ cards!.length > 1 ? $t("去处理 · {n}", { n: cards!.length }) : $t("去处理") }}
      </RouterLink>
      <RouterLink
        v-if="delivered > 0"
        :to="`/projects/${thread.project_id}/threads/${thread.no}/deliverables`"
        :class="cn(TAG, 'shrink-0 hover:border-input hover:text-foreground')"
        :aria-label="$t('{delivered} 个交付物', { delivered })"
        data-deliverables=""
      >
        <Package class="size-3" :stroke-width="1.8" />{{ single ? delivered : $t("{delivered} 个交付物", { delivered }) }}
      </RouterLink>
      <span v-if="step" class="min-w-0 truncate text-xs text-muted-foreground" :title="step.title" data-current-step="">{{ step.title }}</span>
    </div>
    <div v-if="!compact && planOpen && thread.main_tasks.length" class="pb-2 pl-[34px] pr-2" data-row-plan="">
      <PlanChecklist :steps="thread.main_tasks" :collapsible="false" list-class="max-h-64" />
    </div>
    <button
      v-if="nest && nest.children > 0"
      type="button"
      :aria-expanded="!subsFolded"
      :class="cn('mb-1 ml-[34px] flex items-center gap-1 rounded-md px-1 text-[11px] text-muted-foreground hover:text-foreground', compact && 'mt-0')"
      data-subs-toggle=""
      @click.stop="emit('toggleSubs')"
    >
      <ChevronDown class="size-3 transition-transform" :class="subsFolded && '-rotate-90'" :stroke-width="1.8" />{{ $t("{children} 个子任务", { children: nest.children }) }}
    </button>
  </div>
</template>
