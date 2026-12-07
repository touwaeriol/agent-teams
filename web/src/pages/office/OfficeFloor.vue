<script setup lang="ts">
// The big pixel office: a canvas (office/paint.ts) at the plan's native size (1180 wide), scaled to
// the column's width (never under 0.5×: narrower screens scroll sideways), with DOM on top for the
// room labels, bubbles, nametags, rack plates and the click targets. Without a 2D context (tests,
// old browsers) only the canvas stays blank; everything clickable is DOM.
import { $t } from "@/i18n";
import { ArrowUpRight } from "lucide-vue-next";
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import { BUBBLE_Y, DESK, NAMETAG_Y, PERSON_H, PERSON_TOP, PERSON_W, RACK_H, RACK_W, SCREEN, type RoomId } from "@/office/floorplan";
import { paintOffice, sceneAnimates } from "@/office/paint";
import { cn } from "@/lib/utils";
import { sameSelection, type FloorPerson, type FloorRack, type FloorTone, type OfficeFloorModel, type OfficeSelection } from "./floor";

const props = defineProps<{
  model: OfficeFloorModel;
  selected: OfficeSelection | null;
  nodeFilter: string | null;
  /** Smallest scale before the floor scrolls sideways. */
  minScale?: number;
}>();

const emit = defineEmits<{
  select: [sel: OfficeSelection];
  toggleNode: [id: string];
}>();

const plan = computed(() => props.model.plan);
const host = ref<HTMLElement | null>(null);
const canvas = ref<HTMLCanvasElement | null>(null);
const hostWidth = ref(0);
const scale = computed(() => {
  if (!hostWidth.value) return 1;
  return Math.min(1.5, Math.max(props.minScale ?? 0.5, hostWidth.value / plan.value.width));
});

const ROOM_LABELS = computed<Record<RoomId, string>>(() => ({
  dev: $t("开发区 · 组长与子代理开放工位"),
  coordinator: $t("项目统筹室"),
  lounge: $t("茶水休息区 · 最近完成"),
  machine: $t("服务器机房"),
}));
const ROOM_LABEL_CLASS: Record<RoomId, string> = {
  dev: "bg-[#8A6A45] text-[#FFF6E6]",
  coordinator: "bg-[#6E9C7A] text-white",
  lounge: "bg-[#B49A7C] text-white",
  machine: "bg-[#14161B] text-[#E6E3DC]",
};

const TONE_CLASS: Record<FloorTone, string> = {
  default: "border-[#23262D]/25 bg-[#FFF6E6] text-[#23262D]",
  info: "border-[#2F6FDB]/40 bg-[#EEF4FF] text-[#1E4FA8]",
  warn: "border-[#C9952B] bg-[#FFF3D1] font-semibold text-[#7A5410]",
  error: "border-[#E5484D] bg-[#FDECEC] font-semibold text-[#B42328]",
};

const LEGEND = computed(() => [
  { color: SCREEN.typing, label: $t("写代码") },
  { color: SCREEN.reading, label: $t("看文件") },
  { color: SCREEN.running, label: $t("跑命令") },
  { color: SCREEN.thinking, label: $t("思考") },
  { color: SCREEN.waiting, label: $t("待处理 / 排队") },
  { color: SCREEN.broken, label: $t("异常") },
]);

const deskPeople = computed(() => [...(props.model.coordinator ? [props.model.coordinator] : []), ...props.model.leads, ...props.model.runs]);
const deskCount = computed(() => plan.value.leadDesks.length + plan.value.runDesks.length);

const px = (n: number) => `${Math.round(n)}px`;

function seatBox(p: FloorPerson) {
  const d = p.desk!;
  const size = DESK[d.size];
  const cx = d.x + size.personX;
  return {
    hit: { left: px(cx - size.cellW / 2), top: px(d.y + PERSON_TOP - 4), width: px(size.cellW), height: px(NAMETAG_Y[d.size] - PERSON_TOP + 30) },
    bubble: { left: px(cx), top: px(d.y + BUBBLE_Y), maxWidth: px(size.cellW - 6) },
  };
}

function loungeBox(p: FloorPerson) {
  const s = p.spot!;
  return { left: px(s.x + PERSON_W / 2 - 36), top: px(s.y - 4), width: "72px", height: px(PERSON_H + 28) };
}

function rackBox(r: FloorRack) {
  return { left: px(r.x - 30), top: px(r.y), width: px(RACK_W * r.k + 60), height: px(RACK_H * r.k + 34) };
}

const isSelected = (p: FloorPerson) => sameSelection(props.selected, p.selection);

// ---- canvas ----
let ctx: CanvasRenderingContext2D | null = null;
let raf = 0;
let lastPaint = 0;
const reducedMotion = typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)").matches === true;

function setupCanvas() {
  const el = canvas.value;
  if (!el) return;
  const dpr = Math.min(2, (typeof window !== "undefined" && window.devicePixelRatio) || 1) * Math.max(1, scale.value);
  el.width = Math.round(plan.value.width * dpr);
  el.height = Math.round(plan.value.height * dpr);
  try {
    ctx = el.getContext("2d");
  } catch {
    ctx = null;
  }
  ctx?.setTransform(dpr, 0, 0, dpr, 0, 0);
}

function paint(time: number) {
  if (ctx) paintOffice(ctx, plan.value, props.model.scene, time);
}

function loop(time: number) {
  raf = 0;
  if (time - lastPaint >= 120) {
    lastPaint = time;
    paint(time);
  }
  if (!reducedMotion && sceneAnimates(props.model.scene)) raf = requestAnimationFrame(loop);
}

function repaint() {
  if (!ctx) return;
  paint(performance.now());
  if (!raf && !reducedMotion && sceneAnimates(props.model.scene) && typeof requestAnimationFrame === "function") raf = requestAnimationFrame(loop);
}

let observer: ResizeObserver | null = null;
onMounted(() => {
  hostWidth.value = host.value?.clientWidth ?? 0;
  if (typeof ResizeObserver !== "undefined" && host.value) {
    observer = new ResizeObserver((entries) => (hostWidth.value = entries[0]?.contentRect.width ?? hostWidth.value));
    observer.observe(host.value);
  }
  setupCanvas();
  repaint();
});
onBeforeUnmount(() => {
  observer?.disconnect();
  if (raf) cancelAnimationFrame(raf);
});
watch(
  () => [plan.value.width, plan.value.height, Math.max(1, scale.value)],
  () => {
    setupCanvas();
    repaint();
  },
);
watch(() => props.model.scene, repaint);
</script>

<template>
  <div ref="host" class="w-full overflow-x-auto overflow-y-hidden rounded-xl border-2 border-[#3A3D48] bg-[#1E2027] dark:border-[#2D3244]" data-office-floor-host>
    <div :style="{ width: px(plan.width * scale), height: px(plan.height * scale) }">
      <div
        class="relative origin-top-left select-none"
        :style="{ width: px(plan.width), height: px(plan.height), transform: `scale(${scale})` }"
        data-pixel-office
        :data-desk-count="deskCount"
      >
        <canvas ref="canvas" class="absolute inset-0 block size-full [image-rendering:pixelated]" aria-hidden="true" />

        <!-- Room labels -->
        <span
          v-for="room in plan.rooms"
          :key="room.id"
          :class="cn('pointer-events-none absolute rounded px-2 py-0.5 font-mono text-[11px] font-semibold tracking-wide', ROOM_LABEL_CLASS[room.id])"
          :style="{ left: px(room.rect[0] + 10), top: px(room.rect[1] + 10) }"
          :data-office-room="room.id"
        >
          {{ ROOM_LABELS[room.id] }}
        </span>
        <span class="pointer-events-none absolute font-mono text-[10px] font-semibold text-[#8A6A45]" :style="{ left: px(plan.runsCaption.x + 34), top: px(plan.runsCaption.y + 10) }">
          {{ $t("子代理开放工位") }} · {{ model.runs.length }}/{{ plan.runDesks.length }}
        </span>

        <!-- Desk people: bubble above, nametag under, the whole cell clickable -->
        <button
          v-for="p in deskPeople"
          :key="p.key"
          type="button"
          :class="
            cn(
              'group absolute rounded-lg outline-none transition-colors hover:bg-white/15 focus-visible:ring-2 focus-visible:ring-brand',
              isSelected(p) && 'bg-white/20 ring-2 ring-[#2F6FDB]',
              p.dim && 'opacity-40',
            )
          "
          :style="seatBox(p).hit"
          :title="`${p.nametag} — ${p.bubble}`"
          :data-office-seat="p.key"
          :data-seat-kind="p.kind"
          :aria-label="`${p.nametag}：${p.bubble}`"
          @click="emit('select', p.selection)"
        >
          <span class="sr-only">{{ p.nametag }}</span>
        </button>
        <template v-for="p in deskPeople" :key="`label:${p.key}`">
          <span
            :class="cn('pointer-events-none absolute -translate-x-1/2 -translate-y-full truncate whitespace-nowrap rounded border px-1.5 py-px text-[10px] leading-[14px] shadow-sm', TONE_CLASS[p.tone], p.dim && 'opacity-40')"
            :style="seatBox(p).bubble"
            :data-seat-bubble="p.key"
          >
            <span v-if="p.tone === 'warn' || p.tone === 'error'" class="mr-0.5 inline-block size-1.5 animate-pulse rounded-full bg-current align-middle" aria-hidden="true" />{{ p.bubble }}
          </span>
          <span
            :class="
              cn(
                'pointer-events-none absolute flex -translate-x-1/2 flex-col items-center text-center leading-tight',
                p.dim && 'opacity-40',
              )
            "
            :style="{ left: px(p.desk!.x + DESK[p.desk!.size].personX), top: px(p.desk!.y + NAMETAG_Y[p.desk!.size]), width: px(DESK[p.desk!.size].cellW - 4) }"
          >
            <span
              :class="
                cn(
                  'max-w-full truncate whitespace-nowrap rounded px-1.5 py-px font-mono text-[10px] font-semibold',
                  p.kind === 'lead' ? 'bg-[#7C4118] text-[#FFEAD5]' : p.kind === 'coordinator' ? 'bg-[#3E5546] text-white' : 'bg-[#23262F] text-[#F4F2EC]',
                )
              "
              :data-seat-nametag="p.key"
              >{{ p.nametag }}</span
            >
            <span v-if="p.subtext" class="max-w-full truncate whitespace-nowrap font-mono text-[9.5px] text-[#5C5F6B]">{{ p.subtext }}</span>
          </span>
        </template>

        <!-- Lounge: the last finished runs -->
        <button
          v-for="p in model.done"
          :key="p.key"
          type="button"
          :class="cn('absolute flex flex-col items-center justify-end rounded-lg pb-0.5 outline-none hover:bg-white/30 focus-visible:ring-2 focus-visible:ring-brand', isSelected(p) && 'bg-white/40 ring-2 ring-[#2F6FDB]', p.dim && 'opacity-40')"
          :style="loungeBox(p)"
          :data-office-seat="p.key"
          data-seat-kind="done"
          @click="emit('select', p.selection)"
        >
          <span :class="cn('truncate whitespace-nowrap rounded px-1 font-mono text-[10px] font-semibold', p.tone === 'error' ? 'bg-[#E5484D] text-white' : 'bg-[#2E7D4F] text-white')">{{ p.nametag }}</span>
        </button>
        <span v-if="!model.done.length" class="pointer-events-none absolute font-mono text-[10px] text-[#8A7A66]" :style="{ left: px(plan.loungeSpots[0].x), top: px(plan.loungeSpots[0].y + 16) }">
          {{ $t("近 24 小时还没有子代理结束") }}
        </span>
        <span v-else-if="model.doneMore" class="pointer-events-none absolute font-mono text-[10px] text-[#8A7A66]" :style="{ left: px(plan.loungeSpots[0].x), top: px(plan.loungeSpots[0].y + PERSON_H + 30) }">
          +{{ model.doneMore }} · {{ $t("更多见下方「最近完成」") }}
        </span>

        <!-- Screen colour legend -->
        <div class="pointer-events-none absolute flex w-[190px] flex-col gap-1 rounded-md border border-[#B49A7C]/50 bg-[#FFF6E6]/80 p-2 text-[10px] text-[#5C5F6B]" :style="{ left: px(plan.legend.x), top: px(plan.legend.y) }" data-office-legend>
          <span class="font-semibold text-[#8A6A45]">{{ $t("屏幕颜色") }}</span>
          <span class="grid grid-cols-2 gap-x-2 gap-y-0.5">
            <span v-for="l in LEGEND" :key="l.label" class="inline-flex items-center gap-1 whitespace-nowrap">
              <span class="inline-block size-2.5 rounded-[2px] border border-[#23262D]/40" :style="{ background: l.color }" />{{ l.label }}
            </span>
          </span>
        </div>

        <!-- Machine room: every server, click to highlight who runs there -->
        <RouterLink
          to="/settings/nodes"
          class="absolute inline-flex items-center gap-0.5 rounded bg-[#14161B] px-2 py-0.5 font-mono text-[10px] text-[#A8A49B] hover:text-white"
          :style="{ left: px(plan.rooms[3].rect[0] + plan.rooms[3].rect[2] - 92), top: px(plan.rooms[3].rect[1] + 10) }"
          data-office-nodes-link
        >
          {{ $t("节点页") }} <ArrowUpRight class="size-3" />
        </RouterLink>
        <span v-if="!model.racks.length" class="pointer-events-none absolute font-mono text-[11px] text-[#8A877F]" :style="{ left: px(plan.rooms[3].rect[0] + 24), top: px(plan.rooms[3].rect[1] + 60) }">
          {{ $t("还没有服务器节点") }}
        </span>
        <button
          v-for="r in model.racks"
          :key="r.id"
          type="button"
          :class="cn('absolute flex flex-col items-center justify-end rounded-md outline-none hover:bg-white/10 focus-visible:ring-2 focus-visible:ring-brand', nodeFilter === r.id && 'bg-white/15 ring-2 ring-[#5FD08A]', r.dim && 'opacity-50')"
          :style="rackBox(r)"
          :aria-pressed="nodeFilter === r.id"
          :title="nodeFilter === r.id ? $t('再次点击取消筛选') : $t('只看跑在 {name} 上的成员', { name: r.name })"
          :data-office-rack="r.id"
          @click="emit('toggleNode', r.id)"
        >
          <span class="flex max-w-full flex-col items-center rounded bg-[#14161B] px-1.5 py-px font-mono text-[10px] leading-tight text-[#E6E3DC]">
            <span class="max-w-full truncate whitespace-nowrap font-semibold">{{ r.name }}</span>
            <span :class="cn('whitespace-nowrap', r.online ? 'text-[#A8A49B]' : 'text-[#E5484D]')">
              {{ r.online ? `${r.active}/${r.slots || r.active}` : $t("离线") }}<template v-if="r.members"> · {{ r.members }} {{ $t("人") }}</template>
            </span>
          </span>
        </button>
      </div>
    </div>
  </div>
</template>
