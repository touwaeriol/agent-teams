<script setup lang="ts">
// Data-driven lightweight pixel workspace stage:
// - One room per active thread (lead + active/queued runs in a non-overlapping grid).
// - Uses office/looks.ts pixel sprite composition (outfit, accessory, hair/shirt shade).
// - Collapsible; defaults to a 1-line status bar on narrow viewports (<700px).
import { $t } from "@/i18n";
import { ChevronDown, ChevronUp, Server } from "lucide-vue-next";
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { RouterLink } from "vue-router";
import type { AgentRunView, NodeBrief, OfficeEmployeeView, QuestionView, RoleView, ThreadView } from "@/api/views";
import Panel from "@/components/common/Panel.vue";
import { cn } from "@/lib/utils";
import {
  buildNodeRacks,
  buildPixelWorkspaces,
  defaultPixelExpanded,
  type PixelSeat,
} from "./logic";

const props = defineProps<{
  pid: string;
  threads: ThreadView[];
  runs: AgentRunView[];
  employees: OfficeEmployeeView[];
  nodes: NodeBrief[];
  roles?: RoleView[];
  questions: QuestionView[];
  focusThread: number | null;
  selectedRunId: string | null;
  now: number;
}>();

const emit = defineEmits<{
  focusThread: [no: number | null];
  openRun: [run: AgentRunView];
  openLead: [threadNo: number];
}>();

const expanded = ref(typeof window === "undefined" ? true : defaultPixelExpanded(window.innerWidth));
const userToggled = ref(false);

function onResize() {
  if (!userToggled.value && typeof window !== "undefined") {
    expanded.value = defaultPixelExpanded(window.innerWidth);
  }
}
onMounted(() => window.addEventListener("resize", onResize, { passive: true }));
onBeforeUnmount(() => window.removeEventListener("resize", onResize));

function toggleStage() {
  userToggled.value = true;
  expanded.value = !expanded.value;
}

const stage = computed(() =>
  buildPixelWorkspaces({
    threads: props.threads,
    runs: props.runs,
    employees: props.employees,
    roles: props.roles,
    questions: props.questions,
    now: props.now,
  }),
);
const racks = computed(() => buildNodeRacks(props.nodes));

const activeSeatStats = computed(() => {
  let working = 0;
  let queued = 0;
  for (const room of stage.value.rooms) {
    for (const s of room.seats) {
      if (s.kind === "run") {
        if (s.queued) queued++;
        else working++;
      }
    }
  }
  return { rooms: stage.value.rooms.length, working, queued };
});

function onSeatClick(seat: PixelSeat) {
  if (seat.kind === "run" && seat.run) emit("openRun", seat.run);
  else emit("openLead", seat.threadNo);
}

function toggleFocus(no: number) {
  emit("focusThread", props.focusThread === no ? null : no);
}
</script>

<template>
  <!-- Collapsed single-line status bar (default on <700px) -->
  <section
    v-if="!expanded"
    :aria-label="$t('活跃工作间状态条')"
    class="flex flex-wrap items-center justify-between gap-2 rounded-xl border bg-panel px-4 py-2.5 text-xs"
    data-pixel-collapsed
  >
    <div class="flex min-w-0 flex-wrap items-center gap-2">
      <span class="font-semibold text-foreground">{{ $t("活跃工作间概览") }}</span>
      <span class="rounded-full bg-[#2F6FDB]/12 px-2 py-0.5 font-medium text-[#2F6FDB] dark:text-[#7AA8FF]">
        {{
          activeSeatStats.queued
            ? $t("{rooms} 个工作间 · {working} 在跑 · {queued} 排队", activeSeatStats)
            : $t("{rooms} 个工作间 · {working} 在跑", activeSeatStats)
        }}
      </span>
    </div>
    <button
      type="button"
      class="inline-flex h-7 items-center gap-1 rounded-md border bg-panel px-2.5 text-xs font-medium hover:bg-raised"
      data-pixel-toggle
      @click="toggleStage"
    >
      {{ $t("展开工作间") }} <ChevronDown class="size-3.5" />
    </button>
  </section>

  <!-- Expanded pixel workspace stage -->
  <Panel v-else padding="sm" :label="$t('活跃工作间概览')" data-pixel-expanded>
    <template #title>{{ $t("活跃工作间概览") }}</template>
    <template #description>{{ $t("每个活跃讨论串一个工作间，只展示组长与在跑/排队的子代理；点击小人查看详情，点击门牌聚焦讨论串") }}</template>
    <template #action>
      <div class="flex items-center gap-1.5">
        <button
          v-if="focusThread !== null"
          type="button"
          class="h-7 rounded-md border bg-panel px-2.5 text-xs hover:bg-raised"
          @click="emit('focusThread', null)"
        >
          {{ $t("清除聚焦 (#{no})", { no: focusThread }) }}
        </button>
        <button
          type="button"
          class="inline-flex h-7 items-center gap-1 rounded-md border bg-panel px-2.5 text-xs hover:bg-raised"
          data-pixel-toggle
          @click="toggleStage"
        >
          {{ $t("收起画布") }} <ChevronUp class="size-3.5" />
        </button>
      </div>
    </template>

    <div class="at-pixel-stage flex flex-wrap items-stretch gap-2.5 rounded-xl border p-2.5">
      <!-- Active thread workrooms grid -->
      <div v-if="stage.rooms.length" class="grid min-w-0 flex-[1_1_620px] grid-cols-[repeat(auto-fit,minmax(220px,1fr))] gap-2.5">
        <div
          v-for="room in stage.rooms"
          :key="room.threadNo"
          :class="
            cn(
              'at-pixel-room flex flex-col overflow-hidden rounded-lg border-2 transition-all',
              focusThread !== null && focusThread !== room.threadNo && 'opacity-45',
              focusThread === room.threadNo && 'border-brand ring-2 ring-brand/20',
            )
          "
          :data-pixel-room="room.threadNo"
        >
          <!-- Doorplate -->
          <button
            type="button"
            class="at-pixel-plate flex items-center justify-between gap-2 border-b-2 px-2.5 py-1 text-left text-xs transition-colors hover:bg-accent"
            @click="toggleFocus(room.threadNo)"
          >
            <span class="font-mono font-bold text-brand">#{{ room.threadNo }}</span>
            <span class="min-w-0 flex-1 truncate font-semibold text-foreground">{{ room.title }}</span>
            <span class="shrink-0 rounded-full bg-panel/80 px-1.5 py-0.5 text-[10.5px] text-muted-foreground">
              {{ $t("{n} 子代理", { n: room.activeRunCount }) }}
            </span>
          </button>

          <!-- Non-overlapping seat grid -->
          <div class="grid grid-cols-[repeat(auto-fill,minmax(86px,1fr))] items-end gap-1.5 p-2">
            <button
              v-for="seat in room.seats"
              :key="seat.key"
              type="button"
              :class="
                cn(
                  'group flex min-w-0 flex-col items-center gap-0.5 rounded-lg border border-transparent px-1 py-1 text-center transition-all hover:-translate-y-0.5 hover:bg-brand/10',
                  seat.run && selectedRunId === seat.run.id && 'border-brand bg-brand/12',
                )
              "
              :data-pixel-seat="seat.key"
              @click="onSeatClick(seat)"
            >
              <!-- Single-line status bubble -->
              <span
                :class="
                  cn(
                    'inline-flex max-w-[90px] items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] leading-tight shadow-sm',
                    seat.bubbleTone === 'warn'
                      ? 'border-[hsl(var(--warn))] bg-[hsl(var(--warn)/0.14)] font-semibold text-[hsl(var(--warn))]'
                      : seat.bubbleTone === 'info'
                        ? 'border-[#2F6FDB]/35 bg-[#2F6FDB]/10 text-[#2F6FDB] dark:text-[#7AA8FF]'
                        : 'bg-panel text-foreground',
                  )
                "
              >
                <span v-if="seat.bubbleTone === 'warn'" class="size-1.5 shrink-0 rounded-full bg-current" aria-hidden="true" />
                <span class="truncate">{{ seat.bubble }}</span>
              </span>

              <!-- Pixel character + desk -->
              <span class="relative flex h-10 w-12 flex-col items-center justify-end">
                <svg
                  :width="seat.artW * 2.1"
                  :height="seat.artH * 2.1"
                  :viewBox="`0 0 ${seat.artW} ${seat.artH}`"
                  shape-rendering="crispEdges"
                  :class="cn('relative z-[2]', seat.working && 'at-pixel-bob')"
                  aria-hidden="true"
                >
                  <rect v-for="(p, idx) in seat.pixels" :key="idx" :x="p.x" :y="p.y" width="1" height="1" :fill="p.color" />
                </svg>
                <span
                  v-if="seat.queued"
                  class="-mt-1 h-1.5 w-10 rounded-sm border border-dashed border-muted-foreground/70"
                  aria-hidden="true"
                />
                <span
                  v-else
                  class="at-pixel-desk relative z-[3] -mt-1.5 flex h-2.5 w-11 items-center justify-center rounded-[2px] border-2"
                  aria-hidden="true"
                >
                  <span class="-mt-2 flex h-2 w-3.5 items-center justify-center rounded-[1px] border border-[#1E2028] bg-[#353945]">
                    <span :class="cn('h-1 w-2 rounded-[1px]', seat.warn ? 'bg-[#F2C14E]' : 'bg-[#5FD08A]')" />
                  </span>
                </span>
              </span>

              <!-- Single-line truncated nametag (never overlaps!) -->
              <span
                :class="
                  cn(
                    'max-w-[90px] truncate rounded px-1.5 py-px font-mono text-[10px] font-semibold',
                    seat.kind === 'lead' ? 'bg-[#7C4118] text-[#FFEAD5]' : 'bg-[#23262F] text-[#F4F2EC]',
                  )
                "
              >
                {{ seat.nametag }}
              </span>
              <span class="h-3 max-w-[90px] truncate font-mono text-[9.5px] text-muted-foreground">{{ seat.subtext || "\u00A0" }}</span>
            </button>
          </div>
        </div>
      </div>

      <div v-else class="flex min-h-[110px] flex-[1_1_420px] items-center justify-center rounded-lg border border-dashed bg-panel/60 px-4 text-xs text-muted-foreground">
        {{ $t("当前没有活跃讨论串工作间") }}
      </div>

      <!-- Right side: Coordinator + Read-only Node Racks -->
      <div class="flex min-w-[200px] flex-[1_1_200px] flex-col gap-2.5 sm:max-w-[240px]">
        <RouterLink
          :to="`/projects/${pid}`"
          class="at-pixel-room flex items-center gap-2.5 rounded-lg border-2 px-3 py-2 transition-colors hover:border-brand"
        >
          <svg
            :width="stage.coordinator.artW * 2.4"
            :height="stage.coordinator.artH * 2.4"
            :viewBox="`0 0 ${stage.coordinator.artW} ${stage.coordinator.artH}`"
            shape-rendering="crispEdges"
            class="shrink-0"
            aria-hidden="true"
          >
            <rect v-for="(p, idx) in stage.coordinator.pixels" :key="idx" :x="p.x" :y="p.y" width="1" height="1" :fill="p.color" />
          </svg>
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-1.5 text-xs font-semibold">
              <span class="truncate">{{ $t("项目统筹") }}</span>
              <span class="rounded-full bg-[#6E56CF]/15 px-1.5 py-px text-[10px] text-[#6E56CF] dark:text-[#B49CF2]">{{ stage.coordinator.name }}</span>
            </div>
            <p class="m-0 truncate text-[11px] text-muted-foreground">{{ stage.coordinator.statusText }}</p>
          </div>
        </RouterLink>

        <RouterLink
          to="/settings/nodes"
          class="flex flex-1 flex-col gap-1.5 rounded-lg border-2 border-[#383C4A] bg-[#23262F] p-2.5 text-[#E6E3DC] transition-colors hover:border-brand dark:border-[#2D3244] dark:bg-[#141720]"
        >
          <div class="flex items-center justify-between text-[11px] text-[#A8A49B]">
            <span class="inline-flex items-center gap-1"><Server class="size-3" />{{ $t("节点负载") }}</span>
            <span>{{ $t("节点页 →") }}</span>
          </div>
          <div v-if="racks.length" class="flex flex-col gap-1">
            <div v-for="r in racks" :key="r.id" class="flex items-center justify-between gap-2 rounded bg-white/[0.04] px-2 py-1 font-mono text-[11px]">
              <span :class="cn('truncate', !r.online && 'text-[#8A877F]')">{{ r.name }}</span>
              <span class="inline-flex shrink-0 items-center gap-1.5">
                <span class="text-[10px] text-[#A8A49B]">{{ r.online ? `${r.active}/${r.slots || r.active}` : $t("离线") }}</span>
                <span class="inline-flex gap-0.5">
                  <span
                    v-for="(led, li) in r.leds"
                    :key="li"
                    :class="
                      cn(
                        'h-2.5 w-1.5 rounded-[1.5px]',
                        led === 'on' ? 'bg-[#5FD08A]' : led === 'warn' ? 'bg-[#F2C14E]' : led === 'offline' ? 'bg-[#E5484D]/60' : 'bg-[#393E4D]',
                      )
                    "
                  />
                </span>
              </span>
            </div>
          </div>
          <span v-else class="text-[11px] text-[#8A877F]">{{ $t("暂无在线节点") }}</span>
        </RouterLink>
      </div>
    </div>
  </Panel>
</template>

<style>
.at-pixel-stage {
  background-color: #f3efe6;
  background-image:
    linear-gradient(to right, rgba(138, 106, 69, 0.08) 1px, transparent 1px),
    linear-gradient(to bottom, rgba(138, 106, 69, 0.08) 1px, transparent 1px);
  background-size: 16px 16px;
  border-color: #d8cebe;
}
html.dark .at-pixel-stage {
  background-color: #151821;
  background-image:
    linear-gradient(to right, rgba(255, 255, 255, 0.035) 1px, transparent 1px),
    linear-gradient(to bottom, rgba(255, 255, 255, 0.035) 1px, transparent 1px);
  border-color: #32384c;
}

.at-pixel-room {
  background-color: #fbf8f1;
  border-color: #d8cebe;
}
html.dark .at-pixel-room {
  background-color: #1d212d;
  border-color: #32384c;
}

.at-pixel-plate {
  background-color: #efe8da;
  border-bottom-color: #d8cebe;
}
html.dark .at-pixel-plate {
  background-color: #252a3a;
  border-bottom-color: #32384c;
}

.at-pixel-desk {
  background-color: #b98b56;
  border-color: #8e6538;
}
html.dark .at-pixel-desk {
  background-color: #9d7244;
  border-color: #6d4d2b;
}

@keyframes at-pixel-bob {
  0%, 100% { transform: translateY(0); }
  50% { transform: translateY(-2px); }
}
.at-pixel-bob {
  animation: at-pixel-bob 0.9s steps(2) infinite;
}
@media (prefers-reduced-motion: reduce) {
  .at-pixel-bob { animation: none; }
}
</style>
