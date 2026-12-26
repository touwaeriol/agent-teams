// Editing a task's goal in place (TaskGoal): who may, what the box holds, and what a save sends.
import { reactive } from "vue";
import type { ThreadView } from "@/api/views";
import { $t } from "@/i18n";
import { goalOf } from "./task";

/** The server's limit, in characters. */
export const GOAL_MAX = 300;

/** An edit in progress: the goal it started from and what is in the box. */
export interface GoalDraft {
  from: string;
  text: string;
}

/** Edits in progress by thread id, so opening the chat or another task neither loses one nor saves it to the wrong task. */
export const goalDrafts = reactive(new Map<string, GoalDraft>());

/** Ended tasks are read-only, and so are all tasks of a server that sends no goal. */
export const canEditGoal = (t: Pick<ThreadView, "goal" | "status">): boolean => t.goal !== undefined && !["done", "failed", "archived"].includes(t.status);

/** A goal is one line: pasted line breaks become spaces. */
export const oneLine = (text: string): string => text.replace(/\s*[\r\n]+\s*/g, " ");

export const goalLength = (text: string): number => [...text.trim()].length;

/** The goal to send, or null when saving changes nothing. "" goes back to the title. */
export function goalChange(t: Pick<ThreadView, "goal" | "title">, { from, text }: GoalDraft): string | null {
  const next = oneLine(text).trim();
  const now = oneLine(goalOf(t)).trim();
  if (next === oneLine(from).trim() || next === now) return null;
  if (!next && now === oneLine(t.title).trim()) return null; // it shows the title already
  return next;
}

/** Said after a save: a paused or queued task's lead reads it only once it works again. */
export const goalSavedText = (status: ThreadView["status"]): string =>
  status === "paused" || status === "queued" ? $t("目标已更新，组长开工后会看到") : $t("目标已更新，已通知组长");
