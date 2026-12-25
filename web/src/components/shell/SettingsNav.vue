<script setup lang="ts">
// Settings sidebar (SettingsNav board): back to the last project (lastProject.ts), the settings pages, then 管理 (the /admin/* pages) for admins only.
// Each page is one line (icon + title); its hint is the hover tooltip (title).
import { $t } from "@/i18n";
import { ArrowLeft } from "lucide-vue-next";
import { computed, onMounted, ref } from "vue";
import { RouterLink } from "vue-router";
import type { UserView } from "@/api/views";
import Initial from "@/components/app/Initial.vue";
import Logo from "@/components/common/Logo.vue";
import { cn } from "@/lib/utils";
import { boardLink } from "./lastBoard";
import { settingsGroups } from "./settingsPages";
import { backTarget, lastProject } from "./lastProject";

const props = defineProps<{ me: UserView }>();
const emit = defineEmits<{ navigate: [] }>();
const groups = computed(() => settingsGroups(props.me.role === "admin"));
// One line per page; on short screens (or with 管理) the list can still scroll: bring the current page into view.
const list = ref<HTMLElement>();
onMounted(() => list.value?.querySelector<HTMLElement>("[aria-current=page]")?.scrollIntoView?.({ block: "nearest" }));
const name = computed(
  () => props.me.display_name || props.me.email.split("@")[0],
);
</script>

<template>
  <nav
    :aria-label="$t('设置')"
    class="flex h-full w-[264px] shrink-0 flex-col border-r bg-sidebar"
  >
    <div class="flex h-14 items-center gap-2.5 px-[18px] font-semibold">
      <Logo class="size-5" />
      Agent Teams
    </div>
    <div ref="list" class="flex min-h-0 flex-1 flex-col overflow-y-auto overflow-x-hidden overscroll-y-contain px-3 pb-3">
      <RouterLink
        :to="boardLink(me.id, backTarget(lastProject))"
        class="flex h-9 shrink-0 items-center gap-2.5 rounded-lg px-2.5 text-[#4A4843] hover:bg-accent/60 dark:text-muted-foreground"
        @click="emit('navigate')"
      >
        <ArrowLeft class="size-4" :stroke-width="1.8" />
        {{ $t("返回项目") }}
      </RouterLink>
      <template v-for="g in groups" :key="g.title">
        <span class="block px-2.5 pb-1.5 pt-4 text-xs text-muted-foreground">{{
          g.title
        }}</span>
        <RouterLink
          v-for="i in g.items"
          :key="i.to"
          v-slot="{ href, navigate, isActive }"
          :to="i.to"
          custom
        >
          <a
            :href="href"
            :title="i.hint"
            :aria-current="isActive ? 'page' : undefined"
            :class="
              cn(
                'flex h-8 shrink-0 items-center gap-2.5 rounded-lg px-2.5 text-sm',
                isActive ? 'bg-accent font-semibold' : 'hover:bg-accent/60',
              )
            "
            @click="
              (e) => {
                navigate(e);
                emit('navigate');
              }
            "
          >
            <component :is="i.icon" class="size-4 shrink-0" :stroke-width="1.8" />
            <span class="truncate">{{ i.label }}</span>
          </a>
        </RouterLink>
      </template>
    </div>
    <div class="flex items-center gap-2.5 border-t p-3">
      <Initial :name="name" bg="#F4E3D7" fg="#A24E1E" :size="32" round />
      <span class="flex flex-col">
        <span class="text-[13px]">{{ name }}</span>
        <span class="text-[11px] text-muted-foreground">{{
          me.role === "admin" ? $t("管理员") : $t("成员")
        }}</span>
      </span>
    </div>
  </nav>
</template>
