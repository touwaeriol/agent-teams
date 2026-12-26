import type { ThreadPhase, WaitingItem } from "@/api/views";

type Params = Record<string, string | number>;
export function serverPhase(name: string, params?: Params): ThreadPhase;
export function serverWaiting(name: string, params?: Params): WaitingItem;
