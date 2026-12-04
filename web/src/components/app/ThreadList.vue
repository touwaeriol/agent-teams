<script setup lang="ts">
// The right panel's list: collapsible status chips (等你处理 / 进行中 / 已暂停 / 已完成 / 已归档)
// with counts; folding is the caller's (remembered per user). Rows have a ⋯ menu. 等你处理 and
// 进行中 rows are rich (progress line, node, tags); 已暂停 / 已完成 / 已归档 are compact single lines.
// Subthreads sit indented under their parent when it is in the same group (the parent's
// "n 个子讨论串" toggle folds them); elsewhere they carry "#n 的子讨论串".
import { $t } from "@/i18n";
import { ChevronDown } from "lucide-vue-next";
import { computed, onBeforeUnmount, ref } from "vue";
import type { QuestionView, ThreadView } from "@/api/views";
import { filterThreads, groupThreads, isCompactGroup, NO_FILTER, rowLine, rowMark, rowNest, type Folded, type ListFilter, type ListGroupId } from "@/lib/threadList";
import ThreadRow from "./ThreadRow.vue";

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
          <ThreadRow
            v-if="!(t.parent_no != null && rowNest(t, g.items).nested && foldedSubs.has(t.parent_no))"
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
        </template>
      </template>
    </section>
  </div>
</template>
