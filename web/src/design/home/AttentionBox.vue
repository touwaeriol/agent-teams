<script setup lang="ts">
// 值得关注: findings raised by the independent project observer. Each item can be handed over
// to the coordinator (交给统筹) or dismissed (忽略), and the header links to ObserverPage.vue.
import { ChevronRight } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { conversations } from "@/api/actions";
import { useCoordinator } from "@/api/queries";
import type { Attention } from "@/design/plan";
import { toast } from "@/lib/toast";
import { getProjectPlan } from "./state";

const props = defineProps<{
  pid: string;
  inObserverPage?: boolean;
}>();

const plan = computed(() => getProjectPlan(props.pid));
const coordinator = useCoordinator(() => props.pid);
const openItems = computed(() => plan.value.attention.filter((a) => a.state === "open"));

function handToCoordinator(item: Attention) {
  item.state = "handed";
  const cid = coordinator.data.value?.conversation_id;
  if (cid) {
    void conversations.send(cid, `观察员发现：${item.title}（${item.detail}）。请看下怎么安排。`).catch(() => {});
  }
  toast("已交给统筹处理", {
    label: "撤销",
    onClick: () => {
      item.state = "open";
    },
  });
}

function ignoreItem(item: Attention) {
  item.state = "ignored";
  toast("已忽略，同一件事不再提醒", {
    label: "撤销",
    onClick: () => {
      item.state = "open";
    },
  });
}
</script>

<template>
  <section class="flex flex-col gap-2.5 rounded-xl border bg-panel p-4" data-attention-box>
    <div class="flex items-center justify-between gap-2">
      <div class="flex items-center gap-1.5">
        <h2 class="text-sm font-semibold">值得关注</h2>
        <span
          v-if="openItems.length > 0"
          class="inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-warn/15 px-1.5 text-[11px] font-semibold text-[#C2570C] dark:text-warn"
        >
          {{ openItems.length }}
        </span>
      </div>
      <RouterLink
        v-if="!inObserverPage"
        :to="`/projects/${pid}/observer`"
        class="inline-flex items-center gap-0.5 text-xs text-muted-foreground transition-colors hover:text-foreground hover:underline"
        data-observer-link
      >
        <span>观察员<template v-if="plan.checked_at"> · {{ plan.checked_at }}</template></span>
        <ChevronRight class="size-3.5" :stroke-width="1.8" />
      </RouterLink>
    </div>

    <p v-if="openItems.length === 0" class="text-[13px] leading-5 text-muted-foreground">
      暂时没有偏离目标或卡住的提醒。
    </p>

    <div v-else class="flex flex-col divide-y divide-border/70">
      <div v-for="item in openItems" :key="item.id" class="flex flex-col gap-1.5 py-2.5 first:pt-0 last:pb-0" :data-attention-id="item.id">
        <div class="flex items-baseline justify-between gap-2">
          <span class="at-wrap text-[13.5px] font-medium leading-5 text-foreground">{{ item.title }}</span>
          <RouterLink
            v-if="item.thread_no"
            :to="`/projects/${pid}/threads/${item.thread_no}`"
            class="shrink-0 font-mono text-xs text-muted-foreground hover:text-foreground hover:underline"
          >
            #{{ item.thread_no }}
          </RouterLink>
        </div>
        <p class="at-wrap text-xs leading-[18px] text-muted-foreground">{{ item.detail }}</p>
        <div class="flex items-center gap-2 pt-0.5">
          <el-button size="small" @click="handToCoordinator(item)">交给统筹</el-button>
          <el-button size="small" text @click="ignoreItem(item)">忽略</el-button>
        </div>
      </div>
    </div>
  </section>
</template>
