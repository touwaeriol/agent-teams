// Mounting on demand: something heavy that most instances never show (a confirm dialog per list
// row) is mounted the first time it is wanted and then kept, so its closing animation still plays.
import { ref, watch, type Ref } from "vue";

/** False until `wanted()` is first true, then true for good. */
export function useMountOnce(wanted: () => boolean): Readonly<Ref<boolean>> {
  const mounted = ref(wanted());
  if (mounted.value) return mounted;
  const stop = watch(wanted, (on) => {
    if (!on) return;
    mounted.value = true;
    stop();
  });
  return mounted;
}
