<script setup lang="ts">
// 最近交付物: the newest documents, designs and data the tasks published.
import { $t } from "@/i18n";
import { FILE_ICONS } from "@/components/app/fileIcons";
import type { DeliverableView } from "@/api/views";
import ItemLink from "@/components/app/ItemLink.vue";
import { useSingleColumn } from "@/components/shell/nav";
import { ctxDeliverable } from "@/lib/contextAttrs";
import { fileIcon } from "@/lib/library";
import { deliverableKind } from "@/lib/present";
import { timeAgo } from "@/lib/utils";
import SideBox from "./SideBox.vue";

defineProps<{ pid: string; items: DeliverableView[] }>();
const single = useSingleColumn();
const meta = (d: DeliverableView) => [d.thread_no ? `#${d.thread_no}` : "", deliverableKind(d.kind).label, timeAgo(d.updated_at)].filter(Boolean).join(" · ");
</script>

<template>
  <SideBox :title="$t('最近交付物')" :to="`/projects/${pid}/deliverables`" :link="$t('全部')" :brief="items.length ? undefined : $t('还没有交付物')" data-recent-deliverables>
    <p v-if="!items.length" class="text-[13px] text-muted-foreground">{{ $t("还没有发布交付物。") }}</p>
    <div v-else class="flex flex-col gap-0.5">
      <ItemLink v-for="d in items.slice(0, single ? 3 : 4)" :key="d.id" :pid="pid" :item="d" v-bind="ctxDeliverable(pid, d.id)" class="-mx-2 flex items-center gap-2.5 rounded-lg px-2 py-1.5 single:py-1 transition-colors hover:bg-raised/60">
        <span class="flex size-8 shrink-0 single:size-7 items-center justify-center rounded-lg" :style="{ background: deliverableKind(d.kind).bg, color: deliverableKind(d.kind).fg }">
          <component :is="FILE_ICONS[fileIcon(d)]" aria-hidden="true" class="size-4" :stroke-width="1.75" />
        </span>
        <span class="flex min-w-0 flex-1 flex-col">
          <span class="truncate text-[13px] font-medium">{{ d.title }}</span>
          <span class="truncate text-xs text-muted-foreground">{{ meta(d) }}</span>
        </span>
      </ItemLink>
    </div>
  </SideBox>
</template>
