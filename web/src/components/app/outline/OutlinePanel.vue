<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * The conversation outline: every turn of yours with the first line of the reply, searchable,
 * filtered to 全部 / 待处理 / 有附件. ↑↓ choose, Enter jumps, Esc closes; opening scrolls the list to
 * where you are in the chat. Lives in the header's popover (desktop) or a bottom drawer (phones).
 */
import { Search, X } from "lucide-vue-next";
import { computed, nextTick, onMounted, ref, watch } from "vue";
import { useQuestions, useUserTurns } from "@/api/queries";
import { highlight, outlineRows, pendingTurns, turnTime, type OutlineFilter } from "@/lib/turns";
import { cn } from "@/lib/utils";
import { visibleTurns } from "./state";

const props = defineProps<{ cid: string; mobile?: boolean }>();
/** pick: the turn to jump to (the button jumps: this panel is gone once it closes, and a jump outlives it). */
const emit = defineEmits<{ close: []; pick: [id: number] }>();
const turnsQuery = useUserTurns(() => props.cid);
const turns = computed(() => turnsQuery.data.value ?? []);
const questions = useQuestions(() => props.cid);

const text = ref("");
const filter = ref<OutlineFilter>("all");
const replies = ref(true);
const kb = ref(-1);
const pending = computed(() => pendingTurns(turns.value, questions.data.value));
const rows = computed(() => outlineRows(turns.value, { text: text.value, filter: filter.value, replies: replies.value, pending: pending.value }));
const current = computed(() => visibleTurns(props.cid)[0]);
const currentNo = computed(() => turns.value.findIndex((t) => t.id === current.value) + 1);
const FILTERS: { id: OutlineFilter; label: string }[] = [
  { id: "all", label: $t("全部") },
  { id: "pending", label: $t("待处理") },
  { id: "attach", label: $t("有附件") },
];
watch([text, filter], () => (kb.value = text.value ? 0 : -1));

const list = ref<HTMLElement | null>(null);
const input = ref<HTMLInputElement | null>(null);
function into(selector: string, center: boolean) {
  const box = list.value;
  const el = box?.querySelector<HTMLElement>(selector);
  if (!box || !el) return;
  if (center) box.scrollTop = el.offsetTop - box.clientHeight / 2;
  else el.scrollIntoView({ block: "nearest" });
}
/** Puts the cursor in the search box (the popover calls it once it is shown: a hidden input takes no focus). */
const focus = () => input.value?.focus({ preventScroll: true });
defineExpose({ focus });
onMounted(async () => {
  if (!props.mobile) focus();
  await nextTick();
  into("[data-current]", true);
});

const go = (id: number) => emit("pick", id);
function key(e: KeyboardEvent) {
  const n = rows.value.length;
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    kb.value = Math.max(0, Math.min(n - 1, kb.value + (e.key === "ArrowDown" ? 1 : -1)));
    void nextTick(() => into("[data-kb]", false));
  } else if (e.key === "Enter" && rows.value[kb.value]) {
    go(rows.value[kb.value].turn.id);
  }
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col" data-outline @keydown.esc.stop="emit('close')">
    <div class="flex items-center gap-2 px-3 pb-1.5 pt-2.5 text-[13px] font-semibold">
      {{ $t("会话大纲") }}
      <span class="rounded-full bg-raised px-[7px] text-[11px] font-medium text-muted-foreground">{{ $t("{n} 轮", { n: turns.length }) }}</span>
      <button type="button" :aria-label="$t('关闭（Esc）')" :title="$t('关闭（Esc）')" class="ml-auto flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-accent" @click="emit('close')">
        <X class="size-4" />
      </button>
    </div>
    <label class="mx-3 mb-1.5 flex h-8 items-center gap-1.5 rounded-lg border px-2">
      <Search class="size-3.5 shrink-0 text-muted-foreground" />
      <input
        ref="input"
        v-model="text"
        :placeholder="replies ? $t('搜索我的消息和回复') : $t('搜索我的消息')"
        :aria-label="$t('搜索')"
        class="min-w-0 flex-1 bg-transparent text-[13px] outline-none"
        @keydown="key"
      />
    </label>
    <div class="mx-3 mb-1.5 flex items-center gap-1.5 text-xs">
      <button
        v-for="f in FILTERS"
        :key="f.id"
        type="button"
        :aria-pressed="filter === f.id"
        :class="cn('rounded-full border px-2.5 py-px', filter === f.id ? 'border-transparent bg-foreground text-panel' : 'text-muted-foreground')"
        @click="filter = f.id"
      >
        {{ f.label }}
      </button>
      <label class="ml-auto flex items-center gap-1 text-muted-foreground"><input v-model="replies" type="checkbox" />{{ $t("显示回复首句") }}</label>
    </div>
    <div ref="list" class="scroll-thin relative min-h-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-y-contain px-1.5 pb-2" role="listbox" :aria-label="$t('会话大纲')">
      <button
        v-for="(r, k) in rows"
        :key="r.turn.id"
        type="button"
        role="option"
        :aria-selected="k === kb"
        :class="
          cn(
            'grid w-full grid-cols-[30px_1fr_auto] items-baseline gap-x-1.5 rounded-lg px-2 py-1.5 text-left hover:bg-accent',
            k === kb && 'bg-accent',
            r.turn.id === current && 'shadow-[inset_2px_0_0_#C8622A]',
          )
        "
        :data-current="r.turn.id === current || undefined"
        :data-kb="k === kb || undefined"
        @click="go(r.turn.id)"
      >
        <span :class="cn('text-[11px] tabular-nums text-muted-foreground', r.turn.id === current && 'font-semibold text-[#C8622A]')">{{ r.no }}</span>
        <span class="truncate text-[13px]">
          <template v-if="r.turn.preview">
            <template v-for="(p, i) in highlight(r.turn.preview, text)" :key="i"><mark v-if="p.hit" class="rounded-sm bg-[#C8622A]/25 text-inherit">{{ p.text }}</mark><template v-else>{{ p.text }}</template></template>
          </template>
          <span v-else class="text-muted-foreground">{{ $t("（只有附件）") }}</span>
          <span class="ml-1 inline-flex gap-1 align-[1px] text-[10.5px]">
            <em v-if="r.turn.attachments" class="rounded bg-raised px-1 not-italic text-muted-foreground">{{ $t("{n} 附件", { n: r.turn.attachments }) }}</em>
            <em v-if="r.turn.interrupt" class="rounded bg-raised px-1 not-italic text-muted-foreground">{{ $t("插话") }}</em>
            <em v-if="pending.has(r.turn.id)" class="rounded bg-[#C8622A]/15 px-1 not-italic text-[#C8622A]">{{ $t("待处理") }}</em>
          </span>
        </span>
        <time class="text-[11px] text-muted-foreground">{{ turnTime(r.turn.created_at) }}</time>
        <span v-if="replies && r.turn.reply_preview" class="col-start-2 col-end-4 truncate text-xs text-muted-foreground">
          ↳ <template v-for="(p, i) in highlight(r.turn.reply_preview, text)" :key="i"><mark v-if="p.hit" class="rounded-sm bg-[#C8622A]/25 text-inherit">{{ p.text }}</mark><template v-else>{{ p.text }}</template></template>
        </span>
      </button>
      <p v-if="!rows.length" class="p-6 text-center text-[13px] text-muted-foreground">{{ turns.length ? $t("没有匹配的消息") : $t("还没有消息") }}</p>
    </div>
    <div class="flex gap-2.5 border-t px-3 py-1.5 text-[11.5px] text-muted-foreground">
      <span>{{
        text || filter !== "all"
          ? $t("匹配 {n} / {total} 轮", { n: rows.length, total: turns.length })
          : currentNo
            ? $t("当前在第 {n} 轮 · 共 {total} 轮", { n: currentNo, total: turns.length })
            : $t("共 {total} 轮", { total: turns.length })
      }}</span>
      <span v-if="!mobile" class="ml-auto">{{ $t("↑↓ 选择 · 回车跳转 · Esc 关闭") }}</span>
    </div>
  </div>
</template>
