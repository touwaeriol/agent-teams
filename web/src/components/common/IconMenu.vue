<script setup lang="ts">
// An IconButton that opens a dropdown menu: the tooltip wraps the dropdown (a tooltip cannot be
// the dropdown's trigger itself) and stays quiet while the menu is open. Items go in the `menu`
// slot as <el-dropdown-item command="…">; the chosen command is emitted.
// The tooltip and dropdown are heavy (popper, focus group…) and lists show one menu per row, so a
// plain button of the same look stands in until it is needed: a mouse entering it or keyboard focus
// swaps in the real menu ahead of the click; a click on the stand-in itself (a tap, a screen reader,
// a mouse that never entered) swaps it in and opens it. Taps never swap on pointerenter or focus, so
// the tap's own click always lands on the stand-in (no click lost on a node that left the page).
import { nextTick, ref } from "vue";
import { cn } from "@/lib/utils";
import DropdownMenu from "./DropdownMenu.vue";

/** buttonClass replaces the icon button's look (a capsule that opens the menu). */
withDefaults(defineProps<{ label: string; class?: string; placement?: "bottom-end" | "bottom-start"; popperClass?: string; buttonClass?: string }>(), {
  placement: "bottom-end",
  class: undefined,
  popperClass: "w-44",
  buttonClass: undefined,
});
const emit = defineEmits<{ command: [command: string] }>();
const open = ref(false);
const live = ref(false);
const root = ref<HTMLElement | null>(null);
const menu = ref<InstanceType<typeof DropdownMenu> | null>(null);

/** Swaps in the real menu; focus follows to the real button, and a click on the stand-in opens it. */
async function wake(how: "warm" | "focus" | "click") {
  if (live.value) return;
  live.value = true;
  if (how === "warm") return;
  await nextTick();
  root.value?.querySelector("button")?.focus({ preventScroll: true });
  if (how === "click") menu.value?.open();
}
async function openMenu() {
  if (!live.value) return wake("click");
  await nextTick();
  menu.value?.open();
}
defineExpose({ close: () => menu.value?.close(), open: openMenu });
const onEnter = (e: PointerEvent) => e.pointerType === "mouse" && wake("warm");
/** Only keyboard focus (a tap or click focuses the button too, and its click must reach the stand-in). */
const onFocus = (e: FocusEvent) => (e.target as HTMLElement).matches(":focus-visible") && wake("focus");
const ICON =
  "flex size-8 shrink-0 items-center justify-center rounded-lg text-[#4A4843] transition-colors hover:bg-raised dark:text-foreground/80 [&_svg]:size-[17px] aria-expanded:bg-raised";
</script>

<template>
  <el-tooltip v-if="live" :content="label" placement="bottom" :show-after="300" :hide-after="0" effect="dark" :show-arrow="false" :offset="6" :disabled="open">
    <span ref="root" :class="cn('inline-flex', $props.class)">
      <DropdownMenu ref="menu" :placement="placement" :popper-class="popperClass" @command="(c: string) => emit('command', c)" @open="(v: boolean) => (open = v)">
        <button type="button" :aria-label="label" :class="buttonClass ?? ICON"><slot /></button>
        <template #menu><slot name="menu" /></template>
      </DropdownMenu>
    </span>
  </el-tooltip>
  <span v-else :class="cn('inline-flex', $props.class)" @pointerenter="onEnter" @focusin="onFocus">
    <button type="button" :aria-label="label" aria-haspopup="menu" :class="buttonClass ?? ICON" @click="wake('click')"><slot /></button>
  </span>
</template>
