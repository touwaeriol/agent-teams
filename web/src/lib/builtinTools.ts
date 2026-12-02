// A role's built-in tools (#96, at_roles.builtin_tools): all (default) / allow / deny over one
// list that mixes every runtime's names (Claude tool names, Codex feature switches); each runtime
// reads only its own names. What each runtime supports comes from the server's capability table
// (GET/PUT /api/roles → runtimes), never from here.
import { $t } from "@/i18n";
import type { RoleView, RuntimeInfo } from "@/api/views";
import type { Tone } from "@/components/common/tone";
import { isReadOnly } from "./roles";
import { roleRuntimes } from "./runtimes";

export type BuiltinMode = "all" | "allow" | "deny";
export type BuiltinTools = { mode: BuiltinMode; tools: string[] };
export type ToolGroup = { info: RuntimeInfo; checked: number };

export const BUILTIN_MODES: { id: BuiltinMode; label: string }[] = [
  { id: "all", label: $t("全部开启（默认）") },
  { id: "allow", label: $t("只开这些") },
  { id: "deny", label: $t("关掉这些") },
];

/** The support badge of a capability level (RuntimeInfo.builtin_tools) and what it means. */
export const SUPPORT: Record<RuntimeInfo["builtin_tools"], { label: string; tone: Tone; note: string }> = {
  full: { label: $t("支持"), tone: "ok", note: $t("按工具名开关") },
  features: { label: $t("部分支持"), tone: "info", note: $t("只能按 feature 整组开关") },
  none: { label: $t("不支持"), tone: "neutral", note: $t("不能按会话开关内置工具，始终用默认工具集") },
};

/** The role's setting with the server's defaults filled in (an omitted mode is all). */
export const builtinTools = (r: Pick<RoleView, "builtin_tools">): BuiltinTools => ({ mode: r.builtin_tools?.mode ?? "all", tools: r.builtin_tools?.tools ?? [] });

/** The list with name added or removed. */
export const toggleTool = (tools: string[], name: string, on: boolean) => (on ? [...new Set([...tools, name])] : tools.filter((t) => t !== name));

/**
 * The setting after picking mode. The list was ticked under listMode (the last of allow / deny it
 * was edited in): moving it to the other one would flip its meaning, so it starts empty; going to
 * all keeps it for coming back.
 */
export function switchMode(cur: BuiltinTools, mode: BuiltinMode, listMode: BuiltinMode): BuiltinTools {
  const flips = mode !== "all" && listMode !== "all" && mode !== listMode;
  return { mode, tools: flips ? [] : cur.tools };
}

/** The capability entries of the role's (enabled) runtimes, in the role's order, with how many of their names are checked. */
export function toolGroups(r: Parameters<typeof roleRuntimes>[0] & Pick<RoleView, "builtin_tools">, caps: RuntimeInfo[]): ToolGroup[] {
  const { tools } = builtinTools(r);
  return roleRuntimes(r)
    .map((id) => caps.find((c) => c.id === id))
    .filter((c): c is RuntimeInfo => !!c)
    .map((info) => ({ info, checked: (info.tool_names ?? []).filter((n) => tools.includes(n)).length }));
}

/** Names in the list that no shown group offers (a disabled runtime's, or not in the capability table). */
export function hiddenTools(r: Parameters<typeof toolGroups>[0], caps: RuntimeInfo[]): string[] {
  const shown = new Set(toolGroups(r, caps).flatMap((g) => g.info.tool_names ?? []));
  return builtinTools(r).tools.filter((t) => !shown.has(t));
}

/** Read-only members, the lead and the coordinator keep their fixed tool limits whatever is checked. */
export const fixedToolLimits = (r: Pick<RoleView, "tier" | "read_only" | "gate">) => r.tier !== "member" || isReadOnly(r);

/** What the mode does, one line. */
export const MODE_HINT: Record<BuiltinMode, string> = {
  all: $t("各 runtime 开放自己的全部内置工具。"),
  allow: $t("只开勾选的工具。平台必需的工具（TodoWrite、AskUserQuestion、计划工具、Skill）会自动加入；一个都不勾就只给这些必需工具。"),
  deny: $t("关掉勾选的工具，其余照常开放。"),
};

/** The titles of the role's runtimes that cannot load skills natively. */
export const noNativeSkills = (r: Parameters<typeof roleRuntimes>[0], caps: RuntimeInfo[]) =>
  roleRuntimes(r)
    .map((id) => caps.find((c) => c.id === id))
    .filter((c): c is RuntimeInfo => !!c && !c.native_skills)
    .map((c) => c.title);
