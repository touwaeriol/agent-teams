<script setup lang="ts">
// The live picture of a tab. It takes the mouse, the wheel, a finger and, once clicked, the keyboard: an unseen text field
// over it holds the focus, so that input methods work and a paste comes as text. What is typed is only sent on, never kept.
import { onBeforeUnmount, ref, watch } from "vue";
import { $t } from "@/i18n";
import { keyboard, pasted, type KeyAction } from "@/lib/browser/keys";
import { stagePointer } from "@/lib/browser/stage";
import type { ViewInput } from "@/lib/browser/wire";
import { isMac } from "@/lib/shortcuts";
import type { LiveView } from "./useLiveView";

const props = defineProps<{ view: LiveView; width: number; height: number; /** A finger moves the enlarged picture instead of the page. */ pan?: boolean; dim?: boolean }>();
const emit = defineEmits<{ leave: [] }>();
const { canvas } = props.view;
const keys = ref<HTMLTextAreaElement | null>(null);
const typedAt = ref({ left: "0px", top: "0px" });

const send = (list: ViewInput[]) => list.forEach((m) => props.view.send(m));
const pointer = stagePointer({
  mac: isMac,
  send: (m) => props.view.send(m),
  picture: () => (canvas.value && props.view.frame.value ? { frame: props.view.frame.value, box: canvas.value.getBoundingClientRect() } : null),
});
watch(() => [props.width, props.height], () => props.view.fit(props.width, props.height), { immediate: true });

/** Fingers type through the bar above the keyboard (TypeBar): a tap must not bring the keyboard up. */
let finger = false;
const touched = (e: PointerEvent) => (finger = e.pointerType !== "mouse");
function down(e: MouseEvent) {
  if (!pointer.down(e)) return;
  window.addEventListener("mousemove", pointer.move);
  window.addEventListener("mouseup", up);
  if (finger || !canvas.value) return;
  const box = canvas.value.getBoundingClientRect();
  typedAt.value = { left: `${e.clientX - box.left}px`, top: `${e.clientY - box.top}px` };
  keys.value?.focus({ preventScroll: true });
}
function up(e: MouseEvent) {
  if (pointer.up(e)) letGo();
}
function letGo() {
  window.removeEventListener("mousemove", pointer.move);
  window.removeEventListener("mouseup", up);
}
const hover = (e: MouseEvent) => e.buttons === 0 && pointer.move(e);
function drag(e: TouchEvent) {
  if (props.pan) return;
  e.preventDefault();
  pointer.drag(e);
}

const board = keyboard(isMac);
/** Tab and Esc are the page's: this is the way out for those who use no mouse. */
function press(e: KeyboardEvent) {
  if (e.key !== "Escape" || !e.shiftKey || e.isComposing) return act(e, board.down(e));
  e.preventDefault();
  emit("leave");
}
function act(e: KeyboardEvent, a: KeyAction) {
  if (a.local) return;
  e.preventDefault();
  send(a.send);
}
/** What an input method (or dictation, an emoji picker) wrote. */
function written() {
  const el = keys.value;
  if (!el?.value) return;
  send([{ type: "text", text: el.value }]);
  el.value = "";
}
const input = (e: Event) => (e as InputEvent).isComposing || written();
function paste(e: ClipboardEvent) {
  e.preventDefault();
  send(pasted(e.clipboardData?.getData("text/plain") ?? ""));
}
onBeforeUnmount(() => {
  letGo();
  pointer.stop();
});
</script>

<template>
  <div
    :class="['relative shrink-0 overflow-hidden bg-white ring-1 ring-border transition-[opacity,filter] focus-within:ring-2 focus-within:ring-info/60 dark:bg-[#E9E8E5]', dim && 'opacity-45', !pan && 'touch-none']"
    :style="{ width: `${width}px`, height: `${height}px` }"
    data-browser-stage
    @pointerdown="touched"
    @mousedown.prevent="down"
    @mousemove="hover"
    @wheel.prevent="pointer.wheel"
    @contextmenu.prevent
    @click.prevent
    @auxclick.prevent
    @touchstart.passive="pointer.touch($event.touches[0])"
    @touchmove="drag"
    @touchend.passive="pointer.touch($event.touches[0])"
  >
    <canvas ref="canvas" :class="['block size-full', !view.frame.value && 'invisible']" role="img" :aria-label="$t('网页画面')" />
    <textarea
      ref="keys"
      class="pointer-events-none absolute h-5 w-px resize-none overflow-hidden border-0 bg-transparent p-0 text-base text-transparent caret-transparent opacity-0 outline-none"
      :style="typedAt"
      :aria-label="$t('输入到网页，按 Shift+Esc 离开')"
      aria-keyshortcuts="Shift+Escape"
      autocomplete="off"
      autocorrect="off"
      autocapitalize="off"
      spellcheck="false"
      data-stage-keys
      @keydown="press"
      @keyup="act($event, board.up($event))"
      @input="input"
      @compositionend="written"
      @paste="paste"
      @blur="send(board.release())"
    />
  </div>
</template>
