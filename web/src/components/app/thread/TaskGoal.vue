<script setup lang="ts">
/**
 * The task's goal, edited in place. Only Enter and 保存 save, because the lead is told about every change; leaving the
 * box keeps it open. Mount it with the thread's id as key: an edit belongs to one task (goalDrafts).
 */
import { Pencil } from "lucide-vue-next";
import { useQueryClient } from "@tanstack/vue-query";
import { computed, nextTick, ref, useId } from "vue";
import { threads as threadActions } from "@/api/actions";
import { patchThread } from "@/api/events";
import { useAction } from "@/api/mutations";
import { threadKeys } from "@/api/queries";
import type { ThreadView } from "@/api/views";
import { $t } from "@/i18n";
import { canEditGoal, GOAL_MAX, goalChange, goalDrafts, goalLength, oneLine } from "./goal";
import { goalOf } from "./task";

const props = defineProps<{ thread: ThreadView }>();
const tid = props.thread.id;
const goal = computed(() => goalOf(props.thread));
const editable = computed(() => canEditGoal(props.thread));
const draft = computed(() => goalDrafts.get(tid));
const length = computed(() => goalLength(draft.value?.text ?? ""));
const over = computed(() => length.value > GOAL_MAX);
const countId = useId();
const root = ref<HTMLElement | null>(null);
const view = ref<HTMLElement | null>(null);
const textarea = () => root.value?.querySelector("textarea");

// `saving` lives in the draft, not in this mutation: coming back to the task during a save mounts a new component.
const qc = useQueryClient();
const save = useAction(
  (next: string) =>
    threadActions.update(tid, { goal: next }).catch((e: unknown) => {
      if (draft.value) draft.value.saving = false;
      throw e;
    }),
  {
    invalidate: () => threadKeys(props.thread.project_id, tid),
    success: () => $t("目标已更新，组长会看到"),
    onSuccess: ({ goal: saved }) => {
      // The answer's goal shows at once; the old one would flash until the refetch.
      patchThread(qc, props.thread.project_id, tid, (t) => ({ ...t, goal: saved }));
      void close();
    },
  },
);

async function edit() {
  const from = oneLine(goal.value);
  goalDrafts.set(tid, { from, text: from });
  await nextTick();
  textarea()?.focus();
  textarea()?.select();
}

/** A click that ends a text selection is for copying; one on text selected before it still edits (the browser clears that selection only afterwards). */
const selected = () => {
  const s = window.getSelection();
  return s && view.value?.contains(s.anchorNode) ? s.toString() : "";
};
let before = "";
function onClick() {
  const now = selected();
  if (now && now !== before) return;
  void edit();
}

async function close() {
  const focused = root.value?.contains(document.activeElement);
  goalDrafts.delete(tid);
  await nextTick();
  if (focused) view.value?.focus({ preventScroll: true });
}

async function onInput(text: string) {
  const d = draft.value;
  if (!d) return;
  d.text = oneLine(text);
  if (d.text === text) return;
  // Replacing the text moves the caret to the end: put it back behind what was pasted.
  const el = textarea();
  const caret = oneLine(text.slice(0, el?.selectionStart ?? text.length)).length;
  await nextTick();
  el?.setSelectionRange(caret, caret);
}

function submit() {
  const d = draft.value;
  if (!d || over.value || d.saving) return;
  const next = goalChange(props.thread, d);
  if (next === null) return void close();
  d.saving = true;
  save.mutate(next);
}

const composing = (e: KeyboardEvent) => e.isComposing || e.keyCode === 229;
function onEnter(e: KeyboardEvent) {
  if (composing(e)) return;
  e.preventDefault();
  if (!e.repeat) submit();
}
function onEsc(e: KeyboardEvent) {
  if (!composing(e) && !draft.value?.saving) void close();
}
</script>

<template>
  <div v-if="draft" ref="root" class="flex flex-col gap-1.5" data-goal-editor @keydown.esc.stop="onEsc">
    <el-input
      :model-value="draft.text"
      type="textarea"
      :autosize="{ minRows: 1 }"
      resize="none"
      class="[&_textarea]:text-sm [&_textarea]:leading-6 touch:[&_textarea]:text-base"
      enterkeyhint="done"
      :readonly="draft.saving"
      :aria-label="$t('目标')"
      :aria-invalid="over || undefined"
      :aria-describedby="countId"
      :placeholder="$t('留空就用标题')"
      @update:model-value="onInput"
      @keydown.enter="(e: Event | KeyboardEvent) => onEnter(e as KeyboardEvent)"
    />
    <!-- mousedown.prevent: the box keeps the focus, so the phone's keyboard does not fold and move the buttons away. -->
    <div class="flex items-center gap-2" @mousedown.prevent>
      <el-button size="small" type="primary" class="tap-area" :loading="draft.saving" :disabled="over" data-goal-save @click="submit">{{ $t("保存") }}</el-button>
      <el-button size="small" class="tap-area !ml-0" :disabled="draft.saving" data-goal-cancel @click="close">{{ $t("取消") }}</el-button>
      <span :id="countId" :class="['ml-auto text-xs tabular-nums', over ? 'text-destructive' : 'text-muted-foreground']">{{ length }} / {{ GOAL_MAX }}</span>
    </div>
  </div>
  <div
    v-else-if="editable"
    ref="view"
    role="button"
    tabindex="0"
    class="tap-area group -mx-1.5 cursor-pointer select-text rounded-md px-1.5 hover:bg-raised focus-visible:outline focus-visible:outline-2 focus-visible:outline-ring"
    :aria-label="$t('修改目标：{goal}', { goal })"
    data-goal-edit
    @mousedown="before = selected()"
    @click="onClick"
    @keydown.enter.prevent="edit"
    @keydown.space.prevent="edit"
  >
    {{ goal }}<Pencil class="ml-1.5 inline size-3.5 align-[-2px] text-muted-foreground opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100 touch:opacity-100" :stroke-width="1.8" aria-hidden="true" />
  </div>
  <template v-else>{{ goal }}</template>
</template>
