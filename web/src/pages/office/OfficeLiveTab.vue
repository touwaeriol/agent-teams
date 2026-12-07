<script setup lang="ts">
// Office tab 办公室: the 等你处理 strip (only when something waits), the big pixel office
// (OfficeFloor, filling all the height and width left) and the 最近完成 bar; on phones also a strip of chips for everyone on duty and
// every server, easier to hit than the scaled-down floor. Every click selects a person for the
// session pane (Office.vue owns the selection).
import { $t } from "@/i18n";
import { computed, ref } from "vue";
import type { AgentRunView, NodeBrief, OfficeEmployeeView, QuestionView, RoleView, ThreadView } from "@/api/views";
import { cn } from "@/lib/utils";
import AttentionStrip from "./AttentionStrip.vue";
import OfficeFloor from "./OfficeFloor.vue";
import { buildOfficeFloor, runSelection, sameSelection, type OfficeSelection } from "./floor";
import { buildAttentionItems, filterRecentDoneRuns } from "./logic";

const props = defineProps<{
  threads: ThreadView[];
  runs: AgentRunView[];
  employees: OfficeEmployeeView[];
  nodes: NodeBrief[];
  roles?: RoleView[];
  questions: QuestionView[];
  now: number;
  selected: OfficeSelection | null;
  nodeFilter: string | null;
  /** Phone width: show the quick-pick chips. */
  phone?: boolean;
}>();

const emit = defineEmits<{
  select: [sel: OfficeSelection];
  toggleNode: [id: string];
}>();

const attentionItems = computed(() =>
  buildAttentionItems({ threads: props.threads, runs: props.runs, questions: props.questions, focusThread: null, now: props.now }),
);

/** The floor container's measured size: the office is laid out for exactly this. */
const viewport = ref({ width: 0, height: 0 });

const model = computed(() =>
  buildOfficeFloor({
    threads: props.threads,
    runs: props.runs,
    employees: props.employees,
    roles: props.roles,
    questions: props.questions,
    nodes: props.nodes,
    now: props.now,
    nodeFilter: props.nodeFilter,
    viewport: viewport.value,
  }),
);

const doneRuns = computed(() => filterRecentDoneRuns(props.runs, "all"));
const onDuty = computed(() => [...(model.value.coordinator ? [model.value.coordinator] : []), ...model.value.leads, ...model.value.runs]);

const isBad = (r: AgentRunView) => r.status === "failed" || r.status === "timed_out" || r.status === "cancelled";
</script>

<template>
  <div class="flex h-full min-h-0 w-full min-w-0 flex-1 flex-col gap-2">
    <AttentionStrip v-if="attentionItems.length" :items="attentionItems" :threads="threads" @select="(s) => emit('select', s)" />

    <!-- Phone: everyone on duty and every server as chips -->
    <div v-if="phone" class="-mx-1 flex gap-1.5 overflow-x-auto px-1 pb-1" data-office-quickpick>
      <button
        v-for="p in onDuty"
        :key="p.key"
        type="button"
        :class="
          cn(
            'inline-flex h-8 max-w-[220px] shrink-0 items-center gap-1.5 rounded-full border bg-panel px-2.5 text-xs',
            sameSelection(selected, p.selection) && 'border-primary',
            p.dim && 'opacity-40',
          )
        "
        :data-quickpick="p.key"
        @click="emit('select', p.selection)"
      >
        <span :class="cn('size-2 shrink-0 rounded-full', p.tone === 'warn' ? 'bg-[#F2C14E]' : p.tone === 'error' ? 'bg-[#E5484D]' : p.tone === 'info' ? 'bg-[#5FD08A]' : 'bg-[#8A877F]')" />
        <span class="truncate font-mono font-semibold">{{ p.kind === "lead" ? `#${p.threadNo} ${$t("组长")}` : p.kind === "coordinator" ? $t("项目统筹") : p.nametag }}</span>
        <span class="truncate text-muted-foreground">{{ p.bubble }}</span>
      </button>
      <button
        v-for="r in model.racks"
        :key="r.id"
        type="button"
        :class="cn('inline-flex h-8 shrink-0 items-center gap-1 rounded-full border bg-[#23262F] px-2.5 font-mono text-xs text-[#E6E3DC]', nodeFilter === r.id && 'ring-2 ring-[#5FD08A]')"
        :aria-pressed="nodeFilter === r.id"
        @click="emit('toggleNode', r.id)"
      >
        {{ r.name }} <span class="text-[#A8A49B]">{{ r.online ? `${r.active}/${r.slots || r.active}` : $t("离线") }}</span>
      </button>
    </div>

    <OfficeFloor
      :model="model"
      :selected="selected"
      :node-filter="nodeFilter"
      @select="(s) => emit('select', s)"
      @toggle-node="(id) => emit('toggleNode', id)"
      @viewport="(v) => (viewport = v)"
    />

    <!-- 最近完成: every run finished in the last 24 hours -->
    <section v-if="doneRuns.length" class="flex items-center gap-2" :aria-label="$t('最近完成')" data-office-done-bar>
      <span class="shrink-0 text-xs font-semibold text-muted-foreground">{{ $t("最近完成") }} {{ doneRuns.length }}</span>
      <div class="flex min-w-0 flex-1 gap-1.5 overflow-x-auto pb-0.5">
        <button
          v-for="r in doneRuns"
          :key="r.id"
          type="button"
          :class="
            cn(
              'inline-flex h-7 max-w-[260px] shrink-0 items-center gap-1 rounded-full border bg-panel px-2.5 text-xs hover:bg-raised',
              sameSelection(selected, runSelection(r, threads)) && 'border-primary',
            )
          "
          :data-done-run="r.id"
          @click="emit('select', runSelection(r, threads))"
        >
          <span :class="isBad(r) ? 'text-destructive' : 'text-[#2E7D4F] dark:text-[#5FD08A]'">{{ isBad(r) ? "✕" : "✓" }}</span>
          <span class="font-mono font-semibold">#{{ r.thread_no }}·{{ r.handle }}</span>
          <span class="truncate text-muted-foreground">{{ r.title }}</span>
        </button>
      </div>
    </section>
  </div>
</template>
