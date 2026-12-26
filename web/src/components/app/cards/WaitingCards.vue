<script setup lang="ts">
// 等你处理 of a project: a row per thing that waits on the user, opening where it is dealt with. (#175 W2 answers in place.)
import { $t } from "@/i18n";
import { ChevronRight } from "lucide-vue-next";
import { RouterLink } from "vue-router";
import type { WaitingItem } from "@/api/views";
import WaitingCount from "@/components/app/WaitingCount.vue";
import { timeAgo } from "@/lib/utils";

defineProps<{ items: WaitingItem[]; collapsed?: boolean }>();
</script>

<template>
  <section v-if="items.length" class="flex flex-col gap-2.5" data-waiting-cards>
    <h2 v-if="collapsed" class="flex items-center gap-1.5 text-[14px] font-semibold">
      {{ $t("等你处理") }}<WaitingCount :count="items.length" />
    </h2>
    <div class="divide-y overflow-hidden rounded-xl border bg-panel">
      <RouterLink v-for="i in items" :key="i.id" :to="i.url" class="flex items-center gap-3 px-4 py-3 hover:bg-raised/50" data-waiting-row>
        <span class="min-w-0 flex-1">
          <span class="block truncate text-sm font-medium leading-5">{{ i.title }}</span>
          <span class="block truncate text-xs leading-5 text-muted-foreground"><span class="text-warn">{{ i.detail }}</span><template v-if="i.thread_no"> · #{{ i.thread_no }} {{ i.thread_title }}</template> · {{ timeAgo(i.at) }}</span>
        </span>
        <ChevronRight class="size-4 shrink-0 text-muted-foreground" :stroke-width="1.8" />
      </RouterLink>
    </div>
  </section>
</template>
