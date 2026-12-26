import type { FeedEntry, ThreadPhase, WaitingItem } from "@/api/views";

type Params = Record<string, string | number>;
export function serverPhase(name: string, params?: Params): ThreadPhase;
export function serverWaiting(name: string, params?: Params): WaitingItem;

export function said<F extends "title" | "detail">(field: F, key: keyof typeof import("@/i18n/locales/zh-CN.json"), params?: Record<string, string | number>): Record<F, string> & Record<`${F}_text`, NonNullable<FeedEntry["title_text"]>>;
