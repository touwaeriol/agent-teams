// Titles of sessions and threads: where a session's title came from and the hover text of the
// sidebar's session rows and the panel's thread rows (full title, source, state, times).
import { $t } from "@/i18n";
import type { ProjectView, ThreadView } from "@/api/views";
import { SESSION_MARK_LABEL, sessionMark } from "@/components/app/session/session";
import { formatDateTime } from "./library";

export type TitleSource = ProjectView["title_source"];

export function titleSourceLabel(s: TitleSource): string {
  return { manual: $t("手工命名"), generated: $t("模型生成"), truncated: $t("首条消息截断"), fallback: $t("兜底") }[s] ?? s;
}

/** The title model is writing this session's title. */
export const titlePending = (p: Pick<ProjectView, "title_state"> | undefined) => p?.title_state === "pending";

/** Titles taken from the session's first message (its first line, or 附件会话 for attachments only). */
const FIRST_LINE: TitleSource[] = ["truncated", "fallback"];

const lines = (rows: (string | false | undefined)[]) => rows.filter(Boolean).join("\n");

/** A session's state for its hover text: 等你处理 while cards wait, else its row mark (进行中 / 已完成 …). */
function sessionStatus(p: ProjectView): string | undefined {
  if (p.waiting > 0 && !p.archived) return $t("等你处理");
  const mark = sessionMark(p);
  return mark ? SESSION_MARK_LABEL[mark] : undefined;
}

/** Hover text of a session row in the sidebar. */
export function sessionTip(p: ProjectView): string {
  const status = sessionStatus(p);
  return lines([
    p.name,
    $t("标题来源：{source}", { source: titleSourceLabel(p.title_source) }),
    p.title_state === "pending" && $t("正在生成标题"),
    p.title_state === "failed" && (FIRST_LINE.includes(p.title_source) ? $t("标题生成失败，沿用首条消息") : $t("标题生成失败，沿用原标题")),
    status && $t("状态：{status}", { status }),
    $t("创建：{at}", { at: formatDateTime(p.created_at) }),
    $t("最后更新：{at}", { at: formatDateTime(p.updated_at) }),
  ]);
}

/** Hover text of a thread row: its title is written when the thread opens. `line` is the row's progress line. */
export function threadTip(t: ThreadView, status: string, lastAt: string, line?: string): string {
  return lines([
    `#${t.no} ${t.title}`,
    $t("标题来源：{source}", { source: $t("开讨论串时写入") }),
    $t("状态：{status}", { status }),
    $t("创建：{at}", { at: formatDateTime(t.created_at) }),
    $t("最后更新：{at}", { at: formatDateTime(lastAt) }),
    line,
  ]);
}
