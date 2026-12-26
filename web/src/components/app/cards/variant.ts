// Cards that wait for the user come in three looks: `soft` (thread panel), `plain` (Thread page
// aside), `mobile` (44 px buttons in a grid).
import { $t } from "@/i18n";
import type { QuestionView } from "@/api/views";
import { personName } from "@/lib/people";

export type CardVariant = "soft" | "plain" | "mobile";

/** A light warm tint over the panel colour (opaque, so it reads the same on every ground, light and dark). */
const TINT = "bg-panel [background-image:linear-gradient(hsl(var(--brand)/0.06),hsl(var(--brand)/0.06))]";

export const FRAME: Record<CardVariant, string> = {
  soft: `border-brand/35 ${TINT} px-3.5 py-3`,
  plain: "border-brand/35 bg-panel px-4 py-3.5",
  mobile: `border-brand/35 ${TINT} p-3`,
};

export const CODE: Record<CardVariant, string> = {
  soft: "bg-panel border border-brand/20",
  plain: "bg-warn/[0.06] border border-brand/20",
  mobile: "bg-panel",
};

export function askerTitle(q: QuestionView, leadName?: string): string {
  if (q.kind === "approval") return $t("{asker} 请求权限", { asker: personName(q.asker) });
  return q.asker === leadName || q.asker.startsWith("lead") ? $t("组长提问") : $t("{asker} 提问", { asker: personName(q.asker) });
}

/** Who asks, when it is not the person the chat is with (the lead in a thread, the coordinator). */
export function askerName(q: QuestionView, leadName?: string): string | undefined {
  if (q.asker === leadName || q.asker.startsWith("lead") || q.asker === "coordinator" || !q.thread_no) return undefined;
  return q.asker;
}
