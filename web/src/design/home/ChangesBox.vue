<script setup lang="ts">
// 你上次看过之后: recent task milestones, PRs, and deliverables since the user last visited.
import { computed } from "vue";
import { RouterLink } from "vue-router";
import type { ThreadView } from "@/api/views";
import type { Change } from "@/design/plan";
import { threadPhase } from "@/lib/phase";
import { timeAgo } from "@/lib/utils";
import { getProjectPlan } from "./state";

const props = defineProps<{
  pid: string;
  threads: ThreadView[];
}>();

const plan = computed(() => getProjectPlan(props.pid));

const changes = computed<Change[]>(() => {
  if (plan.value.changes.length > 0) return plan.value.changes;
  return props.threads
    .filter((t) => t.status !== "archived")
    .slice(0, 3)
    .map((t) => ({
      title: `#${t.no} ${t.title}`,
      note: `${threadPhase(t).label} · ${timeAgo(t.updated_at)}`,
      thread_no: t.no,
    }));
});
</script>

<template>
  <section class="flex flex-col gap-2 rounded-xl border bg-panel p-4" data-changes-box>
    <div class="flex items-baseline justify-between gap-2">
      <h2 class="text-sm font-semibold">你上次看过之后</h2>
      <span v-if="plan.last_seen" class="text-xs text-muted-foreground">{{ plan.last_seen }}</span>
    </div>
    <p v-if="changes.length === 0" class="text-[13px] text-muted-foreground">上次看过之后还没有新变化。</p>
    <div v-else class="flex flex-col divide-y divide-border/60">
      <RouterLink
        v-for="(c, idx) in changes"
        :key="`${c.thread_no}-${idx}`"
        :to="`/projects/${pid}/threads/${c.thread_no}`"
        class="-mx-2 flex flex-col gap-0.5 rounded-lg px-2 py-2 transition-colors hover:bg-raised/60 first:pt-1 last:pb-1"
      >
        <span class="at-wrap text-[13px] font-medium leading-[19px] text-foreground">{{ c.title }}</span>
        <span class="text-xs text-muted-foreground">{{ c.note }}</span>
      </RouterLink>
    </div>
  </section>
</template>
