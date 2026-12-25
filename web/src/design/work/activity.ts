// 收件箱“动态”的虚构数据（#175 设计稿）：里程碑完成、任务完成、观察员提醒、统筹已经在处理的失败。不用用户处理，看过就好。
import { CircleAlert, CircleCheck, Eye, Flag } from "lucide-vue-next";
import type { Component } from "vue";

export type ActivityKind = "milestone" | "done" | "observer" | "handled";
export interface Activity {
  id: string;
  kind: ActivityKind;
  pid: string;
  title: string;
  detail: string;
  /** 多少分钟前。 */
  min: number;
  /** 点开去哪（项目内的地址）。 */
  to: string;
}
export const ACTIVITY_LOOK: Record<ActivityKind, { icon: Component; label: string; tone: string; tile: string }> = {
  milestone: { icon: Flag, label: "里程碑完成", tone: "bg-ok/10 text-ok", tile: "#2E7D4F" },
  done: { icon: CircleCheck, label: "任务完成", tone: "bg-ok/10 text-ok", tile: "#2E7D4F" },
  observer: { icon: Eye, label: "观察员提醒", tone: "bg-warn/10 text-warn", tile: "#C2570C" },
  handled: { icon: CircleAlert, label: "失败，统筹在处理", tone: "bg-raised text-muted-foreground", tile: "#8A877F" },
};
export const ACTIVITY: Activity[] = [
  { id: "x1", kind: "observer", pid: "p1", title: "“手机上也能处理”没有任务负责", detail: "目标里写了手机，现有任务的步骤里都没有。", min: 95, to: "/projects/p1/observer" },
  { id: "x2", kind: "done", pid: "p1", title: "#10 新建项目的仓库和分支下拉框", detail: "仓库和分支都能搜索着选，已合并。", min: 160, to: "/projects/p1/threads/10" },
  { id: "x3", kind: "handled", pid: "p1", title: "#6 CI 缓存提速", detail: "两次重试都没通过，统筹换了个做法重新安排，不用你管。", min: 60 * 25, to: "/projects/p1/threads/6" },
  { id: "x4", kind: "done", pid: "p1", title: "#9 GitHub 一键连接", detail: "点一次授权就能选仓库，已合并。", min: 60 * 29, to: "/projects/p1/threads/9" },
  { id: "x5", kind: "milestone", pid: "p1", title: "能建项目、能开工", detail: "2 个任务都已合并。下一个：审批和验收都能在网页完成。", min: 60 * 24 * 5, to: "/projects/p1/overview" },
];
export interface ActivityDay {
  day: string;
  items: Activity[];
}
/** 按 今天 / 昨天 / 更早 分组，新的在前。 */
export function activityDays(now = new Date()): ActivityDay[] {
  const start = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const dayOf = (a: Activity) => {
    const at = now.getTime() - a.min * 60_000;
    return at >= start ? "今天" : at >= start - 86_400_000 ? "昨天" : "更早";
  };
  return ["今天", "昨天", "更早"].map((day) => ({ day, items: ACTIVITY.filter((a) => dayOf(a) === day) })).filter((d) => d.items.length);
}
export const activityAt = (a: Activity) => new Date(Date.now() - a.min * 60_000).toISOString();
