// Account deletion requests (App Store 5.1.1(v)): the user asks in the app, an admin confirms within DELETION_DAYS.
import { $t, intlLocale } from "@/i18n";

/** The promise made to the user and in privacy.html §5. */
export const DELETION_DAYS = 7;

/** "已于 {time} 提交，等待管理员处理…" for a request made at iso. */
export function pendingNote(iso: string): string {
  return $t("已于 {time} 提交，等待管理员处理，通常 {days} 天内完成删除。", { time: new Date(iso).toLocaleString(intlLocale()), days: DELETION_DAYS });
}
