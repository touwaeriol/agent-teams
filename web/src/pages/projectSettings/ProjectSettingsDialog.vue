<script setup lang="ts">
// 项目设置 dialog:
// - Desktop & Tablet (>=700px): two-group sidebar nav (完成项目必需 / 增强) on the left, section content on the right.
// - Mobile (<700px): grouped list first, tapping an item enters its secondary page with a back button (no horizontal tabs).
import AdaptiveSheet from "@/components/common/AdaptiveSheet.vue";
import { $t } from "@/i18n";
import { usePane } from "@/lib/layout";
import { SETTINGS_GROUPS, SETTINGS_SECTIONS, type SettingsSection } from "@/lib/projectSettings";
import { useSheetForm } from "@/lib/sheet";
import { cn } from "@/lib/utils";
import { BarChart3, Bell, Brain, ChevronLeft, ChevronRight, Cpu, FolderGit2, Target, Users, Workflow } from "lucide-vue-next";
import { computed, ref, watch, type Component } from "vue";
import { useRoute, useRouter } from "vue-router";
import type { ProjectView } from "@/api/views";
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
  models: Cpu,
  roles: Users,
  memory: Brain,
  usage: BarChart3,
};

const route = useRoute();
const router = useRouter();
const pane = usePane();
const form = useSheetForm();
const dialog = computed(() => form.value === "dialog");
const isMobile = computed(() => pane.value.pane === "compact");

const hasExplicitSection = () => typeof route?.params?.section === "string" && route.params.section.length > 0;
const mobileList = ref(!hasExplicitSection());
watch(
  () => route?.params?.section,
  (sec) => {
    if (typeof sec === "string" && sec.length > 0) mobileList.value = false;
  },
);

const currentLabel = computed(() => SETTINGS_SECTIONS.find((s) => s.id === props.section)?.label ?? $t("项目设置"));

function pickSection(id: SettingsSection) {
  mobileList.value = false;
  emit("section", id);
}

function backToList() {
  mobileList.value = true;
  if (hasExplicitSection()) void router.replace(`/projects/${props.project.id}/settings`);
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
      <div v-else-if="isMobile && !mobileList" class="flex min-w-0 items-center gap-1">
        <button
          type="button"
          data-settings-mobile-back
          class="tap-area -ml-2 inline-flex h-8 shrink-0 items-center gap-0.5 rounded-lg px-1.5 text-[14px] font-medium text-muted-foreground hover:bg-raised hover:text-foreground"
          aria-label="返回设置列表"
          @click="backToList"
        >
          <ChevronLeft class="size-5" />
          <span>{{ $t("项目设置") }}</span>
        </button>
        <span class="text-muted-foreground/40">/</span>
        <h2 class="truncate text-[16px] font-semibold leading-6">{{ currentLabel }}</h2>
      </div>
      <h2 v-else class="text-[17px] font-semibold leading-6">{{ $t("项目设置") }}</h2>
    </template>

    <!-- Mobile Level-1 Grouped List -->
    <div v-if="isMobile && mobileList" data-settings-mobile-list class="scroll-thin flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-8 pt-2">
      <div v-for="g in SETTINGS_GROUPS" :key="g.title" class="flex flex-col gap-1.5">
        <span class="px-1 text-xs font-medium text-muted-foreground">{{ g.title }}</span>
        <div class="flex flex-col divide-y rounded-xl border bg-background">
          <button
            v-for="s in g.items"
            :key="s.id"
            type="button"
            :data-settings-nav="s.id"
            class="flex min-h-[46px] items-center gap-3 px-3.5 py-2.5 text-left text-[15px] transition-colors first:rounded-t-xl last:rounded-b-xl hover:bg-raised active:bg-raised"
            @click="pickSection(s.id)"
          >
            <component :is="ICONS[s.id]" class="size-[18px] shrink-0 text-muted-foreground" />
            <span class="min-w-0 flex-1 truncate font-medium">{{ s.label }}</span>
            <ChevronRight class="size-4 shrink-0 text-muted-foreground/70" />
          </button>
        </div>
      </div>
    </div>

    <!-- Desktop / Tablet Two-Column, or Mobile Level-2 Detail -->
    <div v-else class="flex h-full min-h-0 min-w-0 flex-1">
      <nav
        v-if="!isMobile"
        :aria-label="$t('设置分区')"
        class="scroll-thin flex w-[212px] shrink-0 flex-col gap-0.5 overflow-y-auto border-r p-3"
      >
        <template v-for="(g, gi) in SETTINGS_GROUPS" :key="g.title">
          <span :class="cn('px-2.5 pb-1 text-xs font-medium text-muted-foreground', gi === 0 ? 'pt-0.5' : 'pt-3.5')">
            {{ g.title }}
          </span>
          <button
            v-for="s in g.items"
            :key="s.id"
            type="button"
            :data-settings-nav="s.id"
            :aria-current="section === s.id ? 'page' : undefined"
            :class="
              cn(
                'flex h-9 shrink-0 items-center gap-2.5 rounded-lg px-2.5 text-left text-[13.5px] outline-none focus-visible:ring-2 focus-visible:ring-ring [&_svg]:size-4 [&_svg]:shrink-0',
                section === s.id ? 'bg-accent font-medium text-foreground' : 'text-foreground/80 hover:bg-raised',
              )
            "
            @click="pickSection(s.id)"
          >
            <component :is="ICONS[s.id]" />
            <span class="truncate">{{ s.label }}</span>
          </button>
        </template>
      </nav>

      <div data-settings-content class="scroll-thin min-h-0 min-w-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-y-contain px-5 pb-8 pt-4 [overflow-wrap:anywhere]">
        <EnvironmentSection v-if="section === 'environment'" :project="project" />
        <DeliverySection v-else-if="section === 'delivery'" :project="project" />
        <NotifySection v-else-if="section === 'notifications'" :project="project" />
        <ModelsSection v-else-if="section === 'models'" :project="project" />
        <RolesSection v-else-if="section === 'roles'" :project="project" />
        <MemorySection v-else-if="section === 'memory'" :project="project" @jump-general="pickSection('general')" />
        <UsageSection v-else-if="section === 'usage'" :pid="project.id" />
        <GeneralSection v-else :project="project" @close="emit('close')" />
      </div>
    </div>
  </AdaptiveSheet>
</template>
