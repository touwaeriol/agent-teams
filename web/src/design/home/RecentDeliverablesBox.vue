<script setup lang="ts">
// 最近交付物: recent documents, designs, and data published by tasks, opening directly in the viewer.
import { ChevronRight } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import type { DeliverableView } from "@/api/views";
import { FILE_ICONS } from "@/components/app/fileIcons";
import ItemLink from "@/components/app/ItemLink.vue";
import { ctxDeliverable } from "@/lib/contextAttrs";
import { fileIcon } from "@/lib/library";
import { deliverableKind } from "@/lib/present";
import { timeAgo } from "@/lib/utils";

const props = defineProps<{
  pid: string;
  items: DeliverableView[];
}>();

const shown = computed(() => props.items.filter((d) => !(d.detail?.hosted && d.detail?.render === "image")).slice(0, 4));

function metaLine(item: DeliverableView): string {
  const kind = deliverableKind(item.kind).label;
  const parts = [item.thread_no ? `#${item.thread_no}` : "", kind, timeAgo(item.updated_at || item.created_at)].filter(Boolean);
  return parts.join(" · ");
}
</script>

<template>
  <section class="flex flex-col gap-2 rounded-xl border bg-panel p-4" data-recent-deliverables>
    <div class="flex items-center justify-between gap-2">
      <h2 class="text-sm font-semibold">最近交付物</h2>
      <RouterLink
        :to="`/projects/${pid}/deliverables`"
        class="inline-flex items-center gap-0.5 text-xs text-muted-foreground transition-colors hover:text-foreground hover:underline"
      >
        <span>全部</span>
        <ChevronRight class="size-3.5" :stroke-width="1.8" />
      </RouterLink>
    </div>
    <p v-if="shown.length === 0" class="text-[13px] text-muted-foreground">还没有发布交付物。</p>
    <div v-else class="flex flex-col gap-0.5">
      <ItemLink
        v-for="item in shown"
        :key="item.id"
        :pid="pid"
        :item="item"
        v-bind="ctxDeliverable(pid, item.id)"
        class="-mx-2 flex items-center gap-2.5 rounded-lg px-2 py-1.5 transition-colors hover:bg-raised/60"
      >
        <span
          class="flex size-8 shrink-0 items-center justify-center rounded-lg"
          :style="{ background: deliverableKind(item.kind).bg, color: deliverableKind(item.kind).fg }"
        >
          <component :is="FILE_ICONS[fileIcon(item)]" aria-hidden="true" class="size-4" :stroke-width="1.75" />
        </span>
        <span class="flex min-w-0 flex-1 flex-col">
          <span class="truncate text-[13px] font-medium text-foreground">{{ item.title }}</span>
          <span class="truncate text-xs text-muted-foreground">{{ metaLine(item) }}</span>
        </span>
      </ItemLink>
    </div>
  </section>
</template>
