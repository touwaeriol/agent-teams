<script setup lang="ts">
// What to do with the picked tasks. Wider windows: a floating bar over the bottom of the page, above the message box.
// One column: 取消 / 已选 N / 全选 in the top bar's place, and the actions in the message box's. The page provides the
// two places (SELECTION_TOP, SELECTION_BOTTOM).
import { $t } from "@/i18n";
import { Archive, ArchiveRestore, CircleCheck, MoreHorizontal, X } from "lucide-vue-next";
import { computed } from "vue";
import type { BatchAction } from "@/api/views";
import { whyNone } from "@/components/app/threadBatch";
import { usePlatform } from "@/lib/platform";
import { SELECTION_BOTTOM, SELECTION_TOP } from "./milestones";
import { useTaskList } from "./useTaskList";

const list = useTaskList();
/** As tall as the NavBar it covers. */
const android = usePlatform().platform === "android";
const count = computed(() => list.picked.value.length);
const LOOK = { complete: { icon: CircleCheck, label: $t("解决") }, archive: { icon: Archive, label: $t("归档") }, unarchive: { icon: ArchiveRestore, label: $t("取消归档") } };
/** 取消归档 only when an archived task is picked. */
const actions = computed(() =>
  (["complete", "archive", "unarchive"] as const).flatMap((id: BatchAction & keyof typeof LOOK) => {
    const plan = list.plan(id, list.picked.value);
    return id === "unarchive" && !plan.apply.length ? [] : [{ id, ...LOOK[id], n: plan.apply.length, why: whyNone(plan) }];
  }),
);
const run = (a: { id: BatchAction; n: number }) => a.n && list.act(a.id, list.picked.value);
/** The menu of what is picked: a single task's own full one, else the batch's. */
function more(e: MouseEvent) {
  const r = (e.currentTarget as Element).getBoundingClientRect();
  list.openMenu(count.value === 1 ? list.picked.value[0] : null, { x: r.left, y: r.top - 4 });
}
const ACTION = "flex items-center justify-center gap-1.5 font-medium transition-colors aria-disabled:cursor-default aria-disabled:opacity-40";
</script>

<template>
  <template v-if="list.single.value">
    <Teleport defer :to="`#${SELECTION_TOP}`">
      <div :class="['absolute inset-x-0 top-0 z-30 flex box-content items-center border-b bg-background px-2 pt-[var(--safe-top)]', android ? 'h-16' : 'h-14']" data-selection-top>
        <button type="button" class="h-11 min-w-16 px-2 text-left text-[15px] text-info" @click="list.clear">{{ $t("取消") }}</button>
        <span class="flex-1 text-center text-[15px] font-semibold" aria-live="polite">{{ $t("已选 {n}", { n: count }) }}</span>
        <button type="button" class="h-11 min-w-16 px-2 text-right text-[15px] text-info" @click="list.pickAll">{{ $t("全选") }}</button>
      </div>
    </Teleport>
    <Teleport defer :to="`#${SELECTION_BOTTOM}`">
      <div role="toolbar" :aria-label="$t('批量操作')" class="absolute inset-x-0 bottom-0 z-20 flex min-h-full items-center gap-2 border-t bg-background px-3 py-2" data-selection-bar>
        <button v-for="a in actions" :key="a.id" type="button" :aria-disabled="!a.n" :class="[ACTION, 'h-11 flex-1 rounded-xl bg-raised text-[15px] active:bg-border']" :data-act="a.id" @click="run(a)">
          <component :is="a.icon" class="size-[18px]" :stroke-width="1.8" />{{ a.label }} {{ a.n }}
        </button>
        <button type="button" :class="[ACTION, 'h-11 flex-1 rounded-xl bg-raised text-[15px] active:bg-border']" data-act="more" @click="more"><MoreHorizontal class="size-[18px]" :stroke-width="1.8" />{{ $t("更多") }}</button>
      </div>
    </Teleport>
  </template>
  <Teleport v-else defer :to="`#${SELECTION_BOTTOM}`">
    <div class="pointer-events-none absolute inset-x-0 bottom-full z-20 flex justify-center px-4 pb-3">
      <div role="toolbar" :aria-label="$t('批量操作')" class="pointer-events-auto flex h-11 items-center gap-0.5 rounded-xl border bg-popover pl-1 pr-1.5 text-[13px] shadow-lg" data-selection-bar>
        <button type="button" class="flex size-8 items-center justify-center rounded-lg text-muted-foreground hover:bg-raised hover:text-foreground" :aria-label="$t('取消选择')" :title="$t('取消选择（Esc）')" @click="list.clear"><X class="size-4" :stroke-width="1.8" /></button>
        <span class="whitespace-nowrap pl-0.5 pr-2.5 tabular-nums text-muted-foreground" aria-live="polite">{{ $t("已选 {n}", { n: count }) }}</span>
        <span class="mr-1 h-5 w-px bg-border" aria-hidden="true" />
        <el-tooltip v-for="a in actions" :key="a.id" :content="a.why" :disabled="Boolean(a.n)" placement="top" effect="dark" :show-arrow="false">
          <button type="button" :aria-disabled="!a.n" :class="[ACTION, 'h-8 whitespace-nowrap rounded-lg px-2.5 tabular-nums', a.n ? 'hover:bg-raised' : '']" :data-act="a.id" @click="run(a)">
            <component :is="a.icon" class="size-4" :stroke-width="1.8" />{{ a.label }} {{ a.n }}
          </button>
        </el-tooltip>
        <button type="button" class="flex size-8 items-center justify-center rounded-lg hover:bg-raised" :aria-label="$t('更多')" data-act="more" @click="more"><MoreHorizontal class="size-4" :stroke-width="1.8" /></button>
      </div>
    </div>
  </Teleport>
</template>
