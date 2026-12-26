<script setup lang="ts">
import { $t } from "@/i18n";
import { ChevronDown } from "lucide-vue-next";
import { computed, ref } from "vue";
import { useNodeSessions } from "@/api/queries";
import { sessionCounts } from "./nodes";
import { personName } from "@/lib/people";

const props = defineProps<{ nodeId: string; runtimes?: string[] }>();
const sessions = useNodeSessions(() => props.nodeId);
const list = computed(() => sessions.data.value ?? []);
const counts = computed(() => sessionCounts(list.value, props.runtimes));
const open = ref(false);
</script>

<template>
  <div class="flex flex-col gap-1.5" data-node-sessions>
    <div v-if="list.length === 0" class="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-xs text-muted-foreground">
      <span>{{ $t("正在运行") }}</span>
      <span class="text-[13px]">{{ $t("没有会话") }}</span>
    </div>
    <template v-else>
      <button
        type="button"
        :aria-expanded="open"
        data-sessions-toggle
        class="flex w-full items-start justify-between gap-2 rounded-lg border border-[#EFEDE8] bg-background px-2.5 py-2 text-left text-[13px] transition-colors hover:border-[#D8D4CC] dark:border-border dark:hover:border-foreground/25"
        @click="open = !open"
      >
        <span class="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5">
          <span class="mr-1 text-xs text-muted-foreground">{{ $t("正在运行") }}</span>
          <span class="flex min-w-0 flex-wrap items-center gap-y-0.5" data-sessions-summary>
            <template v-for="(c, i) in counts" :key="c.key">
              <span v-if="i > 0" class="px-1.5 text-muted-foreground" aria-hidden="true">{{ " · " }}</span>
              <span class="whitespace-nowrap">{{ c.label }}{{ " " }}<span class="font-mono tabular-nums" :class="c.count > 0 ? 'font-semibold text-foreground' : 'text-muted-foreground'">{{ c.count }}</span></span>
            </template>
          </span>
        </span>
        <span class="flex shrink-0 items-center gap-1 pt-0.5 text-xs text-muted-foreground">
          <span>{{ open ? $t("收起") : $t("展开") }}</span>
          <ChevronDown class="size-3.5 transition-transform" :class="open && 'rotate-180'" />
        </span>
      </button>
      <div v-if="open" class="flex flex-col gap-1.5" data-sessions-list>
        <span v-for="s in list" :key="s.session_id" class="flex flex-wrap items-center gap-x-3.5 gap-y-1.5 rounded-lg bg-background px-2.5 py-2 text-[13px]" data-session-row>
          <span class="font-mono">{{ personName(s.employee) }}</span>
          <span class="min-w-0 text-muted-foreground at-wrap">{{ s.thread_no ? `#${s.thread_no} · ` : "" }}{{ s.project }}</span>
          <span class="ml-auto font-mono text-xs text-muted-foreground">{{ s.state }}</span>
        </span>
      </div>
    </template>
  </div>
</template>
