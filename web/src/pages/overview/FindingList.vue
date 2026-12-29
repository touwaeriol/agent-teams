<script setup lang="ts">
// The observer's open findings: each is handed to the coordinator (posted as the user's message) or ignored.
// ?finding=<id> (a feed entry or push) scrolls to one, marks it and leaves the address; one already dealt with is just not there.
import { $t } from "@/i18n";
import { ref, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import type { Finding } from "@/api/views";
import { toast } from "@/lib/toast";
import { plainDetailOf, plainTitleOf } from "@/lib/words";
import SeriousTag from "./SeriousTag.vue";
import { useMoveFinding } from "./useMoveFinding";

const props = defineProps<{ pid: string; findings: Finding[] }>();
const router = useRouter();
const move = useMoveFinding();
const route = useRoute();
/** The finding the address asked for: marked while the page stays, scrolled to once it is listed. */
const marked = ref("");
const pending = ref("");
const list = ref<HTMLElement | null>(null);
watch(
  () => route.query.finding,
  (id) => {
    if (!id) return;
    marked.value = String(id);
    // Only then: entering the page puts it at its top (lib/mainScroll.ts), after this runs.
    void router.replace({ query: { ...route.query, finding: undefined } }).then(() => (pending.value = String(id)));
  },
  { immediate: true },
);
watch(
  [pending, list, () => props.findings],
  () => {
    const row = pending.value && [...(list.value?.querySelectorAll<HTMLElement>("[data-finding]") ?? [])].find((f) => f.dataset.finding === pending.value);
    if (!row) return;
    row.scrollIntoView({ block: "center" });
    pending.value = "";
  },
  { flush: "post", immediate: true },
);

function hand(f: Finding) {
  const { pid } = props;
  move.mutate({ pid, fid: f.id, status: "handed" }, { onSuccess: () => toast($t("已交给统筹处理"), { label: $t("看对话"), onClick: () => void router.push(`/projects/${pid}`) }) });
}
/** A rule's finding is ignored until its problem goes away; one about the goal for good. */
const IGNORED: Record<Finding["source"], string> = { rule: $t("已忽略，问题解决前不再提醒"), goal: $t("已忽略，以后不再提醒") };
function ignore(f: Finding) {
  const { pid } = props;
  move.mutate({ pid, fid: f.id, status: "ignored" }, { onSuccess: () => toast(IGNORED[f.source], { label: $t("撤销"), onClick: () => move.mutate({ pid, fid: f.id, status: "open" }) }) });
}
</script>

<template>
  <p v-if="!findings.length" class="text-[13px] leading-5 text-muted-foreground">{{ $t("暂时没有偏离目标或卡住的提醒。") }}</p>
  <div v-else ref="list" class="flex flex-col divide-y divide-border/70">
    <div v-for="f in findings" :key="f.id" :class="['flex flex-col gap-1.5 py-2.5', f.id === marked ? '-mx-2 rounded-lg bg-warn/10 px-2' : 'first:pt-0 last:pb-0']" :data-finding="f.id" :aria-current="f.id === marked || undefined">
      <div class="flex items-baseline justify-between gap-2">
        <span class="at-wrap text-[13.5px] font-medium leading-5"><SeriousTag v-if="f.severity === 'serious'" class="mr-1.5" />{{ plainTitleOf(f) }}</span>
        <RouterLink v-if="f.thread_no" :to="`/projects/${pid}/threads/${f.thread_no}`" class="tap-area shrink-0 font-mono text-xs text-muted-foreground hover:text-foreground hover:underline">#{{ f.thread_no }}</RouterLink>
      </div>
      <p v-if="f.detail" :class="['at-wrap text-xs leading-[18px] text-muted-foreground', f.id !== marked && 'single:line-clamp-2']">{{ plainDetailOf(f) }}</p>
      <div class="flex items-center gap-2 pt-0.5">
        <el-button size="small" :disabled="move.isPending.value" data-finding-hand @click="hand(f)">{{ $t("交给统筹") }}</el-button>
        <el-button size="small" text class="!ml-0" :disabled="move.isPending.value" data-finding-ignore @click="ignore(f)">{{ $t("忽略") }}</el-button>
      </div>
    </div>
  </div>
</template>
