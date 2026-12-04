<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * Deliverables as one row of compact tags instead of a column of cards: one tag per kind
 * (「8 个文档」) opening that kind's list (a popover; a bottom sheet on phones), and one per PR
 * (「#91」, GitHub in a new tab). Used at a finished thread's end and by messages citing many.
 */
import { GitPullRequest } from "lucide-vue-next";
import { computed, ref } from "vue";
import type { DeliverableView } from "@/api/views";
import BottomSheet from "@/components/common/BottomSheet.vue";
import { useSingleColumn } from "@/components/shell/nav";
import { groupByKind } from "@/lib/deliverableGroups";
import { fileIcon } from "@/lib/library";
import { deliverableKind, onePRLook, type ThreadPR } from "@/lib/present";
import { safeHref } from "@/lib/safeurl";
import { cn } from "@/lib/utils";
import { CARD_BORDER } from "./chatcards/style";
import DeliverableKindList from "./DeliverableKindList.vue";
import { FILE_ICONS } from "./fileIcons";

const props = withDefaults(defineProps<{ pid: string; items: DeliverableView[]; prs?: ThreadPR[] }>(), { prs: () => [] });
const phone = useSingleColumn();
const groups = computed(() =>
  groupByKind(props.items).map((g) => {
    const look = deliverableKind(g.kind);
    return { ...g, look, icon: FILE_ICONS[fileIcon({ kind: g.kind, detail: {} })], text: $t("{n} 个{kind}", { n: g.items.length, kind: look.label }) };
  }),
);
/** The kind whose list is open ("" = none); one at a time. */
const openKind = ref("");
/** The kind shown last: kept after closing so the popover or sheet does not empty while it animates out. */
const shownKind = ref("");
/** Bumped on every open: a reopened list starts folded again. */
const opens = ref(0);
const shown = computed(() => groups.value.find((g) => g.kind === shownKind.value));
const sheetOpen = computed({ get: () => phone.value && openKind.value !== "", set: (on: boolean) => !on && close() });
function setOpen(kind: string, on: boolean) {
  if (on) {
    openKind.value = shownKind.value = kind;
    opens.value++;
    return;
  }
  if (openKind.value === kind) close();
}
const close = () => (openKind.value = "");
/** A PR tag links to GitHub when its URL is safe, else it is plain text. */
const prLink = (p: ThreadPR) => {
  const href = safeHref(p.url);
  return href ? { tag: "a", attrs: { href, target: "_blank", rel: "noreferrer" } } : { tag: "span", attrs: {} };
};

const TAG = cn(CARD_BORDER, "inline-flex h-8 max-w-full items-center gap-1.5 rounded-full bg-panel px-3 text-xs text-foreground/80 transition-colors hover:bg-raised dark:border-border");
</script>

<template>
  <div class="flex flex-wrap items-center gap-1.5" data-deliverable-tags>
    <el-popover
      v-for="g in groups"
      :key="g.kind"
      :visible="!phone && openKind === g.kind"
      :disabled="phone"
      trigger="click"
      placement="top-start"
      :width="320"
      :show-arrow="false"
      :persistent="false"
      popper-class="!p-1.5 !rounded-xl"
      @update:visible="(on: boolean) => setOpen(g.kind, on)"
    >
      <template #reference>
        <button type="button" :class="cn(TAG, openKind === g.kind && 'bg-raised')" aria-haspopup="dialog" data-kind-tag :data-kind="g.kind" @click="phone && setOpen(g.kind, true)">
          <component :is="g.icon" aria-hidden="true" class="size-3.5 shrink-0" :style="{ color: g.look.fg }" :stroke-width="1.8" />
          <span class="truncate">{{ g.text }}</span>
        </button>
      </template>
      <div class="px-2 pb-1 pt-0.5 text-xs text-muted-foreground">{{ g.text }}</div>
      <div class="max-h-[min(360px,60vh)] overflow-y-auto">
        <DeliverableKindList v-if="shownKind === g.kind" :key="opens" :pid="pid" :items="g.items" @pick="close" />
      </div>
    </el-popover>
    <component
      :is="prLink(p).tag"
      v-for="p in prs"
      :key="`${p.repo}#${p.number}`"
      v-bind="prLink(p).attrs"
      :class="TAG"
      :title="p.repo ? `${p.repo} #${p.number}` : `PR #${p.number}`"
      data-pr-tag
    >
      <GitPullRequest aria-hidden="true" :style="{ color: onePRLook(p).tone }" class="size-3.5 shrink-0" :stroke-width="1.8" />
      <span class="tabular-nums">#{{ p.number }}</span>
    </component>
    <BottomSheet v-if="phone" v-model:open="sheetOpen" fit :title="shown?.text">
      <DeliverableKindList v-if="shown" :key="opens" :pid="pid" :items="shown.items" @pick="close" />
    </BottomSheet>
  </div>
</template>
