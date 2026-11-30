// Subtree activation state: combines an ancestor's explicit active flag (e.g. Main under v-show)
// with Vue's KeepAlive lifecycle (e.g. ThreadPage), so descendants pause listeners cleanly.
import { computed, inject, onActivated, onDeactivated, provide, ref, toValue, type ComputedRef, type InjectionKey, type MaybeRefOrGetter } from "vue";

const ACTIVE_KEY: InjectionKey<ComputedRef<boolean>> = Symbol("subtree-active");

/** Reactive boolean: true only while KeepAlive is activated and every ancestor's active source is true. */
export function useSubtreeActive(source: MaybeRefOrGetter<boolean> = true): ComputedRef<boolean> {
  const parent = inject(ACTIVE_KEY, null);
  const kept = ref(true);
  onActivated(() => (kept.value = true));
  onDeactivated(() => (kept.value = false));
  return computed(() => kept.value && (parent ? parent.value : true) && toValue(source));
}

/** Provides an explicit active state (merged with any parent's and KeepAlive's) to descendants. */
export function provideActive(source: MaybeRefOrGetter<boolean> = true): ComputedRef<boolean> {
  const active = useSubtreeActive(source);
  provide(ACTIVE_KEY, active);
  return active;
}
