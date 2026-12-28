<script setup lang="ts">
// 首页 | 统筹 beside a project's name: its two first pages, side by side in every width. On phones it is the centre of
// the top bar, between the back button and the page's own buttons; switching there replaces the page, so 返回 leaves
// the project instead of walking back through the switches. On wide screens 统筹 comes back with the task it had open.
import { $t } from "@/i18n";
import { useRouter } from "vue-router";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import { usePlatform } from "@/lib/platform";
import { useProjectPlaces } from "@/stores/projectUi";
import { useSingleColumn } from "./nav";

type Tab = "home" | "chat";
const props = defineProps<{ pid: string; current: Tab }>();
const TABS: { id: Tab; label: string }[] = [
  { id: "home", label: $t("首页") },
  { id: "chat", label: $t("统筹") },
];
const router = useRouter();
const places = useProjectPlaces();
const single = useSingleColumn();
const android = usePlatform().platform === "android";

function open(tab: string) {
  const to = tab === "home" ? `/projects/${props.pid}/overview` : places.chat(props.pid);
  void (single.value ? router.replace(to) : router.push(to));
}
</script>

<template>
  <SegmentedTabs
    :model-value="current"
    :items="TABS"
    :fit="single"
    :aria-label="$t('项目页面')"
    :class="[single ? 'min-w-[132px] max-w-full shrink' : 'w-auto min-w-0 shrink', android && '!border-b-0']"
    data-project-tabs
    @update:model-value="open"
  />
</template>
