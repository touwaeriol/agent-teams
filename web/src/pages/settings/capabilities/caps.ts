// 技能与 MCP page logic, kept free of Vue so it is unit-tested (caps.test.ts): one list of skills and
// MCP servers, letter tiles for items without an icon, and the .mcp.json shape MCP servers are
// configured in.
import { $t } from "@/i18n";
import type { McpDraft, McpServerView, SkillView } from "@/api/views";

export type Tab = "all" | "skill" | "mcp";

/** One row of the list. */
export interface Item {
  kind: "skill" | "mcp";
  key: string;
  name: string;
  description: string;
  icon: string;
  builtin: boolean;
  readOnly?: boolean;
  meta: string;
  skill?: SkillView;
  server?: McpServerView;
}

export function skillItem(s: SkillView): Item {
  const source = s.builtin ? $t("内置") : $t("我上传的");
  return {
    kind: "skill",
    key: `skill:${s.name}`,
    name: s.name,
    description: s.description,
    icon: s.icon,
    builtin: s.builtin,
    meta: [$t("技能"), source, $t("{n} 个文件", { n: s.file_count })].join(" · "),
    skill: s,
  };
}

export function mcpItem(m: McpServerView): Item {
  const where = m.transport === "stdio" ? $t("在节点上运行") : `${m.transport.toUpperCase()} · ${hostOf(m.url)}`;
  return { kind: "mcp", key: `mcp:${m.id}`, name: m.name, description: m.description, icon: m.icon, builtin: false, readOnly: m.read_only, meta: ["MCP", where].join(" · "), server: m };
}

function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

/** The items a tab and a search show, in groups: my skills, MCP servers, built-in skills. */
export function groups(items: Item[], tab: Tab, query: string): { title: string; items: Item[] }[] {
  const q = query.trim().toLowerCase();
  const shown = items.filter((i) => (tab === "all" || i.kind === tab) && (!q || `${i.name} ${i.description}`.toLowerCase().includes(q)));
  return [
    { title: $t("我的技能"), items: shown.filter((i) => i.kind === "skill" && !i.builtin) },
    { title: $t("MCP 服务器"), items: shown.filter((i) => i.kind === "mcp") },
    { title: $t("内置"), items: shown.filter((i) => i.builtin) },
  ].filter((g) => g.items.length > 0);
}

const TILES = [
  ["#E4ECF7", "#2B5A9E"],
  ["#E3F1E7", "#2F7A45"],
  ["#F7EBDD", "#A24E1E"],
  ["#EFE7F6", "#6B3FA0"],
  ["#FBE9E1", "#C2410C"],
  ["#E1EEF7", "#1D6FA5"],
] as const;

/** A letter tile for an item without an icon: its first letter on a color picked by its name. */
export function tile(name: string): { letter: string; bg: string; fg: string } {
  let h = 0;
  for (const ch of name) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  const [bg, fg] = TILES[h % TILES.length]!;
  return { letter: (Array.from(name)[0] ?? "?").toUpperCase(), bg, fg };
}

/** The largest icon the server takes (decoded bytes). */
export const MAX_ICON_BYTES = 256 * 1024;
const ICON_TYPES = ["image/png", "image/jpeg", "image/webp", "image/svg+xml"];

/** Why a picked file cannot be an icon ("" when it can). */
export function iconProblem(f: { type: string; size: number }): string {
  if (!ICON_TYPES.includes(f.type)) return $t("图标要是 PNG、JPEG、WebP 或 SVG 图片");
  if (f.size > MAX_ICON_BYTES) return $t("图标最大 256 KB");
  return "";
}

type Entry = { command?: unknown; args?: unknown; env?: unknown; url?: unknown; type?: unknown; headers?: unknown };

/**
 * The servers of a .mcp.json text ({"mcpServers": {name: {...}}}, or the bare name map): command
 * means stdio, url means http (or sse when type says so). Throws a message for the user.
 */
export function parseMcpJson(text: string, base: Pick<McpDraft, "description" | "icon" | "read_only">): McpDraft[] {
  let raw: unknown;
  try {
    raw = JSON.parse(text);
  } catch {
    throw new Error($t("不是有效的 JSON"));
  }
  const root = isObject(raw) && isObject(raw.mcpServers) ? raw.mcpServers : raw;
  if (!isObject(root) || Object.keys(root).length === 0) throw new Error($t("没有找到服务器：在 mcpServers 里按名称写上每个服务器"));
  return Object.entries(root).map(([name, e]) => entryDraft(name, e as Entry, base));
}

function entryDraft(name: string, e: Entry, base: Pick<McpDraft, "description" | "icon" | "read_only">): McpDraft {
  if (!isObject(e)) throw new Error($t("{name} 的配置要是一个对象", { name }));
  if (typeof e.command === "string") {
    return { ...base, name, transport: "stdio", command: e.command, args: strings(e.args, name), env: pairs(e.env, name) };
  }
  if (typeof e.url === "string") {
    return { ...base, name, transport: e.type === "sse" ? "sse" : "http", url: e.url, headers: pairs(e.headers, name) };
  }
  throw new Error($t("{name} 要有 command（在节点上运行）或 url（HTTP）", { name }));
}

function strings(v: unknown, name: string): string[] {
  if (v === undefined) return [];
  if (Array.isArray(v) && v.every((a) => typeof a === "string")) return v;
  throw new Error($t("{name} 的 args 要是字符串数组", { name }));
}

function pairs(v: unknown, name: string): Record<string, string> {
  if (v === undefined) return {};
  if (isObject(v) && Object.values(v).every((a) => typeof a === "string")) return v as Record<string, string>;
  throw new Error($t("{name} 的 env / headers 要是字符串对象", { name }));
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

/** One saved server as .mcp.json text (its values show as ••••••; sent back, they stay). */
export function mcpJsonOf(m: McpServerView): string {
  const entry =
    m.transport === "stdio"
      ? { command: m.command, ...(m.args?.length ? { args: m.args } : {}), ...(Object.keys(m.env ?? {}).length ? { env: m.env } : {}) }
      : { type: m.transport, url: m.url, ...(Object.keys(m.headers ?? {}).length ? { headers: m.headers } : {}) };
  return JSON.stringify({ mcpServers: { [m.name]: entry } }, null, 2);
}

/** draftOf is the editable part of a saved server (the API rejects the view's other fields). */
export function draftOf(m: McpServerView, patch: Partial<McpDraft> = {}): McpDraft {
  const { name, description, icon, transport, command, args, env, url, headers, read_only } = m;
  return { name, description, icon, transport, command, args, env, url, headers, read_only, ...patch };
}

export const MCP_EXAMPLE = JSON.stringify(
  { mcpServers: { postgres: { command: "npx", args: ["-y", "@modelcontextprotocol/server-postgres"], env: { DATABASE_URL: "postgres://reader:password@db:5432/app" } } } },
  null,
  2,
);
