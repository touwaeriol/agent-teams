<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * A plan as a checklist card (like Claude's todo card): one line per step with its status
 * icon. Collapsed, it is one tappable line "x/y · 当前：<step>" (current step: first doing, else
 * first todo; when nothing is left "x/y · 已完成" if every step is done, else "x/y · 已结束").
 *
 * Props: `steps` (status is a string: todo / doing / done / failed / skipped, anything else
 * renders as todo); `collapsible` (default true; false hides 收起 and always shows every step);
 * `defaultOpen` (default true, the starting state when `open` isn't bound); `open` with
 * `update:open` (v-model:open) to own the state; `listClass` for the step list (e.g. a max
 * height with scrolling).
 *
 * Step limit (`limit`, default 7): open, a plan with more than `limit` steps shows only `limit`
 * of them, as one contiguous window in plan order, plus a "查看更多（还有 N 条）" row that shows
 * all (then "收起（只显示 7 条）"). The window: idx = index of the current step (first doing,
 * else first todo — `currentStep`); start = clamp(idx - 1, 0, n - limit), i.e. one step before
 * the current one stays for context, older ones are hidden, and the current step is always
 * shown. With no current step (all done / ended) the last `limit` steps show. N counts every
 * hidden step (above and below); when some are above, a grey "前面还有 K 条已折叠" line on top of
 * the list shows all too. Showing all is `showAll` with `update:showAll` (v-model:showAll,
 * `defaultShowAll` when unbound); new steps never reset it. Folded (current step only) is unchanged.
 */
import { ChevronDown, CircleSlash } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { currentStep, stepsProgress } from "@/lib/threadList";
import { cn } from "@/lib/utils";
import { planSummary } from "./fold";
import { CircleDone, stepLook } from "./steps";

export interface PlanStep {
  id: string;
  title: string;
  status: string;
}

const props = withDefaults(
  defineProps<{
    steps: readonly PlanStep[];
    collapsible?: boolean;
    defaultOpen?: boolean;
    open?: boolean;
    listClass?: string;
    limit?: number;
    defaultShowAll?: boolean;
    showAll?: boolean;
  }>(),
  { collapsible: true, defaultOpen: true, open: undefined, listClass: undefined, limit: 7, defaultShowAll: false, showAll: undefined },
);
const emit = defineEmits<{ "update:open": [open: boolean]; "update:showAll": [showAll: boolean] }>();

const local = ref(props.open ?? props.defaultOpen);
watch(
  () => props.open,
  (v) => v !== undefined && (local.value = v),
);
const isOpen = computed(() => !props.collapsible || local.value);
function toggle() {
  local.value = !local.value;
  emit("update:open", local.value);
}

const current = computed(() => currentStep(props.steps));

const allShown = ref(props.showAll ?? props.defaultShowAll);
watch(
  () => props.showAll,
  (v) => v !== undefined && (allShown.value = v),
);
function setShowAll(v: boolean) {
  allShown.value = v;
  emit("update:showAll", v);
}
/** Too many steps to show them all at once (whether or not they are shown now). */
const overLimit = computed(() => props.limit > 0 && props.steps.length > props.limit);
/** The window of steps shown when not showing all (see the rule at the top). */
const window_ = computed(() => {
  const n = props.steps.length;
  if (!overLimit.value) return { start: 0, end: n };
  const cur = current.value;
  const idx = cur ? props.steps.indexOf(cur) : -1;
  const start = idx < 0 ? n - props.limit : Math.min(Math.max(idx - 1, 0), n - props.limit);
  return { start, end: start + props.limit };
});
const shown = computed(() => (overLimit.value && !allShown.value ? props.steps.slice(window_.value.start, window_.value.end) : props.steps));
const hiddenAbove = computed(() => (overLimit.value && !allShown.value ? window_.value.start : 0));
const hiddenCount = computed(() => (overLimit.value && !allShown.value ? props.steps.length - props.limit : 0));
/** Nothing left and every step done; otherwise (some failed / skipped) the plan merely ended. */
const allDone = computed(() => props.steps.every((s) => s.status === "done"));
const progress = computed(() => stepsProgress(props.steps).label);
const summary = computed(() => planSummary(props.steps));
</script>

<template>
  <section class="rounded-2xl border border-border bg-panel text-[13.5px] leading-5" data-plan-checklist :data-open="isOpen ? '' : undefined">
    <button
      v-if="isOpen && hiddenAbove > 0"
      type="button"
      class="block px-4 pt-2 text-left text-[12px] text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      data-plan-hidden-above
      @click="setShowAll(true)"
    >
      {{ $t("前面还有 {hiddenAbove} 条已折叠", { hiddenAbove }) }}
    </button>
    <ul v-if="isOpen" :class="cn('scroll-thin flex flex-col gap-2 overflow-y-auto px-4 pb-1', hiddenAbove > 0 ? 'pt-1.5' : 'pt-3', !collapsible && !overLimit && 'pb-3', listClass)">
      <li v-for="s in shown" :key="s.id" class="flex items-start gap-2.5" :data-status="stepLook(s.status).status">
        <component :is="stepLook(s.status).icon" :size="16" :class="cn('mt-0.5 shrink-0', stepLook(s.status).iconClass)" :aria-label="stepLook(s.status).label" role="img" />
        <span :class="cn('min-w-0 break-words', stepLook(s.status).textClass)">{{ s.title }}</span>
      </li>
    </ul>
    <div v-if="isOpen && overLimit" :class="cn('px-4 pt-1 text-[12px]', !collapsible && 'pb-2.5')">
      <button
        type="button"
        class="rounded px-1 py-0.5 -ml-1 text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        :aria-expanded="allShown"
        data-plan-more
        @click="setShowAll(!allShown)"
      >
        {{ allShown ? $t("收起（只显示 {limit} 条）", { limit }) : $t("查看更多（还有 {hiddenCount} 条）", { hiddenCount }) }}
      </button>
    </div>
    <button
      v-if="!isOpen"
      type="button"
      class="flex w-full items-center gap-2.5 rounded-2xl px-4 py-2.5 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      :aria-expanded="false"
      data-current
      @click="toggle"
    >
      <component :is="stepLook(current.status).icon" v-if="current" :size="16" :class="cn('shrink-0', stepLook(current.status).iconClass)" :aria-label="stepLook(current.status).label" role="img" />
      <CircleDone v-else-if="allDone" :size="16" class="shrink-0 text-muted-foreground" :aria-label="$t('已完成')" />
      <CircleSlash v-else :size="16" class="shrink-0 text-muted-foreground" :aria-label="$t('已结束')" role="img" />
      <span :class="cn('min-w-0 flex-1 truncate', current ? 'text-foreground' : 'text-muted-foreground')" :title="summary" :data-finished="current ? undefined : allDone ? 'done' : 'ended'">{{ summary }}</span>
      <ChevronDown :size="14" class="shrink-0 text-muted-foreground" aria-hidden="true" />
    </button>
    <div v-else-if="collapsible" class="flex items-center justify-between px-4 pb-2 pt-0.5 text-[12px] text-muted-foreground">
      <span class="tabular-nums" data-plan-progress>{{ progress }}</span>
      <button type="button" class="rounded px-1 py-0.5 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" :aria-expanded="true" @click="toggle">
        {{ $t("收起") }}
      </button>
    </div>
  </section>
</template>
