// Cards that wait for the user come in four looks: `soft` (thread panel), `plain` (Thread page
// aside), `mobile` (44 px buttons in a grid), `tray` (no frame, in the pending-cards tray above the message box; 40 px buttons on phones).
import { $t } from "@/i18n";
import type { QuestionView } from "@/api/views";

export type CardVariant = "soft" | "plain" | "mobile" | "tray";

export const FRAME: Record<CardVariant, string> = {
  soft: "border-[#F0C9A8] bg-[#FFF9F4] px-3.5 py-3",
  plain: "border-[#F0C9A8] bg-panel px-4 py-3.5",
  mobile: "border-[#F0C9A8] bg-[#FFF9F4] p-3",
  tray: "border-transparent p-0",
};

export const CODE: Record<CardVariant, string> = {
  soft: "bg-white border border-[#F3E2D3]",
  plain: "bg-[#FFF9F4] border border-[#F3E2D3]",
  mobile: "bg-white",
  tray: "bg-white border border-[#F3E2D3]",
};

export function askerTitle(q: QuestionView, leadName?: string): string {
  if (q.kind === "approval") return $t("{asker} 请求权限", { asker: q.asker });
  return q.asker === leadName || q.asker.startsWith("lead") ? $t("组长提问") : $t("{asker} 提问", { asker: q.asker });
}

/** Who asks, when it is not the person the chat is with (the lead in a thread, the coordinator). */
export function askerName(q: QuestionView, leadName?: string): string | undefined {
  if (q.asker === leadName || q.asker.startsWith("lead") || q.asker === "coordinator" || !q.thread_no) return undefined;
  return q.asker;
}
