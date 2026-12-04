// The status bar strip above a phone page (the page column's pt-safe) takes the colour of the page's top bar
// (NavBar), so a panel-coloured or frosted bar does not sit under a strip of the page background (styles/index.css,
// [data-status-tone]). The bar of the shown page owns the column's tone; a page kept alive underneath does not.
import { watchEffect, type ComputedRef, type Ref } from "vue";

export type StatusTone = "background" | "panel" | "sidebar" | "frost";

const owners = new WeakMap<HTMLElement, symbol>();

/** Writes `tone` on the page column holding `bar` ([data-main]) while `active`, and takes it back after. */
export function useStatusTone(bar: Ref<HTMLElement | null>, tone: ComputedRef<StatusTone>, active: ComputedRef<boolean>): void {
  const me = Symbol("status-tone");
  watchEffect((onCleanup) => {
    const host = bar.value?.closest<HTMLElement>("[data-main]");
    if (!host || !active.value) return;
    host.dataset.statusTone = tone.value;
    owners.set(host, me);
    onCleanup(() => {
      if (owners.get(host) !== me) return;
      owners.delete(host);
      delete host.dataset.statusTone;
    });
  });
}
