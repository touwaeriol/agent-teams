<script setup lang="ts">
import { $t } from "@/i18n";
import { computed } from "vue";
import type { DeliverableView } from "@/api/views";
import EmptyState from "@/components/common/EmptyState.vue";
import { embeddableUrl } from "@/lib/safeurl";
import { FRAME_CLASS } from "./frame";

const props = defineProps<{ item: DeliverableView }>();
const src = computed(() => embeddableUrl(props.item.url, window.location.origin));
</script>

<template>
  <EmptyState v-if="!src" :title="$t('这个链接不能嵌入预览')" :description="$t('用右上角“新窗口打开”查看。')" />
  <!-- key: a new src on a live iframe would add a history entry -->
  <iframe v-else :key="src" :title="item.title" :src="src" sandbox="allow-scripts allow-same-origin allow-popups" :class="FRAME_CLASS" />
</template>
