import type { InjectionKey, Ref } from "vue";

/** Which wake-ups a timer pill shows: thread `no`'s; `onTask` makes a row's task open the thread's 任务 view. */
export type WakeupScope = { pid: string; no: number; onTask?: () => void };

/** The one ticking clock a pill shares with its rows, so a tick re-renders only the countdowns. */
export const WAKEUP_NOW: InjectionKey<Ref<number>> = Symbol("wakeup-now");
