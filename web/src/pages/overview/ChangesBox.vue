<script setup lang="ts">
// 你上次看过之后: what happened in the project since, newest first.
import { $t } from "@/i18n";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import { useSingleColumn } from "@/components/shell/nav";
import { previewOf } from "@/lib/deliverableGroups";
import { timeAgo } from "@/lib/utils";
import { plainTitleOf } from "@/lib/words";
import { changeNote, type Visit } from "./logic";
import SideBox from "./SideBox.vue";

const props = defineProps<{ visit?: Visit }>();
const single = useSingleColumn();
const expanded = ref(false);
const list = computed(() => previewOf(props.visit?.items ?? [], expanded.value, single.value ? 3 : 5));
</script>

<template>
  <SideBox :title="$t('你上次看过之后')" :note="visit?.seenAt && visit.items.length ? timeAgo(visit.seenAt) : undefined" :brief="list.shown.length ? undefined : $t('没有新变化')" data-changes-box>
    <p v-if="!list.shown.length" class="text-[13px] text-muted-foreground">{{ $t("上次看过之后还没有新变化。") }}</p>
    <div v-else class="flex flex-col divide-y divide-border/60">
      <component
        :is="e.url ? RouterLink : 'div'"
        v-for="e in list.shown"
        :key="e.id"
        :to="e.url || undefined"
        :class="['-mx-2 flex flex-col gap-0.5 rounded-lg px-2 py-2 single:py-1.5', e.url && 'transition-colors hover:bg-raised/60']"
        :data-change="e.id"
      >
        <span class="at-wrap text-[13px] single:truncate font-medium leading-[19px]">{{ plainTitleOf(e) }}</span>
        <span class="at-wrap text-xs single:truncate text-muted-foreground">{{ changeNote(e) }}</span>
      </component>
    </div>
    <button v-if="list.hidden" type="button" class="tap-area self-start text-xs text-muted-foreground hover:text-foreground hover:underline" @click="expanded = true">{{ $t("还有 {n} 条", { n: list.hidden }) }}</button>
  </SideBox>
</template>
