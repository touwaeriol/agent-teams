<script setup lang="ts">
// The office's session pane (desktop right column, phone full-screen drawer): a sub-agent run's
// output (AgentOutputBody), or the live chat of a thread's lead / the coordinator with its message
// box, so the user reads and answers them without leaving the office.
import { $t } from "@/i18n";
import { ArrowUpRight, ChevronDown, ChevronLeft, ChevronUp, X } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink, useRouter } from "vue-router";
import { useCoordinator } from "@/api/queries";
import type { OfficeEmployeeView, QuestionView, ThreadView } from "@/api/views";
import AgentOutputBody from "@/components/app/agents/AgentOutputBody.vue";
import LeadComposer from "@/components/app/thread/LeadComposer.vue";
import ThreadChat from "@/components/app/thread/ThreadChat.vue";
import Loading from "@/components/common/Loading.vue";
import { coordinatorTitle } from "@/lib/people";
import { memberDoing } from "@/lib/present";
import CoordinatorChat from "../main/CoordinatorChat.vue";
import CoordinatorComposer from "../main/CoordinatorComposer.vue";
import { findLeadEmployee, questionForRun } from "./logic";
import type { OfficeSelection } from "./floor";

const props = defineProps<{
  pid: string;
  selection: OfficeSelection;
  threads: ThreadView[];
  employees: OfficeEmployeeView[];
  questions: QuestionView[];
  hasPrev?: boolean;
  hasNext?: boolean;
  /** Phone drawer: a ‹ 返回 button instead of ×. */
  back?: boolean;
}>();

const emit = defineEmits<{
  close: [];
  step: [dir: -1 | 1];
  select: [sel: OfficeSelection];
  cancel: [run: { handle: string; thread_id?: string | null; thread_no?: number | null }];
}>();

const router = useRouter();
const coordinator = useCoordinator(() => (props.selection.kind === "coordinator" ? props.pid : ""));
const sel = computed(() => props.selection);
const thread = computed(() => {
  const s = sel.value;
  const no = s.kind === "lead" ? s.threadNo : s.kind === "run" ? s.threadNo : null;
  return no === null ? null : (props.threads.find((t) => t.no === no) ?? null);
});
const lead = computed(() => (sel.value.kind === "lead" && thread.value ? findLeadEmployee(thread.value.no, thread.value, props.employees) : undefined));
const coordEmp = computed(() => props.employees.find((e) => e.tier === "coordinator") ?? coordinator.data.value?.employee);
const person = computed(() => (sel.value.kind === "lead" ? lead.value : sel.value.kind === "coordinator" ? coordEmp.value : undefined));
const statusLine = computed(() => {
  const p = person.value;
  if (!p) return "";
  return [p.node?.name, memberDoing(p)].filter(Boolean).join(" · ");
});
const waitingQuestion = computed(() => (sel.value.kind === "run" ? (questionForRun(props.questions, sel.value.threadNo, sel.value.handle) ?? null) : null));

function onSelectRun(t: { tid: string; handle: string; title?: string; threadNo?: number | null }) {
  emit("select", { kind: "run", tid: t.tid, handle: t.handle, title: t.title, threadNo: t.threadNo ?? null });
}
</script>

<template>
  <div class="flex min-h-0 flex-1 flex-col overflow-hidden bg-panel" data-office-detail :data-detail-kind="selection.kind">
    <header class="flex shrink-0 items-start justify-between gap-2 border-b px-4 pb-2.5 pt-3">
      <div class="flex min-w-0 flex-1 flex-col gap-0.5">
        <div class="flex items-center gap-2">
          <button
            v-if="back"
            type="button"
            class="-ml-1 inline-flex h-7 items-center gap-0.5 rounded-md px-1.5 text-xs font-medium text-muted-foreground hover:bg-raised hover:text-foreground"
            @click="emit('close')"
          >
            <ChevronLeft class="size-4" />{{ $t("返回") }}
          </button>
          <span class="truncate font-mono text-sm font-bold text-brand" data-detail-heading>
            <template v-if="selection.kind === 'run'"><template v-if="selection.threadNo">#{{ selection.threadNo }} / </template>{{ selection.handle }}</template>
            <template v-else-if="selection.kind === 'lead'">#{{ selection.threadNo }} · {{ $t("组长") }}</template>
            <template v-else>{{ coordinatorTitle(coordEmp?.name) }}</template>
          </span>
        </div>
        <h2 v-if="selection.kind === 'run' ? selection.title : thread?.title" class="at-wrap m-0 text-[14px] font-semibold leading-snug text-foreground">
          {{ selection.kind === "run" ? selection.title : thread?.title }}
        </h2>
        <p v-if="statusLine" class="m-0 truncate text-xs text-muted-foreground">{{ statusLine }}</p>
      </div>
      <div class="flex shrink-0 items-center gap-1">
        <template v-if="selection.kind === 'run'">
          <button type="button" :disabled="!hasPrev" :aria-label="$t('上一个')" class="inline-flex size-7 items-center justify-center rounded-md border bg-panel hover:bg-raised disabled:opacity-40" data-detail-prev @click="emit('step', -1)">
            <ChevronUp class="size-4" />
          </button>
          <button type="button" :disabled="!hasNext" :aria-label="$t('下一个')" class="inline-flex size-7 items-center justify-center rounded-md border bg-panel hover:bg-raised disabled:opacity-40" data-detail-next @click="emit('step', 1)">
            <ChevronDown class="size-4" />
          </button>
        </template>
        <RouterLink
          v-else-if="selection.kind === 'lead'"
          :to="`/projects/${pid}/threads/${selection.threadNo}`"
          class="inline-flex h-7 items-center gap-0.5 rounded-md border bg-panel px-2 text-xs hover:bg-raised"
          data-detail-open-thread
        >
          {{ $t("进入任务") }} <ArrowUpRight class="size-3.5" />
        </RouterLink>
        <RouterLink v-else :to="`/projects/${pid}`" class="inline-flex h-7 items-center gap-0.5 rounded-md border bg-panel px-2 text-xs hover:bg-raised" data-detail-open-coordinator>
          {{ $t("进入统筹页") }} <ArrowUpRight class="size-3.5" />
        </RouterLink>
        <button v-if="!back" type="button" :aria-label="$t('关闭')" class="inline-flex size-7 items-center justify-center rounded-md hover:bg-raised" data-detail-close @click="emit('close')">
          <X class="size-4" />
        </button>
      </div>
    </header>

    <div v-if="selection.kind === 'run'" class="flex min-h-0 flex-1 flex-col overflow-y-auto">
      <AgentOutputBody
        :key="`${selection.tid}:${selection.handle}`"
        :tid="selection.tid"
        :handle="selection.handle"
        :pid="pid"
        :thread-no="selection.threadNo"
        :waiting-question="waitingQuestion"
        show-thread-link
        @close="emit('close')"
        @cancel="(r) => emit('cancel', r)"
        @select-run="onSelectRun"
      />
    </div>

    <template v-else-if="selection.kind === 'lead'">
      <template v-if="thread">
        <div class="flex min-h-0 flex-1 flex-col overflow-y-auto px-3 pt-2">
          <ThreadChat :key="thread.id" :pid="pid" :thread="thread" compact />
        </div>
        <LeadComposer :pid="pid" :thread="thread" class="border-t px-3 pb-3 pt-2" />
      </template>
      <p v-else class="px-4 py-10 text-center text-[13px] text-muted-foreground">{{ $t("这个任务已经不在办公室快照里了") }}</p>
    </template>

    <template v-else>
      <Loading v-if="!coordinator.data.value" class="py-10" />
      <template v-else>
        <div class="flex min-h-0 flex-1 flex-col overflow-y-auto px-3 pt-2">
          <CoordinatorChat :pid="pid" :coordinator="coordinator.data.value" :threads="threads" @open-thread="(no) => router.push(`/projects/${pid}/threads/${no}`)" />
        </div>
        <CoordinatorComposer :pid="pid" :coordinator="coordinator.data.value" />
      </template>
    </template>
  </div>
</template>
