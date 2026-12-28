<script setup lang="ts">
// The project name in the header opens this: search, every project, 新建项目. Wider windows get a dropdown; on
// phones the name is a capsule in the top bar that opens a 切换项目 sheet (design #107 §2), which also keeps the
// way to the project's home page the capsule used to be.
import { $t } from "@/i18n";
import { Check, ChevronDown, ChevronRight, Home, Plus, Search } from "lucide-vue-next";
import { computed, ref } from "vue";
import { useRouter } from "vue-router";
import { useProjects } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import ProjectIcon from "@/components/app/ProjectIcon.vue";
import AdaptiveSheet from "@/components/common/AdaptiveSheet.vue";
import DropdownMenu from "@/components/common/DropdownMenu.vue";
import { useIsMobile } from "@/lib/media";
import { useProjectPlaces } from "@/stores/projectUi";
import { switchableProjects } from "./projects";

const props = defineProps<{ project: ProjectView }>();
const router = useRouter();
const places = useProjectPlaces();
const projects = useProjects();
const phone = useIsMobile();
const q = ref("");
const sheet = ref(false);
const list = computed(() => switchableProjects(projects.data.value ?? [], props.project.id, q.value));
const go = (command: string) => {
  sheet.value = false;
  const p = (projects.data.value ?? []).find((x) => x.id === command);
  void router.push(command === "new" ? "/projects/new" : command === "home" ? `/projects/${props.project.id}/overview` : p ? places.project(p) : `/projects/${command}`);
};
const vFocus = { mounted: (el: HTMLElement) => setTimeout(() => el.focus(), 0) };
const ROW = "flex min-h-12 w-full items-center gap-3 px-4 py-2 text-left text-[15px] active:bg-raised";
</script>

<template>
  <template v-if="phone">
    <button
      type="button"
      :aria-label="$t('切换项目')"
      :aria-expanded="sheet"
      class="flex h-10 min-w-0 max-w-full items-center gap-2 rounded-full border border-[#E7E5E0] bg-panel pl-1.5 pr-3 shadow-[0_1px_2px_rgba(0,0,0,0.05)] active:bg-raised dark:border-border"
      data-project-capsule
      @click="sheet = true"
    >
      <ProjectIcon :project="project" :size="28" />
      <span class="truncate text-[14px] font-semibold">{{ project.name }}</span>
      <ChevronDown class="size-4 shrink-0 text-muted-foreground" :stroke-width="1.8" />
    </button>
    <AdaptiveSheet v-model:open="sheet" :title="$t('切换项目')" sheet-class="at-sheet-flush" @closed="q = ''">
      <label class="mx-4 mb-2 flex h-10 shrink-0 items-center gap-2 rounded-[10px] bg-raised px-3 text-muted-foreground">
        <Search class="size-4" :stroke-width="1.8" />
        <input v-model="q" type="search" :placeholder="$t('搜索项目')" class="min-w-0 flex-1 bg-transparent text-[15px] text-foreground outline-none" />
      </label>
      <div class="scroll-thin min-h-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-y-contain pb-2" data-project-switch-list>
        <button type="button" :class="ROW" @click="go('home')">
          <Home class="size-5 text-muted-foreground" :stroke-width="1.8" />
          <span class="min-w-0 flex-1 truncate">{{ $t("{name} 项目首页", { name: project.name }) }}</span>
          <ChevronRight class="size-4 text-muted-foreground" :stroke-width="1.8" />
        </button>
        <div class="mx-4 my-1 border-t" />
        <button v-for="p in list" :key="p.id" type="button" :class="ROW" :aria-current="p.id === project.id || undefined" @click="go(p.id)">
          <ProjectIcon :project="p" :size="32" />
          <span class="min-w-0 flex-1">
            <span class="block truncate font-medium">{{ p.name }}</span>
            <!-- The one-line description can no longer be edited: only for a project without a goal. -->
            <span v-if="p.goal || p.description" class="block truncate text-[13px] text-muted-foreground" data-project-about>{{ p.goal || p.description }}</span>
          </span>
          <Check v-if="p.id === project.id" class="size-5 text-primary" :stroke-width="2" />
        </button>
        <p v-if="list.length === 0" class="px-4 py-3 text-[13px] text-muted-foreground">{{ $t("没有匹配的项目") }}</p>
        <div class="mx-4 my-1 border-t" />
        <button type="button" :class="ROW" @click="go('new')">
          <Plus class="size-5 text-muted-foreground" :stroke-width="1.8" />
          <span class="flex-1">{{ $t("新建项目") }}</span>
        </button>
      </div>
    </AdaptiveSheet>
  </template>
  <!-- Beside 首页 / 统筹 the name is cut first, down to the icon and the arrow. -->
  <DropdownMenu v-else bare class="min-w-[60px] shrink-[99999]" @command="go" @open="(open: boolean) => !open && (q = '')">
    <button type="button" :aria-label="$t('切换项目')" class="flex h-9 min-w-0 items-center gap-2 rounded-lg px-1.5 hover:bg-raised aria-expanded:bg-raised">
      <ProjectIcon :project="project" :size="24" />
      <span class="truncate text-[15px] font-semibold">{{ project.name }}</span>
      <ChevronDown class="size-4 shrink-0 text-muted-foreground" :stroke-width="1.8" />
    </button>
    <template #menu>
      <div class="w-72 p-1.5">
        <label class="mb-1 flex h-8 items-center gap-2 rounded-md border border-input px-2 text-muted-foreground" @keydown.stop>
          <Search class="size-3.5" :stroke-width="1.8" />
          <input v-model="q" v-focus :placeholder="$t('搜索项目')" class="min-w-0 flex-1 bg-transparent text-[13px] text-foreground outline-none" />
        </label>
        <el-dropdown-menu class="scroll-thin max-h-72 overflow-y-auto !p-0">
          <el-dropdown-item v-for="p in list" :key="p.id" :command="p.id" class="!gap-2.5">
            <ProjectIcon :project="p" :size="20" />
            <span class="min-w-0 flex-1 truncate">{{ p.name }}</span>
            <Check v-if="p.id === project.id" class="text-muted-foreground" />
          </el-dropdown-item>
          <p v-if="list.length === 0" class="px-2 py-3 text-xs text-muted-foreground">{{ $t("没有匹配的项目") }}</p>
        </el-dropdown-menu>
        <el-dropdown-menu class="!p-0">
          <el-dropdown-item command="new" divided><Plus /> {{ $t("新建项目") }}</el-dropdown-item>
        </el-dropdown-menu>
      </div>
    </template>
  </DropdownMenu>
</template>
