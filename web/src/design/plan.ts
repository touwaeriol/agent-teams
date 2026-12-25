// 设计稿专用（#175，不合进 develop）：里程碑、项目目标、观察员、交付方式的虚构数据和页面间共用的状态。
// 四块并行开发共用这一份，内容逐字一致；要加字段先告诉组长。
import { reactive } from "vue";

export type Delivery = "follow" | "pr" | "auto" | "manual" | "report";
export const DELIVERY: Record<Delivery, { label: string; hint: string }> = {
  follow: { label: "跟随项目默认", hint: "" },
  pr: { label: "开出 PR 就算完成", hint: "PR 留给你在 GitHub 上合并" },
  auto: { label: "检查通过后自动合并", hint: "全程不用你管" },
  manual: { label: "等我验收", hint: "推送给你，点“通过并合并”才合并" },
  report: { label: "交报告，不开 PR", hint: "只读的工作，报告发给你就算完成" },
};

export interface Milestone {
  id: string;
  title: string;
  /** 做到什么算完成。 */
  done_when: string;
  status: "done" | "active" | "todo";
  done_at?: string;
  /** 属于它的任务（讨论串编号）。 */
  threads: number[];
}
/** 观察员提出的一条“值得关注”。 */
export interface Attention {
  id: string;
  title: string;
  detail: string;
  thread_no?: number;
  state: "open" | "handed" | "ignored";
}
/** 对照目标检查里的一项。 */
export interface GoalItem {
  title: string;
  threads: number[];
  status: "done" | "active" | "waiting" | "review" | "todo" | "missing";
}
export interface Change {
  title: string;
  note: string;
  thread_no: number;
}
export interface Digest {
  date: string;
  text: string;
}
export interface ProjectPlan {
  goal: string;
  /** none = 老项目还没有里程碑；draft = 统筹拆好等用户确认；ready = 已确认。 */
  state: "none" | "draft" | "ready";
  milestones: Milestone[];
  attention: Attention[];
  goal_items: GoalItem[];
  changes: Change[];
  last_seen: string;
  checked_at: string;
  digests: Digest[];
  /** 本项目停用的岗位 key。 */
  roles_disabled: string[];
  observer: boolean;
  digest: boolean;
}

export const plans = reactive<Record<string, ProjectPlan>>({
  p1: {
    goal: "让团队在网页上指挥一组 AI 员工干活：分派、审批、验收都在一个地方，手机上也能处理。",
    state: "ready",
    milestones: [
      { id: "m1", title: "能建项目、能开工", done_when: "从新建项目到第一次分派不用离开网页", status: "done", done_at: "12 月 20 日", threads: [9, 10] },
      { id: "m2", title: "审批和验收都能在网页完成", done_when: "提问、权限请求、PR 验收都有卡片，答完马上继续", status: "active", threads: [11, 12, 13] },
      { id: "m3", title: "对外上线", done_when: "落地页可访问，正式环境跑通一次完整流程", status: "todo", threads: [14, 15] },
    ],
    attention: [
      { id: "a1", title: "“手机上也能处理”没有任务负责", detail: "目标里写了手机，现有任务的步骤里都没有手机验证。", state: "open" },
      { id: "a2", title: "#13 在等你，后面的联调排不上", detail: "节点登录方式已等 8 分钟没有回答，#12 的联调要用它。", thread_no: 13, state: "open" },
    ],
    goal_items: [
      { title: "在网页上分派工作", threads: [9, 10], status: "done" },
      { title: "在网页上审批", threads: [12], status: "waiting" },
      { title: "在网页上验收", threads: [11], status: "review" },
      { title: "接入多种 AI 员工", threads: [13], status: "waiting" },
      { title: "对外上线", threads: [14, 15], status: "active" },
      { title: "手机上也能处理", threads: [], status: "missing" },
    ],
    changes: [
      { title: "#11 项目菜单等你验收", note: "PR #41 · 20 分钟前", thread_no: 11 },
      { title: "#14 落地页发布了第 2 版", note: "交付物 · 2 分钟前", thread_no: 14 },
      { title: "#15 部署完成，等组长收尾", note: "51 分钟前", thread_no: 15 },
    ],
    last_seen: "昨天 22:10",
    checked_at: "08:00",
    digests: [
      { date: "12 月 24 日", text: "4 件事等你处理。落地页发布了第 2 版。有 1 处偏离目标：没有任务负责手机端。" },
      { date: "12 月 23 日", text: "#11 项目菜单做完，等你验收。没有偏离目标的地方。" },
      { date: "12 月 20 日", text: "里程碑“能建项目、能开工”完成。" },
    ],
    roles_disabled: [],
    observer: true,
    digest: true,
  },
});

/** 没有数据的项目按“老项目，还没有里程碑”处理。 */
export function planOf(pid: string): ProjectPlan {
  return (plans[pid] ??= { goal: "", state: "none", milestones: [], attention: [], goal_items: [], changes: [], last_seen: "昨天 22:10", checked_at: "08:00", digests: [], roles_disabled: [], observer: true, digest: true });
}

/** 流程的交付方式，键是流程 id；没写的是 follow。 */
export const flowDelivery = reactive<Record<string, Delivery>>({});
/** 任务用的流程名和单独改过的交付方式，键是讨论串编号。 */
export const taskFlow: Record<number, string> = { 11: "功能开发", 12: "功能开发", 13: "功能开发", 14: "功能开发", 15: "功能开发", 9: "功能开发", 10: "功能开发", 6: "缺陷修复" };
export const taskDelivery = reactive<Record<number, Delivery>>({});
