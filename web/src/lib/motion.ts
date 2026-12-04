// Reduced motion: follows the system's prefers-reduced-motion unless the user chose otherwise in
// 外观 (remembered in this browser). The result is <html data-motion="reduce" | "full">, which the
// global rules in styles/base.css read (and the motion-on: / motion-off: Tailwind variants); JS reads
// prefersReducedMotion() once or useReducedMotion() live. Never query prefers-reduced-motion directly:
// that would miss the user's choice.
import { computed, ref, watch, type Ref } from "vue";

export type MotionChoice = "system" | "reduce" | "full";
const KEY = "motion";
const QUERY = "(prefers-reduced-motion: reduce)";

export function readMotionChoice(): MotionChoice {
  try {
    const v = localStorage.getItem(KEY);
    return v === "reduce" || v === "full" ? v : "system";
  } catch {
    return "system";
  }
}

export const motionOf = (choice: MotionChoice, systemReduces: boolean): "reduce" | "full" =>
  choice === "system" ? (systemReduces ? "reduce" : "full") : choice;

const choice = ref<MotionChoice>("system");
const systemReduces = ref(false);
let started = false;

/** Marks <html data-motion> and keeps it in step with the system and the user's choice. Call once at startup. */
export function trackMotion(win: Window = window): void {
  if (started) return;
  started = true;
  choice.value = readMotionChoice();
  const mq = typeof win.matchMedia === "function" ? win.matchMedia(QUERY) : null;
  systemReduces.value = mq?.matches ?? false;
  mq?.addEventListener?.("change", (e) => (systemReduces.value = e.matches));
  watch([choice, systemReduces], ([c, s]) => (win.document.documentElement.dataset.motion = motionOf(c, s)), { immediate: true });
}

const reduced = computed(() => motionOf(choice.value, systemReduces.value) === "reduce");
const ensure = () => started || typeof window === "undefined" || trackMotion(window);

/** Live: true while motion is reduced (the system setting or the user's choice). */
export function useReducedMotion(): Readonly<Ref<boolean>> {
  ensure();
  return reduced;
}
export const prefersReducedMotion = (): boolean => useReducedMotion().value;

export function useMotion() {
  ensure();
  return {
    choice,
    setChoice(c: MotionChoice) {
      choice.value = c;
      try {
        if (c === "system") localStorage.removeItem(KEY);
        else localStorage.setItem(KEY, c);
      } catch {
        /* private mode: this page only */
      }
    },
  };
}
