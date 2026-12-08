// Lets a text field outside the composer take voice input: while it (or the mic, right after it)
// has focus, the composer's mic, Alt+M and push-to-talk write into it at its cursor.
import { computed, onBeforeUnmount, watch, type Ref } from "vue";
import { voiceTargets, type VoiceField } from "@/lib/voice/targets";

export function useVoiceTarget(el: Ref<VoiceField | null>, get: () => string, set: (value: string) => void, targets = voiceTargets) {
  let off = () => {};
  const keyDown = (e: Event) => void targets.keyDown(e as KeyboardEvent);
  const keyUp = (e: Event) => targets.keyUp(e as KeyboardEvent);
  function keys(field: VoiceField | null | undefined, on: boolean) {
    const method = on ? "addEventListener" : "removeEventListener";
    field?.[method]("keydown", keyDown);
    field?.[method]("keyup", keyUp);
  }
  function bind(field: VoiceField | null, prev?: VoiceField | null) {
    off();
    keys(prev, false);
    off = field ? targets.register({ el: field, get, set }) : () => {};
    keys(field, true);
  }
  watch(el, bind, { immediate: true, flush: "post" });
  onBeforeUnmount(() => bind(null, el.value));
  /** Voice is being written into this field right now. */
  const listening = computed(() => Boolean(el.value) && targets.active.value?.el === el.value);
  return { listening };
}
