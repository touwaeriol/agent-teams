// Status state labels kept for settings/team/staff.ts compatibility (#127 removes staff.ts).
import { $t } from "@/i18n";

export const STATE_LABELS: Record<string, string> = {
  typing: $t("写代码"),
  reading: $t("看代码"),
  running: $t("跑命令"),
  thinking: $t("思考"),
  raising_hand: $t("举手"),
  idle: $t("空闲"),
  waiting: $t("等待"),
  queued: $t("排队等工位"),
  offline: $t("离线"),
  broken: $t("出错"),
};
