<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * A review meeting (#93 design §6.2; meta.meeting, updated in place): waiting for the reviews,
 * gathering the attendees with a countdown, the talk with time left, each attendee's turns, the
 * writer and host marks and the live record (last 5, unfold for all), then the result (conclusion,
 * scored candidates, disputes, the record and the landing task on its panel branch), or the
 * timeout / cancel with what is left to do.
 */
import { ChevronDown, ChevronRight, FileText, Users } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import { useMail, useTasks, useThreadByNo } from "@/api/queries";
import type { MessageView } from "@/api/views";
import { deliverablePath } from "@/lib/library";
import { countdown, droppedLine, landingLine, meetingLive, meetingLook, meetingRecord, panelNote, refLabel, roleName, specLabel, waitLine } from "@/lib/meetings";
import { useNow } from "@/lib/useNow";
import { cn } from "@/lib/utils";
import StateMark from "../StateMark.vue";
import { CARD } from "./style";

const RECENT = 5;
const props = defineProps<{ message: MessageView; pid: string }>();
const m = computed(() => props.message.meta.meeting!);
const look = computed(() => meetingLook(m.value.state));
const talking = computed(() => m.value.state === "open" || m.value.state === "closing");
const ended = computed(() => !meetingLive(m.value));
const now = useNow(() => m.value.state === "gathering" || talking.value);

const thread = useThreadByNo(() => props.pid, () => m.value.thread_no);
const tid = computed(() => thread.thread.value?.id);
const tasks = useTasks(() => (talking.value || m.value.state === "gathering" ? tid.value : undefined));
const mail = useMail(() => (talking.value ? tid.value : undefined));
const record = computed(() => meetingRecord(mail.data.value?.items ?? [], m.value.id));
const all = ref(false);
const shown = computed(() => (all.value ? record.value : record.value.slice(-RECENT)));

const agentOf = (task: string) => {
  const t = tasks.data.value?.find((x) => x.id === task);
  return [t?.agent, t?.model].filter(Boolean).join(" · ");
};
const PRESENCE: Record<string, string> = { present: "bg-emerald-500", waiting: "bg-amber-400", left: "bg-zinc-400", absent: "bg-zinc-300" };
const people = computed(() =>
  (m.value.participants ?? []).map((p) => ({
    key: p.task_id || p.spec,
    name: p.name || specLabel(p.spec),
    agent: p.task_id ? agentOf(p.task_id) : "",
    dot: PRESENCE[p.state] ?? "bg-zinc-300",
    said: p.said,
    writer: !!p.name && p.name === m.value.writer,
    host: !!p.name && p.name === m.value.host,
  })),
);
const result = computed(() => m.value.result ?? {});
const candidates = computed(() => result.value.candidates ?? []);
const disputes = computed(() => result.value.disputes?.length ?? 0);
const left = computed(() => countdown(m.value.deadline, now.value));
const dropped = computed(() => droppedLine(m.value));
const panel = computed(() => panelNote(m.value.panel_state));
</script>

<template>
  <section :aria-label="$t('会议 {id}', { id: m.id })" :class="cn(CARD, 'flex max-w-[560px] flex-col gap-2.5 px-4 py-3 text-[13px]')" :data-meeting="m.state">
    <header class="flex items-center gap-2">
      <Users aria-hidden="true" class="size-4 shrink-0 text-muted-foreground" :stroke-width="1.8" />
      <span class="min-w-0 flex-1 truncate font-medium">{{ $t("会议 {id}", { id: m.id }) }} · {{ m.topic }}</span>
      <span v-if="m.solo" class="rounded bg-foreground/[0.06] px-1.5 text-[11px] text-muted-foreground">{{ $t("单人收尾") }}</span>
      <span :class="cn('flex items-center gap-1 rounded-full px-2 text-[11px] leading-5', ended ? 'bg-foreground/[0.06] text-muted-foreground' : '')" :style="ended ? {} : { color: look.tone }">
        <StateMark v-if="!ended" :look="look" :size="5" />{{ look.label }}
      </span>
    </header>

    <p v-if="m.state === 'waiting'" class="text-muted-foreground">{{ waitLine(m) }}</p>
    <p v-if="m.state === 'gathering' && left" class="text-muted-foreground">{{ $t("等人中 {left}", { left }) }}</p>
    <p v-if="talking && left" class="text-muted-foreground">{{ $t("剩余 {left}", { left }) }}</p>
    <p v-if="dropped" class="text-xs text-muted-foreground">{{ dropped }}</p>

    <ul v-if="!ended && people.length" class="flex flex-wrap gap-1.5" :aria-label="$t('参会者')">
      <li v-for="p in people" :key="p.key" class="flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-xs">
        <span :class="cn('size-1.5 shrink-0 rounded-full', p.dot)" aria-hidden="true" />
        <span>{{ p.name }}</span>
        <span v-if="p.agent" class="font-mono text-[10px] text-muted-foreground">{{ p.agent }}</span>
        <span v-if="p.writer" class="rounded bg-sky-500/10 px-1 text-[10px] text-sky-700 dark:text-sky-300">{{ $t("执笔") }}</span>
        <span v-if="p.host" class="rounded bg-violet-500/10 px-1 text-[10px] text-violet-700 dark:text-violet-300">{{ $t("主持") }}</span>
        <span v-if="talking" class="text-[10px] text-muted-foreground">{{ m.max_turns ? `${p.said}/${m.max_turns}` : p.said }}</span>
      </li>
      <li v-if="m.host === 'lead'" data-lead-host class="flex items-center gap-1.5 rounded-full border border-dashed px-2 py-0.5 text-xs">
        <span>{{ $t("组长") }}</span>
        <span class="rounded bg-violet-500/10 px-1 text-[10px] text-violet-700 dark:text-violet-300">{{ $t("主持") }}</span>
      </li>
    </ul>
    <p v-else-if="!ended" class="text-xs text-muted-foreground">{{ $t("执笔人 {w} · 主持人 {h}", { w: roleName(m.writer) || "—", h: roleName(m.host) || "—" }) }}</p>

    <div v-if="talking" class="flex flex-col gap-1.5 border-t pt-2" :aria-label="$t('会议记录')">
      <button v-if="record.length > RECENT" type="button" class="flex items-center gap-1 self-start text-xs text-muted-foreground hover:text-foreground" :aria-expanded="all" @click="all = !all">
        <ChevronDown v-if="all" class="size-3.5" />
        <ChevronRight v-else class="size-3.5" />
        {{ all ? $t("只看最近 {n} 条", { n: RECENT }) : $t("展开全部 {n} 条", { n: record.length }) }}
      </button>
      <p v-if="record.length === 0" class="text-xs text-muted-foreground">{{ $t("还没有人发言") }}</p>
      <p v-for="x in shown" :key="x.id" class="leading-5"><span class="font-medium">{{ x.sender }}</span><span class="text-muted-foreground">：</span>{{ x.body }}</p>
    </div>

    <template v-if="m.state === 'done'">
      <p v-if="result.conclusion" class="leading-6">{{ result.conclusion }}</p>
      <table v-if="candidates.length" class="w-full border-collapse text-xs">
        <thead>
          <tr class="text-left text-muted-foreground">
            <th class="py-1 pr-2 font-normal">{{ $t("候选") }}</th>
            <th class="py-1 pr-2 font-normal">{{ $t("得分") }}</th>
            <th class="py-1 font-normal">{{ $t("优缺点") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="c in candidates" :key="c.ref" class="border-t align-top">
            <td class="py-1 pr-2 whitespace-nowrap">{{ c.label ? `${c.label} · ` : "" }}{{ c.ref }}</td>
            <td class="py-1 pr-2 tabular-nums">{{ c.score ?? "—" }}</td>
            <td class="py-1">
              <span v-if="c.pros" class="block text-emerald-700 dark:text-emerald-300">+ {{ c.pros }}</span>
              <span v-if="c.cons" class="block text-destructive">− {{ c.cons }}</span>
            </td>
          </tr>
        </tbody>
      </table>
      <p class="text-xs text-muted-foreground">{{ $t("分歧 {n} 处", { n: disputes }) }}</p>
    </template>
    <p v-if="ended && m.state !== 'done' && result.reason" class="text-xs text-muted-foreground">{{ result.reason }}</p>

    <footer v-if="ended" class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
      <RouterLink v-if="m.record_id" :to="deliverablePath(pid, m.record_id)" class="flex items-center gap-1 text-primary hover:underline">
        <FileText aria-hidden="true" class="size-3.5" />{{ $t("查看完整会审记录") }}
      </RouterLink>
      <span class="text-muted-foreground" data-landing>{{ landingLine(m) }}</span>
      <span v-if="panel" data-panel :class="cn('rounded px-1.5 text-[11px]', m.panel_state === 'merged' ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300' : 'bg-foreground/[0.06] text-muted-foreground')">{{ panel }}</span>
    </footer>
    <p v-if="m.state === 'waiting' && (m.refs ?? []).length" class="text-xs text-muted-foreground">{{ $t("待审：{refs}", { refs: (m.refs ?? []).map(refLabel).join($t("、")) }) }}</p>
  </section>
</template>
