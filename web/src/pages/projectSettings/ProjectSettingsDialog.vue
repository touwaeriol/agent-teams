<script setup lang="ts">
// 项目设置 over the project's page. As a dialog: the sections in two groups on the left, the open one on the right. As a
// sheet (phones, tablet apps): /projects/:pid/settings is the list and each section a page behind it, with the system's
// back. Switches and selects save at once; text saves on blur (the name) or with its button (goal, instructions, memory).
import { BarChart3, Bell, Brain, ChevronLeft, ChevronRight, Cpu, FolderGit2, Globe, Target, Users, Workflow } from "lucide-vue-next";
import { computed, defineAsyncComponent, watch, type Component } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useProjectBrowser } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import AdaptiveSheet from "@/components/common/AdaptiveSheet.vue";
import { $t } from "@/i18n";
import { goBackIf } from "@/lib/back";
import { service } from "@/lib/browser/service";
import { SETTINGS_GROUPS, sectionLabel, settingsPath, type SettingsSection } from "@/lib/projectSettings";
import { useSheetForm } from "@/lib/sheet";
import { cn } from "@/lib/utils";
import DeliverySection from "./DeliverySection.vue";
import EnvironmentSection from "./EnvironmentSection.vue";
import GeneralSection from "./GeneralSection.vue";
import MemorySection from "./MemorySection.vue";
import ModelsSection from "./ModelsSection.vue";
import NotifySection from "./NotifySection.vue";
import RolesSection from "./RolesSection.vue";
import UsageSection from "./UsageSection.vue";

const props = defineProps<{ project: ProjectView; section: SettingsSection }>();
const emit = defineEmits<{ section: [section: SettingsSection]; close: [] }>();

const ICONS: Record<SettingsSection, Component> = {
  general: Target,
  environment: FolderGit2,
  delivery: Workflow,
  notifications: Bell,
  browser: Globe,
  models: Cpu,
  roles: Users,
  memory: Brain,
  usage: BarChart3,
};

const BrowserSection = defineAsyncComponent(() => import("@/components/browser/BrowserSection.vue"));
/** 浏览器 is a section only where there is a browser service. */
const browser = useProjectBrowser(() => props.project.id);
const groups = computed(() => SETTINGS_GROUPS.map((g) => ({ ...g, items: g.items.filter((s) => s.id !== "browser" || browser.data.value !== null) })));
watch(
  () => props.section === "browser" && !service.up.value,
  (gone) => gone && emit("section", "general"),
);

const route = useRoute();
const router = useRouter();
const form = useSheetForm();
const dialog = computed(() => form.value === "dialog");
/** The section in the address; none is the sheet's list. */
const inAddress = computed(() => String(route.params.section ?? ""));
const list = computed(() => !dialog.value && !inAddress.value);

// An address of before the regrouping (…/settings/advanced) becomes that of the section shown for it.
watch(
  () => inAddress.value !== "" && inAddress.value !== props.section,
  (moved) => moved && emit("section", props.section),
  { immediate: true },
);

const open = (id: SettingsSection) => (dialog.value ? emit("section", id) : void router.push(settingsPath(props.project.id, id)));
function backToList() {
  const path = settingsPath(props.project.id);
  goBackIf(router, path, (b) => b.path === path);
}
const close = (o: boolean) => !o && emit("close");
</script>

<template>
  <AdaptiveSheet
    :open="true"
    class="at-dialog at-dialog-flush flex h-[min(820px,92vh)] max-h-[90vh] w-[calc(100%-2rem)] max-w-[980px] flex-col overflow-hidden !rounded-[14px]"
    sheet-class="at-sheet-flush"
    width="980px"
    detent="large"
    :title="$t('项目设置')"
    :aria-label="$t('{name} 的设置', { name: project.name })"
    @update:open="close"
  >
    <template #header>
      <div v-if="dialog" class="flex h-14 shrink-0 items-center border-b px-5">
        <h2 class="text-[15px] font-medium">{{ $t("项目设置") }}</h2>
        <span class="sr-only">{{ $t("{name} 的设置", { name: project.name }) }}</span>
      </div>
      <h2 v-else-if="list" class="text-[17px] font-semibold leading-6">{{ $t("项目设置") }}</h2>
      <div v-else class="flex min-w-0 items-center gap-1">
        <button
          type="button"
          data-settings-back
          class="tap-area -ml-2 inline-flex h-8 shrink-0 items-center gap-0.5 rounded-lg px-1.5 text-[14px] font-medium text-muted-foreground hover:bg-raised hover:text-foreground"
          :aria-label="$t('返回设置列表')"
          @click="backToList"
        >
          <ChevronLeft class="size-5" />{{ $t("项目设置") }}
        </button>
        <span class="text-muted-foreground/40" aria-hidden="true">/</span>
        <h2 class="truncate text-[16px] font-semibold leading-6">{{ sectionLabel(section) }}</h2>
      </div>
    </template>

    <nav v-if="list" :aria-label="$t('设置分区')" data-settings-list class="scroll-thin flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-8 pt-2">
      <div v-for="g in groups" :key="g.title" class="flex flex-col gap-1.5">
        <span class="px-1 text-xs font-medium text-muted-foreground">{{ g.title }}</span>
        <div class="flex flex-col divide-y overflow-hidden rounded-xl border bg-background">
          <button v-for="s in g.items" :key="s.id" type="button" :data-settings-nav="s.id" class="flex min-h-[46px] items-center gap-3 px-3.5 py-2.5 text-left text-[15px] transition-colors hover:bg-raised active:bg-raised" @click="open(s.id)">
            <component :is="ICONS[s.id]" class="size-[18px] shrink-0 text-muted-foreground" />
            <span class="min-w-0 flex-1 truncate font-medium">{{ s.label }}</span>
            <ChevronRight class="size-4 shrink-0 text-muted-foreground/70" />
          </button>
        </div>
      </div>
    </nav>
    <div v-else class="flex h-full min-h-0 min-w-0 flex-1">
      <nav v-if="dialog" :aria-label="$t('设置分区')" class="scroll-thin flex w-[212px] shrink-0 flex-col gap-3.5 overflow-y-auto border-r p-3">
        <div v-for="g in groups" :key="g.title" class="flex flex-col gap-0.5">
          <span class="px-2.5 pb-1 text-xs font-medium text-muted-foreground">{{ g.title }}</span>
          <button
            v-for="s in g.items"
            :key="s.id"
            type="button"
            :data-settings-nav="s.id"
            :aria-current="section === s.id ? 'page' : undefined"
            :class="
              cn(
                'flex h-9 shrink-0 items-center gap-2.5 rounded-lg px-2.5 text-left text-[13.5px] outline-none focus-visible:ring-2 focus-visible:ring-ring [&_svg]:size-4 [&_svg]:shrink-0',
                section === s.id ? 'bg-accent font-medium' : 'text-foreground/80 hover:bg-raised',
              )
            "
            @click="open(s.id)"
          >
            <component :is="ICONS[s.id]" />
            <span class="truncate">{{ s.label }}</span>
          </button>
        </div>
      </nav>
      <div :key="section" data-settings-content class="scroll-thin min-h-0 min-w-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-y-contain px-5 pb-8 pt-4 [overflow-wrap:anywhere]">
        <EnvironmentSection v-if="section === 'environment'" :project="project" />
        <BrowserSection v-else-if="section === 'browser'" :project="project" />
        <DeliverySection v-else-if="section === 'delivery'" :project="project" />
        <NotifySection v-else-if="section === 'notifications'" :project="project" />
        <ModelsSection v-else-if="section === 'models'" :project="project" />
        <RolesSection v-else-if="section === 'roles'" :project="project" />
        <MemorySection v-else-if="section === 'memory'" :project="project" />
        <UsageSection v-else-if="section === 'usage'" :pid="project.id" />
        <GeneralSection v-else :project="project" @close="emit('close')" />
      </div>
    </div>
  </AdaptiveSheet>
</template>
