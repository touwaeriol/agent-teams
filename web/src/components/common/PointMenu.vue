<script setup lang="ts">
// A dropdown at a point of the window (a right click, a long list's one shared menu) instead of under a button: it opens
// whenever `at` changes, stays inside the window, takes the focus and gives it back. Items as in IconMenu's `menu` slot.
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";

export interface MenuPoint {
  x: number;
  y: number;
}
const props = withDefaults(defineProps<{ at: MenuPoint | null; label: string; popperClass?: string }>(), { popperClass: "w-44" });
const emit = defineEmits<{ command: [command: string]; open: [open: boolean] }>();
const dropdown = ref<{ handleOpen: () => void; handleClose: () => void } | null>(null);
const popperOptions = { modifiers: [{ name: "offset", options: { offset: [0, 2] } }, { name: "preventOverflow", options: { padding: 8, altAxis: true, tether: false } }] };
let open = false;
let before: HTMLElement | null = null;

async function show() {
  if (!props.at) return;
  if (!open) before = document.activeElement as HTMLElement | null;
  dropdown.value?.handleClose();
  await nextTick();
  dropdown.value?.handleOpen();
}
const close = () => dropdown.value?.handleClose();
/** A right click elsewhere closes it, as a native menu does. */
const onElsewhere = (e: MouseEvent) => open && !(e.target as Element).closest?.(".at-point-menu") && close();

async function onVisible(v: boolean) {
  if (open === v) return;
  open = v;
  emit("open", v);
  if (!v) return before?.isConnected && document.activeElement === document.body ? before.focus({ preventScroll: true }) : undefined;
  await nextTick();
  requestAnimationFrame(() => document.querySelector<HTMLElement>(".at-point-menu .el-dropdown-menu__item:not(.is-disabled)")?.focus({ preventScroll: true }));
}

onMounted(() => {
  void show();
  document.addEventListener("contextmenu", onElsewhere, true);
});
onBeforeUnmount(() => document.removeEventListener("contextmenu", onElsewhere, true));
watch(() => props.at, show);
defineExpose({ close });
</script>

<template>
  <Teleport to="body">
    <el-dropdown
      ref="dropdown"
      trigger="click"
      placement="bottom-start"
      :popper-class="`at-menu at-point-menu ${popperClass}`"
      :show-arrow="false"
      :popper-options="popperOptions"
      :persistent="false"
      class="!fixed"
      :style="{ left: `${at?.x ?? 0}px`, top: `${at?.y ?? 0}px` }"
      @command="(c: string) => emit('command', c)"
      @visible-change="onVisible"
    >
      <span class="block size-0" aria-hidden="true" />
      <template #dropdown><el-dropdown-menu :aria-label="label"><slot name="menu" /></el-dropdown-menu></template>
    </el-dropdown>
  </Teleport>
</template>
