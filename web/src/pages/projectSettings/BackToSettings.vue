<script setup lang="ts">
// 返回项目设置 on a global settings page opened from a project's settings (?from=): back to the section it came from.
import { ArrowLeft } from "lucide-vue-next";
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";
import { $t } from "@/i18n";
import { goBackIf } from "@/lib/back";
import { sectionLabel, settingsReturn } from "@/lib/projectSettings";

const route = useRoute();
const router = useRouter();
const to = computed(() => settingsReturn(route.query.from));
const back = (path: string) => goBackIf(router, path, (b) => b.path === path);
</script>

<template>
  <button
    v-if="to"
    type="button"
    data-back-project-settings
    class="-ml-2.5 inline-flex h-8 items-center gap-1.5 self-start rounded-lg px-2.5 text-[13px] font-medium text-muted-foreground transition-colors hover:bg-raised hover:text-foreground"
    @click="back(to.path)"
  >
    <ArrowLeft class="size-4" />
    {{ $t("返回项目设置 · {section}", { section: sectionLabel(to.section) }) }}
  </button>
</template>
