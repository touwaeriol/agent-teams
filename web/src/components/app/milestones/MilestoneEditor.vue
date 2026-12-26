<script setup lang="ts">
// The milestones being edited: the coordinator's draft the user confirms, or the confirmed ones (保存). The whole list is
// saved over the version it was made from; when somebody changed it meanwhile, the user takes the new one first.
import { $t } from "@/i18n";
import { useQueryClient } from "@tanstack/vue-query";
import { ArrowDown, ArrowUp, GripVertical, Plus, Trash2 } from "lucide-vue-next";
import { computed, nextTick, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { milestones as milestoneActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, waitingKeys } from "@/api/queries";
import type { MilestoneInput, MilestoneList } from "@/api/views";
import Callout from "@/components/common/Callout.vue";
import IconButton from "@/components/common/IconButton.vue";
import { useDragSort } from "@/lib/dragSort";
import { toast } from "@/lib/toast";
import { cn } from "@/lib/utils";
import { itemsProblem, moveRow, newRow, rowsOf, rowsToItems, type MilestoneRow } from "./milestones";

const props = defineProps<{ pid: string; list: MilestoneList }>();
const emit = defineEmits<{ close: [] }>();
const router = useRouter();
const qc = useQueryClient();
const box = ref<HTMLElement | null>(null);

const draft = computed(() => props.list.state === "draft");
const base = ref(props.list);
const rows = ref<MilestoneRow[]>(rowsOf(props.list.items));
const dirty = computed(() => JSON.stringify(rowsToItems(rows.value)) !== JSON.stringify(rowsToItems(rowsOf(base.value.items))));
const stale = computed(() => props.list.rev !== base.value.rev);
function load() {
  base.value = props.list;
  rows.value = rowsOf(props.list.items);
}
watch(stale, (s) => s && !dirty.value && load());

const change = (key: string, patch: Partial<MilestoneRow>) => (rows.value = rows.value.map((r) => (r.key === key ? { ...r, ...patch } : r)));
const move = (key: string, by: number) => (rows.value = moveRow(rows.value, rows.value.findIndex((r) => r.key === key), by));
const remove = (key: string) => (rows.value = rows.value.filter((r) => r.key !== key));
async function add() {
  rows.value = [...rows.value, newRow()];
  await nextTick();
  [...(box.value?.querySelectorAll<HTMLInputElement>("input[data-ms-title]") ?? [])].at(-1)?.focus();
}

const sorter = useDragSort({
  enabled: () => rows.value.length > 1,
  onDrop: (_group, order) => (rows.value = order.flatMap((k) => rows.value.find((r) => r.key === k) ?? [])),
});
const shown = computed(() => sorter.order("milestones", rows.value.map((r) => ({ ...r, id: r.key }))));
const ARROWS: Record<string, number> = { ArrowUp: -1, ArrowDown: 1 };
function onHandleKey(e: KeyboardEvent, key: string) {
  if (!ARROWS[e.key]) return;
  e.preventDefault();
  move(key, ARROWS[e.key]);
}

const save = useAction((items: MilestoneInput[]) => milestoneActions.save(props.pid, base.value.rev, items), {
  invalidate: () => [keys.home(props.pid), ...waitingKeys(props.pid)],
  onSuccess: (list) => {
    toast.success(draft.value ? $t("里程碑已确认，统筹会照着安排任务") : $t("里程碑已保存"));
    qc.setQueryData(keys.milestones(props.pid), list);
    emit("close");
  },
});
function submit() {
  const items = rowsToItems(rows.value);
  const problem = itemsProblem(items);
  if (problem) return toast.warning(problem);
  save.mutate(items, { onError: () => void qc.invalidateQueries({ queryKey: keys.milestones(props.pid) }) });
}

const INPUT = "h-9 w-full rounded-lg border border-input bg-well px-3 text-[13px] text-foreground outline-none transition-colors placeholder:text-muted-foreground/75 focus:border-foreground/50 touch:text-base";
</script>

<template>
  <section ref="box" class="flex flex-col gap-2.5" :data-milestone-editor="draft ? 'draft' : 'edit'">
    <div class="flex flex-wrap items-center gap-2">
      <h2 class="text-[14px] font-semibold">{{ draft ? $t("确认里程碑") : $t("编辑里程碑") }}</h2>
      <span v-if="draft" class="rounded-full bg-warn/15 px-2 py-0.5 text-xs font-medium text-warn">{{ $t("等你确认") }}</span>
    </div>
    <p v-if="draft" class="text-[13px] leading-5 text-muted-foreground">{{ $t("统筹按项目目标拆好了里程碑。名称、完成标准和顺序可以直接改。") }}</p>
    <Callout v-if="stale" tone="warn" data-milestone-stale>
      {{ $t("里程碑刚被改过，和你正在改的不一样。") }}
      <button type="button" class="font-medium underline" @click="load">{{ $t("换成最新的") }}</button>
    </Callout>

    <div class="divide-y rounded-xl border bg-panel" data-drag-group="milestones">
      <div v-for="(row, i) in shown" :key="row.key" :data-drag-id="row.key" :class="cn('flex items-start gap-2 p-3', sorter.dragging.value === row.key && 'z-10 bg-panel shadow-md ring-1 ring-ring')" data-milestone-edit-row>
        <button
          type="button"
          class="tap-area mt-1.5 flex size-6 shrink-0 cursor-grab touch-none select-none items-center justify-center rounded text-muted-foreground hover:bg-raised hover:text-foreground active:cursor-grabbing disabled:cursor-default disabled:opacity-35"
          :disabled="rows.length < 2"
          :aria-label="$t('拖动排序：第 {n} 个里程碑', { n: i + 1 })"
          @pointerdown="(e: PointerEvent) => sorter.press(e, 'milestones', row.key, rows.map((r) => r.key))"
          @keydown="(e: KeyboardEvent) => onHandleKey(e, row.key)"
        >
          <GripVertical class="size-4" :stroke-width="1.8" />
        </button>
        <div class="flex min-w-0 flex-1 flex-col gap-2">
          <input :value="row.title" type="text" maxlength="200" data-ms-title :aria-label="$t('里程碑名称')" :placeholder="$t('里程碑名称，例如：能建项目、能开工')" :class="cn(INPUT, 'font-medium')" @input="(e) => change(row.key, { title: (e.target as HTMLInputElement).value })" />
          <el-input :model-value="row.doneWhen" type="textarea" :autosize="{ minRows: 1 }" resize="none" class="[&_textarea]:text-[13px] touch:[&_textarea]:text-base" maxlength="1000" :aria-label="$t('完成标准')" :placeholder="$t('做到什么算完成，例如：从新建项目到第一次分派不用离开网页')" @update:model-value="(doneWhen: string) => change(row.key, { doneWhen })" />
        </div>
        <div class="flex shrink-0 items-center single:flex-col">
          <IconButton :label="$t('上移')" :disabled="i === 0" class="disabled:opacity-35" @click="move(row.key, -1)"><ArrowUp :stroke-width="1.9" /></IconButton>
          <IconButton :label="$t('下移')" :disabled="i === shown.length - 1" class="disabled:opacity-35" @click="move(row.key, 1)"><ArrowDown :stroke-width="1.9" /></IconButton>
          <IconButton :label="$t('删除')" class="hover:text-destructive" @click="remove(row.key)"><Trash2 :stroke-width="1.8" /></IconButton>
        </div>
      </div>
      <p v-if="!shown.length" class="p-4 text-center text-xs text-muted-foreground">{{ $t("还没有里程碑，点「加一个」添加。") }}</p>
    </div>
    <p v-if="!draft" class="text-xs text-muted-foreground">{{ $t("删掉的里程碑，任务会留在「没归到里程碑的任务」里。") }}</p>

    <!-- Sticks above the message box, so saving is in view however long the list is. -->
    <div class="sticky bottom-0 z-[5] -mx-1 flex flex-wrap items-center gap-2 bg-background px-1 py-2.5" data-milestone-actions>
      <el-button type="primary" size="small" class="!ml-0" :loading="save.isPending.value" :disabled="stale" data-milestone-save @click="submit">{{ draft ? $t("按这个开始") : $t("保存") }}</el-button>
      <el-button v-if="draft" size="small" class="!ml-0" @click="router.push(`/projects/${pid}`)">{{ $t("和统筹商量") }}</el-button>
      <el-button v-else size="small" class="!ml-0" @click="emit('close')">{{ $t("取消") }}</el-button>
      <el-button size="small" class="!ml-0" @click="add"><Plus class="size-3.5" /> {{ $t("加一个") }}</el-button>
    </div>
  </section>
</template>
