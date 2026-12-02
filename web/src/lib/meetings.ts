// A review meeting's texts for its chat card and the task view (#93 design §6.2). Pure,
// unit-tested in __tests__/meetings.test.ts.
import { $t } from "@/i18n";
import type { MailView, MeetingView } from "@/api/views";
import { INK, type Look } from "@/lib/present";

type State = MeetingView["state"];

const LOOK: Record<State, Look> = {
  waiting: { tone: INK.wait, label: $t("等评审") },
  gathering: { tone: INK.doing, label: $t("召集中"), spin: true },
  open: { tone: INK.review, label: $t("开会中"), spin: true },
  closing: { tone: INK.review, label: $t("待主持人确认"), spin: true },
  done: { tone: INK.done, label: $t("已结束") },
  cancelled: { tone: INK.gray, label: $t("已取消") },
  timeout: { tone: INK.gray, label: $t("超时未收尾") },
};

export const meetingLook = (state: string): Look => LOOK[state as State] ?? { tone: INK.gray, label: state };

/** Whether the meeting still runs (its clock ticks, its record is live). */
export const meetingLive = (m: Pick<MeetingView, "state">) => ["waiting", "gathering", "open", "closing"].includes(m.state);

/** A participant as given before the meeting is ready: "t8" is whoever does task t8. */
export const specLabel = (spec: string) => (/^t\d+$/.test(spec) ? $t("{task} 的执行人", { task: spec }) : spec);

/** A member or role field (writer, host): "lead" is the lead, tX whoever does it. */
export const roleName = (v: string) => (v === "lead" ? $t("组长") : specLabel(v));

/** A ref of the meeting as a short label: its task, deliverable, or branch. */
export function refLabel(r: NonNullable<MeetingView["refs"]>[number]): string {
  return r.task || r.deliverable || r.branch || r.sha?.slice(0, 8) || "";
}

/** "等 t8、t9 交付" while waiting. */
export const waitLine = (m: Pick<MeetingView, "wait_for">) => $t("等 {tasks} 交付", { tasks: (m.wait_for ?? []).join($t("、")) });

/** "已剔除 t6、t8（已取消）": what the meeting dropped when it got ready. */
export function droppedLine(m: Pick<MeetingView, "dropped">): string {
  const list = m.dropped ?? [];
  if (!list.length) return "";
  const reasons = [...new Set(list.map((d) => d.reason).filter(Boolean))].join($t("、"));
  const who = list.map((d) => d.task || d.member || "").filter(Boolean).join($t("、"));
  return reasons ? $t("已剔除 {who}（{reason}）", { who, reason: reasons }) : $t("已剔除 {who}", { who });
}

/** mm:ss (or h:mm:ss) left until iso; "" without a deadline. */
export function countdown(iso: string | null | undefined, now: number): string {
  if (!iso) return "";
  const s = Math.max(0, Math.floor((Date.parse(iso) - now) / 1000));
  const mm = String(Math.floor((s % 3600) / 60)).padStart(2, "0");
  const ss = String(s % 60).padStart(2, "0");
  return s >= 3600 ? `${Math.floor(s / 3600)}:${mm}:${ss}` : `${mm}:${ss}`;
}

/** The meeting's live record: what was said to it (mail to meeting:<id>), oldest first. */
export function meetingRecord(mail: MailView[], id: string): MailView[] {
  return mail.filter((x) => x.recipient === `meeting:${id}`).sort((a, b) => Number(a.id) - Number(b.id));
}

/**
 * The line after a meeting that did not merge (§6.2): its landing task and panel branch once the
 * lead assigned one, else what is left to do.
 */
export function landingLine(m: Pick<MeetingView, "state" | "result"> & Partial<Pick<MeetingView, "panel_branch">>): string {
  const r = m.result ?? {};
  if (r.landing_task) return $t("落地任务 {task} · 汇总分支 {branch}", { task: r.landing_task, branch: m.panel_branch || r.panel_branch || "—" });
  if (r.synth === "none") return $t("不需要落地");
  if (m.state === "done") return $t("待组长派落地任务");
  return $t("候选未吸收：等组长派落地任务或放弃这组");
}

/** The ended panel branch's mark (panel_state): 已合并 / 已放弃; "" while open or without one. */
export function panelNote(state: string | undefined): string {
  if (state === "merged") return $t("已合并");
  if (state === "dropped") return $t("已放弃");
  return "";
}

/**
 * The panel state of a group: that of the latest meeting referring to (or leaving out) one of its
 * tasks and having a panel branch; "" when none has, and always for a review group (only a group
 * of copies lands on a panel branch).
 */
export function groupPanelState(
  tasks: { id: string; kind?: string }[],
  meetings: Pick<MeetingView, "refs" | "dropped" | "panel_state" | "created_at">[],
): string {
  if (tasks.some((t) => t.kind === "review")) return "";
  const ids = new Set(tasks.map((t) => t.id));
  const hit = meetings
    .filter((m) => m.panel_state && [...(m.refs ?? []), ...(m.dropped ?? [])].some((r) => !!r.task && ids.has(r.task)))
    .sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at));
  return hit[0]?.panel_state ?? "";
}
