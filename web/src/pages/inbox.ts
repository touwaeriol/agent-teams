import { $t } from "@/i18n";
import type { InboxItem } from "@/lib/inbox";
import { cardLink } from "@/lib/pending";
import { threadPath } from "./main/logic";

/** What an inbox item asks for (提问 / 审批 / 待验收), the thread it is in, and where 去对话里看 / 查看 leads. */
export const inboxLabel = (i: InboxItem) => (i.kind === "review" ? $t("待验收") : i.question.kind === "approval" ? $t("审批") : $t("提问"));
export const inboxTone = (i: InboxItem) => (i.kind === "review" ? "text-[#7A4FD1] dark:text-[#B9A2F5]" : "text-warn");
export const inboxThreadNo = (i: InboxItem) => (i.kind === "review" ? i.thread.no : i.question.thread_no);
export const inboxLink = (i: InboxItem) => (i.kind === "question" ? cardLink(i.question, i.project) : threadPath(i.project.id, i.thread.no));
/** Which project and thread an item comes from: 项目名 · #12 (标题). */
export function inboxSource(i: InboxItem): string {
  const no = inboxThreadNo(i);
  if (!no) return i.project.name;
  return `${i.project.name} · #${no}${i.kind === "review" ? ` ${i.thread.title}` : ""}`;
}
