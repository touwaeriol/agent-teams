<script setup lang="ts">
// Sidebar footer (§3.1 ⑤ & §3.3):
// - Below md (<700px, push drawer): floating fade dock with circular avatar (/me) + "+ 新建会话" pill (/sessions/new).
// - From md up (>=700px, desktop sidebar): node online status row (/settings/nodes) + settings gear (/settings/team),
//   above the avatar (/me) + "+ 新建会话" row.
import { $t } from "@/i18n";
import { Plus, Settings } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { useNodes } from "@/api/queries";
import type { UserView } from "@/api/views";
import Dot from "@/components/app/Dot.vue";
import Initial from "@/components/app/Initial.vue";
import SwitchServerButton from "@/components/app/shell/SwitchServerButton.vue";
import { useIsMobile } from "@/lib/media";
import { runningText, summarizeNodes } from "./nodes";

const props = defineProps<{ me: UserView }>();
const emit = defineEmits<{ navigate: [] }>();
const isMobile = useIsMobile();
const nodes = useNodes();
const s = computed(() => summarizeNodes(nodes.data.value ?? []));
const tone = computed(() => {
  const { total, online } = s.value;
  if (total === 0) return "#B7B3AA";
  if (online === total) return "#2E7D4F";
  return online > 0 ? "#C2570C" : "#B42318";
});
const name = computed(() => props.me.display_name || props.me.email.split("@")[0] || "?");
const nav = () => emit("navigate");
</script>

<template>
  <div
    class="max-md:pointer-events-none max-md:absolute max-md:inset-x-0 max-md:bottom-0 max-md:flex max-md:h-[72px] max-md:items-end max-md:bg-gradient-to-t max-md:from-sidebar max-md:from-60% max-md:to-transparent max-md:px-3.5 max-md:pb-3.5 md:border-t md:px-3 md:py-2.5"
  >
    <div class="mb-2 hidden items-center gap-0.5 md:flex">
      <RouterLink
        to="/settings/nodes"
        class="flex min-w-0 flex-1 items-center gap-2 rounded-md px-1.5 py-1 text-xs text-muted-foreground hover:bg-accent/60 hover:text-foreground"
        @click="nav"
      >
        <Dot :color="tone" />
        <span class="truncate">
          {{ s.total === 0 ? $t("还没有节点，去添加") : $t("节点 {online} / {total} 在线 · {running}", { online: s.online, total: s.total, running: runningText(s) }) }}
        </span>
      </RouterLink>
      <SwitchServerButton />
      <RouterLink
        to="/settings/team"
        :aria-label="$t('设置')"
        :title="$t('设置')"
        class="flex size-7 shrink-0 items-center justify-center rounded-lg text-[#4A4843] hover:bg-accent dark:text-muted-foreground dark:hover:text-foreground"
        @click="nav"
      >
        <Settings class="size-4" :stroke-width="1.8" />
      </RouterLink>
    </div>

    <div class="flex w-full items-center justify-between gap-2">
      <RouterLink
        to="/me"
        :aria-label="$t('我的')"
        :title="`${name} · ${$t('我的')}`"
        class="pointer-events-auto flex min-w-0 items-center gap-2 rounded-full transition-transform active:scale-95 md:rounded-lg md:p-1 md:hover:bg-accent/60"
        @click="nav"
      >
        <span class="flex size-10 shrink-0 items-center justify-center rounded-full border-2 border-panel shadow-[0_2px_8px_rgba(0,0,0,0.1)] md:size-8 md:border-0 md:shadow-none">
          <Initial :name="name" bg="#F4E3D7" fg="#A24E1E" :size="isMobile ? 36 : 32" round />
        </span>
        <span class="hidden min-w-0 truncate text-[13px] font-medium md:inline">{{ name }}</span>
      </RouterLink>
      <RouterLink
        to="/sessions/new"
        class="pointer-events-auto inline-flex h-10 shrink-0 items-center gap-1.5 rounded-full bg-primary px-4 text-[13.5px] font-semibold text-primary-foreground shadow-[0_4px_14px_rgba(0,0,0,0.16)] transition-opacity hover:opacity-90 active:scale-[0.98] md:h-8 md:px-3 md:text-[13px] md:shadow-sm"
        @click="nav"
      >
        <Plus class="size-4" :stroke-width="2.2" />
        {{ $t("新建会话") }}
      </RouterLink>
    </div>
  </div>
</template>
