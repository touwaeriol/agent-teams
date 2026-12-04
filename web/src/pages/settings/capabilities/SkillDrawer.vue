<script setup lang="ts">
// A skill, read-only: its files (pick one to read) and, for my own, 重新上传 (same name replaces
// the files), 换图标 and 删除. Skills change only by uploading again.
import BottomSheet from "@/components/common/BottomSheet.vue";
import { useSheetForm } from "@/lib/sheet";
import { ElDrawer } from "element-plus";
import { $t } from "@/i18n";
import { computed, ref, watch } from "vue";
import { useSkillFiles } from "@/api/queries";
import type { SkillFile, SkillView } from "@/api/views";
import FolderButton from "@/components/app/library/FolderButton.vue";
import Loading from "@/components/common/Loading.vue";
import { cn } from "@/lib/utils";
import IconPicker from "./IconPicker.vue";
import ItemIcon from "./ItemIcon.vue";
import { skillItem } from "./caps";

const props = defineProps<{ skill: SkillView | null; uploading: boolean }>();
const emit = defineEmits<{ close: []; upload: [files: SkillFile[]]; icon: [icon: string]; remove: [] }>();
const files = useSkillFiles(() => props.skill?.name ?? "");
const list = computed(() => files.data.value?.files ?? []);
const picked = ref("SKILL.md");
watch(
  () => props.skill?.name,
  () => (picked.value = "SKILL.md"),
);
/** A side drawer on the desktop, a large sheet on phones and tablets. */
const form = useSheetForm();
const shell = computed(() =>
  form.value === "dialog"
    ? { is: ElDrawer, props: { modelValue: !!props.skill, size: "min(880px, 100vw)", withHeader: false, appendToBody: true, onClose: () => emit("close") } }
    : { is: BottomSheet, props: { open: !!props.skill, "onUpdate:open": (o: boolean) => o || emit("close"), detent: "large", class: "at-sheet-flush", ariaLabel: props.skill?.name } },
);
const shown = computed(() => list.value.find((f) => f.path === picked.value) ?? list.value[0]);
</script>

<template>
  <component :is="shell.is" v-bind="shell.props">
    <div v-if="skill" class="flex h-full flex-col gap-5 p-6">
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div class="flex min-w-0 items-start gap-4">
          <ItemIcon :name="skill.name" :icon="skill.icon" :builtin="skill.builtin" :size="56" />
          <div class="flex min-w-0 flex-col gap-1">
            <h2 class="text-xl font-semibold">{{ skill.name }}</h2>
            <span class="text-xs text-muted-foreground">{{ skillItem(skill).meta }}</span>
            <span class="text-sm text-[#4A4843] dark:text-foreground/80">{{ skill.description }}</span>
          </div>
        </div>
        <div v-if="!skill.builtin" class="flex flex-wrap items-center gap-2">
          <IconPicker :has-icon="!!skill.icon" @pick="(icon: string) => emit('icon', icon)" />
          <FolderButton :pending="uploading" :label="$t('重新上传')" @files="(f: SkillFile[]) => emit('upload', f)" />
          <el-button size="small" class="!ml-0 !text-destructive" @click="emit('remove')">{{ $t("删除") }}</el-button>
        </div>
      </div>
      <p class="rounded-lg bg-raised px-3.5 py-2.5 text-[13px] text-[#4A4843] dark:text-foreground/80">
        {{ $t("技能在这里只能查看。要改内容，在本地改好文件夹再“重新上传”（同名覆盖），名称和说明取自 SKILL.md。") }}
      </p>
      <Loading v-if="files.isLoading.value" />
      <div v-else class="grid min-h-0 flex-1 gap-4 md:grid-cols-[220px_minmax(0,1fr)]">
        <nav class="flex flex-col gap-0.5 self-start rounded-xl border bg-panel p-2">
          <button
            v-for="f in list"
            :key="f.path"
            type="button"
            :class="cn('truncate rounded-lg px-2.5 py-1.5 text-left font-mono text-xs', f.path === shown?.path ? 'bg-raised font-medium' : 'text-muted-foreground hover:bg-raised/60')"
            @click="picked = f.path"
          >
            {{ f.path }}
          </button>
        </nav>
        <section class="flex min-h-0 flex-col overflow-hidden rounded-xl border bg-panel">
          <div class="flex items-center justify-between border-b px-4 py-2.5 text-[13px]">
            <span class="font-mono">{{ shown?.path }}</span>
            <span class="text-xs text-muted-foreground">{{ $t("只读") }}</span>
          </div>
          <pre class="m-0 min-h-0 flex-1 overflow-auto whitespace-pre-wrap p-4 font-mono text-[13px] leading-relaxed">{{ shown?.content }}</pre>
        </section>
      </div>
    </div>
  </component>
</template>
