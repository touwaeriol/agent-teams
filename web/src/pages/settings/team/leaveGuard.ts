// Unsaved edits are not lost by accident: leaving the page in the app asks first (the page shows
// the question while `asking`), closing or reloading the tab gets the browser's own prompt. The
// beforeunload listener is there only while dirty (it keeps a page out of the back/forward cache).
import { onBeforeUnmount, ref, watch, type Ref } from "vue";
import { onBeforeRouteLeave, useRouter } from "vue-router";

const holdTab = (e: BeforeUnloadEvent) => e.preventDefault();

export function useLeaveGuard(dirty: Ref<boolean>) {
  const router = useRouter();
  const asking = ref(false);
  let target = "";
  let leaving = false;
  onBeforeRouteLeave((to) => {
    if (!dirty.value || leaving) return true;
    target = to.fullPath;
    asking.value = true;
    return false;
  });
  /** 放弃更改: go where the user was heading. */
  function leave() {
    leaving = true;
    void router.push(target);
  }
  const unhold = () => window.removeEventListener("beforeunload", holdTab);
  watch(dirty, (d) => (d ? window.addEventListener("beforeunload", holdTab) : unhold()), { immediate: true });
  onBeforeUnmount(unhold);
  return { asking, leave };
}
