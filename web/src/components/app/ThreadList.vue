<script setup lang="ts">
// The right panel's list: collapsible status chips (等你处理 / 进行中 / 已暂停 / 已完成 / 已归档)
// with counts; folding is the caller's (remembered per user). Rows have a ⋯ menu. 等你处理 and
// 进行中 rows are rich (progress line, node, tags); 已暂停 / 已完成 / 已归档 are compact single lines.
// Subthreads sit indented under their parent when it is in the same group (the parent's
// "n 个子讨论串" toggle folds them); elsewhere they carry "#n 的子讨论串".
import { $t } from "@/i18n";
import { useQueryClient } from "@tanstack/vue-query";
import { ChevronDown } from "lucide-vue-next";
import { computed, onBeforeUnmount, ref } from "vue";
import { currentUserId } from "@/api/queries";
import type { QuestionView, ThreadView } from "@/api/views";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import SwipeRow from "@/components/common/SwipeRow.vue";
import { useMountOnce } from "@/lib/mountOnce";
import { forgetThread } from "@/lib/recentNav";
import { filterThreads, groupThreads, isCompactGroup, NO_FILTER, rowLine, rowMark, rowNest, type Folded, type ListFilter, type ListGroupId } from "@/lib/threadList";
import { acceptThread, pinThread, runStep, STEPS } from "./threadLifecycle";
import ThreadRow from "./ThreadRow.vue";
import { threadSwipeActions, type ThreadSwipeKey } from "./threadSwipe";

const props = withDefaults(
  defineProps<{
    threads: ThreadView[];
    waitingByThread?: Map<number, QuestionView>;
    /** Open cards for the user per thread (lib/pending cardsByThread): a row's 去处理. */
    cardsByThread?: Map<number, QuestionView[]>;
    menus?: boolean;
    filter?: ListFilter;
    folded?: Folded;
    /** The thread open beside the list (a two-column layout): its row is marked. */
    selected?: number | null;
  }>(),
  { menus: false, selected: null, waitingByThread: undefined, cardsByThread: undefined, filter: () => NO_FILTER, folded: () => ({ archived: true }) },
);
const emit = defineEmits<{ open: [no: number]; fold: [id: ListGroupId, folded: boolean] }>();
const shown = computed(() => filterThreads(props.threads, props.filter, props.waitingByThread));
const groups = computed(() => groupThreads(shown.value, props.waitingByThread));
/** While searching every group is open, so matches are not hidden. */
const isFolded = (id: ListGroupId) => !props.filter.q.trim() && Boolean(props.folded[id]);
/** Parents whose subthreads are folded (this page view only). */
const foldedSubs = ref(new Set<number>());
function toggleSubs(no: number) {
  const next = new Set(foldedSubs.value);
  if (!next.delete(no)) next.add(no);
  foldedSubs.value = next;
}
const now = ref(Date.now());
const tick = setInterval(() => (now.value = Date.now()), 60_000);
onBeforeUnmount(() => clearInterval(tick));

const qc = useQueryClient();
const rowRefs = new Map<string, InstanceType<typeof ThreadRow>>();
const setRowRef = (id: string, el: unknown) => (el ? rowRefs.set(id, el as InstanceType<typeof ThreadRow>) : rowRefs.delete(id));
const busy = new Set<string>();
const acceptTarget = ref<ThreadView | null>(null);
const acceptOpen = ref(false);
const acceptConfirmMounted = useMountOnce(() => acceptOpen.value);

async function guard(id: string, fn: () => Promise<unknown>) {
  if (busy.has(id)) return;
  busy.add(id);
  try {
    await fn();
  } finally {
    busy.delete(id);
  }
}

function onSwipe(t: ThreadView, key: ThreadSwipeKey) {
  if (key === "more") return void rowRefs.get(t.id)?.openMenu();
  if (key === "accept") {
    acceptTarget.value = t;
    acceptOpen.value = true;
    return;
  }
  const STEP: Record<Exclude<ThreadSwipeKey, "more" | "accept">, () => Promise<unknown>> = {
    resolve: () => runStep(qc, t, STEPS.resolve),
    archive: async () => {
      if (await runStep(qc, t, STEPS.archive)) forgetThread(currentUserId(qc), t.project_id, t.no);
    },
    reopen: () => runStep(qc, t, STEPS.reopen),
    unarchive: () => runStep(qc, t, STEPS.unarchive),
    pin: () => pinThread(qc, t, !t.pinned_at),
  };
  void guard(t.id, STEP[key]);
}

function confirmAccept() {
  const t = acceptTarget.value;
  if (t) void guard(t.id, () => acceptThread(qc, t));
}
</script>

<template>
  <p v-if="threads.length === 0" class="text-[13px] leading-6 text-muted-foreground">{{ $t("还没有讨论串。和项目统筹说需求，它会开讨论串去做。") }}</p>
  <p v-else-if="groups.length === 0" class="text-[13px] leading-6 text-muted-foreground">{{ $t("没有符合条件的讨论串。") }}</p>
  <div v-else class="flex flex-col gap-4">
    <section v-for="g in groups" :key="g.id" :class="['flex flex-col', isCompactGroup(g.id) ? 'gap-0' : 'gap-0.5']" :data-group="g.id">
      <button
        type="button"
        :aria-expanded="!isFolded(g.id)"
        class="-ml-1.5 mb-1 flex items-center gap-1 self-start rounded-md px-1.5 py-[3px] text-xs text-muted-foreground hover:bg-raised hover:text-foreground"
        @click="emit('fold', g.id, !isFolded(g.id))"
      >
        {{ g.label }} · {{ g.items.length }}
        <ChevronDown class="size-3.5 transition-transform" :class="isFolded(g.id) && '-rotate-90'" :stroke-width="1.8" />
      </button>
      <template v-if="!isFolded(g.id)">
        <template v-for="t in g.items" :key="t.id">
          <SwipeRow
            v-if="!(t.parent_no != null && rowNest(t, g.items).nested && foldedSubs.has(t.parent_no))"
            :class="['at-thread-swipe -mx-2', isCompactGroup(g.id) ? 'rounded-md' : 'rounded-lg']"
            :trailing="threadSwipeActions(t, waitingByThread)"
            @action="(k) => onSwipe(t, k as ThreadSwipeKey)"
          >
            <ThreadRow
              :ref="(el) => setRowRef(t.id, el)"
              :thread="t"
              :mark="rowMark(t, g.id, waitingByThread)"
              :line="rowLine(t, waitingByThread?.get(t.no))"
              :now="now"
              :menu="menus"
              :compact="isCompactGroup(g.id)"
              :nest="rowNest(t, g.items)"
              :subs-folded="foldedSubs.has(t.no)"
              :cards="cardsByThread?.get(t.no)"
              :selected="t.no === selected"
              @open="(no) => emit('open', no)"
              @toggle-subs="toggleSubs(t.no)"
            />
          </SwipeRow>
        </template>
      </template>
    </section>
  </div>
  <ConfirmAction
    v-if="acceptConfirmMounted"
    v-model:open="acceptOpen"
    variant="primary"
    :title="$t('验收通过 #{no} {title}？', { no: acceptTarget?.no ?? 0, title: acceptTarget?.title ?? '' })"
    :description="$t('将会合并关联的 PR 并结束验收，合并后无法撤销。')"
    :confirm-label="$t('验收通过并合并')"
    @confirm="confirmAccept"
  />
</template>

<style>
.at-thread-swipe { --swipe-bg: hsl(var(--panel)); }
.at-thread-swipe > .at-swipe-row > [data-row] { margin-right: 0; }
.at-thread-swipe > .at-swipe-row > [data-row]:not(.ml-3) { margin-left: 0; }
</style>
