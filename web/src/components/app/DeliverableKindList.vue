<script setup lang="ts">
import { $t } from "@/i18n";
/** One kind's deliverables inside a tag's popover or sheet (DeliverableTags): the first five, the rest behind 查看全部. */
import { computed, ref } from "vue";
import type { DeliverableView } from "@/api/views";
import { previewOf } from "@/lib/deliverableGroups";
import DeliverableChip from "./DeliverableChip.vue";

const props = defineProps<{ pid: string; items: DeliverableView[] }>();
const emit = defineEmits<{ pick: [] }>();
const expanded = ref(false);
const view = computed(() => previewOf(props.items, expanded.value));
</script>

<template>
  <div class="flex flex-col gap-0.5" data-deliverable-kind-list>
    <!-- capture: the link navigates by itself, the list only closes its popover or sheet -->
    <div class="flex flex-col gap-0.5" @click.capture="emit('pick')">
      <DeliverableChip v-for="d in view.shown" :key="d.id" :pid="pid" :item="d" plain />
    </div>
    <button v-if="view.hidden" type="button" class="h-8 rounded-lg px-2 text-left text-xs text-muted-foreground hover:bg-raised" data-show-all @click="expanded = true">
      {{ $t("查看全部") }} · {{ $t("还有 {more} 个", { more: view.hidden }) }}
    </button>
  </div>
</template>
