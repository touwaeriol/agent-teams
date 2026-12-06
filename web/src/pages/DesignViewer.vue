<script setup lang="ts">
// Deliverable viewer page (/projects/:pid/deliverables/:id): finds the deliverable and its thread.
import { $t } from "@/i18n";
import { computed, watch } from "vue";
import { useRoute } from "vue-router";
import { useDeliverables, useThreads } from "@/api/queries";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import NavButton from "@/components/shell/NavButton.vue";
import { useBack } from "@/lib/back";
import { useSeenDeliverables } from "@/lib/deliverableStrip";
import Viewer from "./design/Viewer.vue";

const route = useRoute();
const pid = computed(() => String(route.params.pid ?? ""));
const list = useDeliverables(pid, "", "");
const threads = useThreads(pid);
const item = computed(() => list.data.value?.items.find((d) => d.id === route.params.id));
const thread = computed(() => threads.data.value?.find((t) => t.no === item.value?.thread_no));
// opening it here clears its "新内容" tag in the panel list's 交付物 strip (also when it updates while open)
const back = useBack(() => `/projects/${pid.value}/deliverables`);
const seen = useSeenDeliverables(() => pid.value);
watch(
  () => item.value && [item.value.id, item.value.updated_at],
  () => item.value && seen.markSeen(item.value),
  { immediate: true },
);
</script>

<template>
  <div v-if="list.isLoading.value" class="flex h-full min-h-0 flex-col overflow-hidden">
    <div class="p-3 md:hidden"><NavButton /></div>
    <Loading class="flex-1" />
  </div>
  <div v-else-if="!item" class="flex h-full min-h-0 flex-col overflow-hidden">
    <div class="p-3 md:hidden"><NavButton /></div>
    <EmptyState class="flex-1" :title="$t('找不到这个交付物')">
      <template #action>
        <el-button tag="a" :href="back.href.value" type="primary" @click="back.onClick">{{ $t("返回") }}</el-button>
      </template>
    </EmptyState>
  </div>
  <Viewer v-else :pid="pid" :item="item" :thread="thread" />
</template>
