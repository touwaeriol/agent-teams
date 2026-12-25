// 右侧面板（手机上是概览面板）里的两种看法：里程碑 / 全部任务。每个项目记住这次打开后最后选的。
import { reactive } from "vue";
import { planOf } from "../plan";

export type PanelView = "milestones" | "threads";
export const PANEL_VIEWS: { id: PanelView; label: string }[] = [
  { id: "milestones", label: "里程碑" },
  { id: "threads", label: "全部任务" },
];
const chosen = reactive<Record<string, PanelView>>({});
/** 还没有里程碑的老项目先看全部任务。 */
export const panelView = (pid: string): PanelView => chosen[pid] ?? (planOf(pid).state === "none" ? "threads" : "milestones");
export const setPanelView = (pid: string, v: PanelView) => void (chosen[pid] = v);
