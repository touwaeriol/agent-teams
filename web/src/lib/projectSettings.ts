// 项目设置 dialog: the sections in their two groups, the instructions limit, worktree choice, model and effort choices, usage numbers.
import { $t } from "@/i18n";
import { modelName } from "./models";
import { runtimeSpec } from "./runtimes";

export const SETTINGS_GROUPS = [
  {
    title: $t("完成项目必需"),
    items: [
      { id: "general", label: $t("目标和名称") },
      { id: "environment", label: $t("代码和环境") },
      { id: "delivery", label: $t("流程和交付") },
      { id: "notifications", label: $t("通知和确认") },
    ],
  },
  {
    title: $t("增强"),
    items: [
      { id: "browser", label: $t("浏览器") },
      { id: "models", label: $t("模型和并发") },
      { id: "roles", label: $t("岗位") },
      { id: "memory", label: $t("记忆") },
      { id: "usage", label: $t("用量和记录") },
    ],
  },
] as const;

export type SettingsSection = (typeof SETTINGS_GROUPS)[number]["items"][number]["id"];

const SECTIONS: readonly { id: SettingsSection; label: string }[] = SETTINGS_GROUPS.flatMap((g) => [...g.items]);

/** Sections of before the regrouping whose address is gone, and where most of what they held is now. */
const MOVED: Record<string, SettingsSection> = { advanced: "delivery" };

export function sectionOf(value: string | undefined): SettingsSection {
  const id = MOVED[value ?? ""] ?? value;
  return SECTIONS.find((s) => s.id === id)?.id ?? "general";
}

export const sectionLabel = (id: SettingsSection): string => SECTIONS.find((s) => s.id === id)!.label;

export const settingsPath = (pid: string, section?: SettingsSection): string => `/projects/${pid}/settings${section ? `/${section}` : ""}`;

/** Where a global settings page opened from a project's settings goes back to (its ?from=); null for anything else. */
export function settingsReturn(from: unknown): { path: string; pid: string; section: SettingsSection } | null {
  const m = typeof from === "string" ? /^\/projects\/([\w-]+)\/settings\/([a-z]+)$/.exec(from) : null;
  const section = SECTIONS.find((s) => s.id === m?.[2])?.id;
  return m && section ? { path: settingsPath(m[1]!, section), pid: m[1]!, section } : null;
}

/** The project's goal counts to 2,000 characters, like the API. */
export const GOAL_MAX = 2000;

/** 项目指令 (the project's `context`) counts to 16,000 characters, like the API. */
export const INSTRUCTIONS_MAX = 16000;

/** 环境 → 工作树: the two work modes the daemon implements (git worktree, or a full clone each). */
export const WORKTREE_CHOICES = [
  { value: "worktree" as const, label: $t("开启，使用工作树"), desc: $t("每个节点克隆一份仓库，任务和每个成员各开一个 worktree：省磁盘、开工快，并行互不干扰。") },
  { value: "clone" as const, label: $t("关闭，直接在检出目录工作"), desc: $t("不用 worktree：每个员工一份完整克隆，直接在自己的检出目录里工作。最稳，但占磁盘。") },
];

export type WorkMode = (typeof WORKTREE_CHOICES)[number]["value"];

export function worktreeChoice(mode: string) {
  return WORKTREE_CHOICES.find((c) => c.value === mode) ?? WORKTREE_CHOICES[0];
}

/** "跟随岗位设置" for an empty model override, else the model's name. */
export function modelLabel(id: string): string {
  if (!id) return $t("跟随岗位设置");
  return modelName(id);
}

export const EFFORTS = [
  { value: "", label: $t("跟随岗位") },
  { value: "low", label: $t("低") },
  { value: "medium", label: $t("中等") },
  { value: "high", label: $t("高") },
  { value: "xhigh", label: $t("超高") },
  { value: "max", label: $t("最高") },
] as const;

/** The effort options for an agent of runtime ('' first: the role's); none for a runtime without role effort; every one when no runtime is known (an auto pick). */
export function effortChoices(runtime?: string | null): (typeof EFFORTS)[number][] {
  if (!runtime) return [...EFFORTS];
  const levels = runtimeSpec(runtime).roleEfforts;
  return levels.length ? EFFORTS.filter((e) => !e.value || levels.includes(e.value)) : [];
}

export function effortLabel(value: string): string {
  return EFFORTS.find((e) => e.value === value)?.label ?? value;
}

/** 950 / 12.3K / 4.5M tokens. */
export function formatTokens(n: number): string {
  if (n < 1000) return String(n);
  if (n < 1_000_000) return `${Number((n / 1000).toFixed(1))}K`;
  return `${Number((n / 1_000_000).toFixed(1))}M`;
}

export function formatUSD(n: number | null | undefined): string {
  if (n === null || n === undefined) return "—";
  return `$${n < 10 ? n.toFixed(2) : n.toFixed(1)}`;
}

/** The days of the window, oldest first, each with its cost (0 when nothing ran). */
export function fillDays(byDay: { day: string; cost_usd: number }[], days: number, today = new Date()): { day: string; cost: number }[] {
  const cost = new Map(byDay.map((d) => [d.day, d.cost_usd]));
  const out: { day: string; cost: number }[] = [];
  for (let i = days - 1; i >= 0; i -= 1) {
    const d = new Date(Date.UTC(today.getUTCFullYear(), today.getUTCMonth(), today.getUTCDate() - i));
    const key = d.toISOString().slice(0, 10);
    out.push({ day: key, cost: cost.get(key) ?? 0 });
  }
  return out;
}
