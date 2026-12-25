// The other demo projects' plans (plan.ts holds p1's): 口袋记账 has milestones waiting for the user's confirmation;
// 天气卡片 is an older project without any (planOf's default).
import { planOf } from "@/design/plan";

Object.assign(planOf("p2"), {
  goal: "三秒记完一笔账，月底不用自己算，也能和家里人一起记。",
  state: "draft",
  milestones: [
    { id: "p2m1", title: "能记账、能看明细", done_when: "打开就能记一笔，按天看到明细，改错和删除都行", status: "active", threads: [] },
    { id: "p2m2", title: "月底有账单", done_when: "每月自动出一张分类账单，可以分享成图片", status: "todo", threads: [] },
    { id: "p2m3", title: "家人一起记", done_when: "邀请家人进同一个账本，各记各的，合在一起看", status: "todo", threads: [] },
  ],
});
Object.assign(planOf("p3"), { goal: "一眼看到今天穿什么、带不带伞。" });
