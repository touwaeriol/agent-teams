import { $t } from "@/i18n";
import type { InboxItem } from "@/lib/inbox";
import { cardLink } from "@/lib/pending";
import { threadPath } from "./main/logic";

/** What an inbox item asks for (提问 / 审批 / 待验收), the thread it is in, and where 去对话里看 / 查看 leads. */
export const inboxLabel = (i: InboxItem) => (i.kind === "review" ? $t("待验收") : i.question.kind === "approval" ? $t("审批") : $t("提问"));
export const inboxTone = (i: InboxItem) => (i.kind === "review" ? "text-[#2E7D4F]" : "text-[#C2570C]");
export const inboxThreadNo = (i: InboxItem) => (i.kind === "review" ? i.thread.no : i.question.thread_no);
export const inboxLink = (i: InboxItem) => (i.kind === "question" ? cardLink(i.question, i.project) : threadPath(i.project.id, i.thread.no));
