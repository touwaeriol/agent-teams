import { inject, provide, type InjectionKey } from "vue";

/** Pages open the phone drawer through `useShell().openNav` (the ☰ button of their mobile header). */
export interface ShellApi {
  openNav: () => void;
}

/** The phone header's round buttons (☰ and the right-hand one): 40×40, light border. */
export const ROUND_BUTTON =
  "tap-area flex size-10 shrink-0 items-center justify-center rounded-full border bg-card text-foreground shadow-sm transition hover:bg-muted active:scale-95";

const KEY: InjectionKey<ShellApi> = Symbol("shell");

export const provideShell = (api: ShellApi) => provide(KEY, api);
export const useShell = (): ShellApi => inject(KEY, { openNav: () => undefined });
