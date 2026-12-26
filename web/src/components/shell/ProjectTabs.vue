<script setup lang="ts">
// Minimal placeholder until W1 merges its ProjectTabs.vue: switches between 项目首页 and 统筹.
import { useRouter } from "vue-router";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import { $t } from "@/i18n";
import { usePlatform } from "@/lib/platform";
import { useSingleColumn } from "./nav";

type Tab = "home" | "chat";
const props = defineProps<{ pid: string; current: Tab }>();
const TABS: { id: Tab; label: string }[] = [
  { id: "home", label: $t("首页") },
  { id: "chat", label: $t("统筹") },
];
const router = useRouter();
const single = useSingleColumn();
const android = usePlatform().platform === "android";

function open(tab: string) {
  const to = tab === "home" ? `/projects/${props.pid}/overview` : `/projects/${props.pid}`;
  void (single.value ? router.replace(to) : router.push(to));
}
</script>

<template>
  <SegmentedTabs
    :model-value="current"
    :items="TABS"
    :aria-label="$t('项目页面')"
    :class="['shrink-0', single ? 'w-[132px]' : 'w-auto', android && '!border-b-0']"
    data-project-tabs
    @update:model-value="open"
  />
</template>
