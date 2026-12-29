<script setup lang="ts">
// 项目记忆: the first memory files, with the way to read and edit them; on phones folded to how many there are.
import { $t } from "@/i18n";
import { computed } from "vue";
import { useMemory } from "@/api/queries";
import { timeAgo } from "@/lib/utils";
import SideBox from "./SideBox.vue";

const props = defineProps<{ pid: string }>();
const SHOWN = 6;
const memory = useMemory(() => props.pid);
const brief = computed(() => memory.data.value && $t("{n} 个文件", { n: memory.data.value.length }));
</script>

<template>
  <SideBox :title="$t('项目记忆')" :to="`/projects/${pid}/settings/memory`" :link="$t('查看和编辑')" collapsible :brief="brief" data-memory-box>
    <ul v-if="memory.data.value?.length" class="flex flex-col gap-1 text-[13px] leading-[22px]">
      <li v-for="m in memory.data.value.slice(0, SHOWN)" :key="m.name" class="flex gap-2">
        <span class="shrink-0 font-mono">{{ m.name }}</span>
        <span class="min-w-0 flex-1 truncate text-muted-foreground">{{ m.description || $t("更新于 {updated_at}", { updated_at: timeAgo(m.updated_at) }) }}</span>
      </li>
    </ul>
    <p v-else-if="memory.data.value" class="text-[13px] leading-5 text-muted-foreground">{{ $t("还没有记忆。") }}{{ $t("统筹和组长边做边记：MEMORY.md 是索引，每个新会话都会读到；细节在各个记忆文件里。") }}</p>
  </SideBox>
</template>
