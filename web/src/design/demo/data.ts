// The demo's own project (#176), put into the mock's data before it starts: a finished milestone, one under way with
// about twenty finished tasks and one or two of every other state, archived tasks, and a task with subtasks. All made up.
import { ago, deliverables, projects, questions, threads } from "../../../mock/fixtures.mjs";
import { GOALS, PLANS } from "../../../mock/home.mjs";

export const PID = "shop";
const HOUR = 60;
const DAY = 24 * HOUR;

const base = projects[0];
projects.unshift({
  ...base, id: PID, name: "云杉小店", description: "手作店铺的网上商城", icon: "color:#C8622A", repo: "acme/spruce-shop", pinned: true, waiting: 4, merge_policy: "manual",
  repos: [{ repo: "acme/spruce-shop", git_connection_id: "g1", base_branch: "main" }, { repo: "acme/spruce-admin", git_connection_id: "g1", base_branch: "main" }],
  context: "前端 Vue，后端 Go。改完跑单测和构建。", updated_at: ago(1), created_at: ago(DAY * 30),
});
GOALS[PID] = "让顾客在手机上三步下完单，店主一个人也能管好订单和售后。";

const milestone = (id: string, title: string, done_when: string, status: string, done_at: string | null = null) => ({ id, title, done_when, status, threads: [], done_at, created_at: ago(DAY * 28), updated_at: ago(DAY) });
PLANS[PID] = {
  confirmed: true,
  items: [
    milestone("sm_1", "能逛、能下单、能付款", "从首页到付款成功不超过三步，微信和支付宝都能付。", "done", ago(DAY * 12)),
    milestone("sm_2", "大促前把体验和后台补齐", "列表秒开，售后能在后台点几下处理完，大促当天不用人盯着。", "doing"),
    milestone("sm_3", "会员和复购", "老顾客能攒积分、收到补货提醒。", "todo"),
  ],
};

type Extra = Record<string, unknown>;
const EMPTY = { waiting: 0, questions_open: 0, approvals_open: 0, tasks_total: 0, tasks_done: 0, main_total: 0, main_done: 0, tasks_open: 0 };
const lead = threads.find((t) => t.no === 15)?.members as Extra[];
const step = (no: number, pos: number, title: string, status: string) => ({ id: `s${no}${pos}`, pos, title, status, auto_done: status === "done", tasks_total: 1, tasks_done: status === "done" ? 1 : 0 });

function add(milestone_id: string | null, no: number, title: string, status: string, min: number, extra: Extra = {}) {
  const steps = (extra.main_tasks as { status: string }[] | undefined) ?? [];
  const ended = status === "done" || status === "failed" || status === "archived";
  threads.push({
    id: `${PID}${no}`, project_id: PID, no, title, brief: title, status, milestone_id, queue_position: null, pause_reason: status === "paused" ? "user" : "", branch: `thread/${no}`, base_branch: "main",
    pr_number: null, pr_url: null, pr_state: null, merge_error: null, merge_policy: "manual", summary: "", auto_approve: false, opened_by: "coordinator", members: lead.slice(0, 1), main_tasks: steps,
    lead_last: null, cost_usd_est: null, finish_ready_at: null, created_at: ago(min + DAY), updated_at: ago(min), started_at: ago(min + DAY), finished_at: ended ? ago(min) : null, dispatch: null, parent_no: null, merges_first_time: true,
    ...extra, counts: { ...EMPTY, main_total: steps.length, main_done: steps.filter((s) => s.status === "done").length, ...(extra.counts as Extra | undefined) },
  });
}
const merged = (n: number, summary: string): Extra => ({ pr_number: n, pr_url: `https://github.com/acme/spruce-shop/pull/${n}`, pr_state: "merged", summary });
const open = (n: number, summary: string): Extra => ({ ...merged(n, summary), pr_state: "open" });

const M1: [number, string, string][] = [
  [112, "首页和分类浏览", "首页、分类、搜索三个入口都通了，图片懒加载。"],
  [113, "商品详情页", "规格、库存、运费一屏看清，支持左右滑大图。"],
  [114, "购物车和结算", "改数量、删商品、选地址都在一页完成。"],
  [115, "接入微信支付", "下单到支付成功走通，掉单会自动补查。"],
  [116, "接入支付宝", "手机和电脑都能付，退款走原路。"],
  [117, "订单列表和详情", "顾客能看到每一单走到哪一步。"],
  [118, "短信登录", "验证码 60 秒内可重发，防刷已加。"],
  [119, "上线第一版", "正式环境跑通一次真实下单和退款。"],
];
M1.forEach(([no, title, summary], i) => add("sm_1", no, title, "done", DAY * (12 + (8 - i)), merged(no - 80, summary)));

const M2: [number, string, string][] = [
  [121, "列表页首屏提速", "首屏从 2.8 秒降到 0.9 秒，图片换成 WebP。"],
  [122, "库存不足时的提示", "下单前就提示缺货，并推荐相近款式。"],
  [123, "后台订单筛选", "按状态、日期、金额筛选，条件会记住。"],
  [124, "发货单批量打印", "一次最多打印 50 张，模板可以改店名。"],
  [125, "优惠券：满减和包邮", "两种券都能发能用，叠加规则写进了说明。"],
  [126, "快递单号自动识别", "粘贴单号就能认出是哪家快递。"],
  [127, "退款原因统计", "后台新增一页，按周看退款原因占比。"],
  [128, "图片上传压缩", "上传时自动压到 300 KB 以内，肉眼看不出差别。"],
  [129, "客服快捷回复", "常用话术可以存、可以排序，输入 / 就能调出来。"],
  [130, "商品批量上下架", "勾选后一次处理，有撤销。"],
  [131, "调研：要不要上小程序", "结论：先不做。现在的访问里 9 成来自微信内网页，体验已经够用。"],
  [132, "收货地址识别", "粘贴整段地址自动拆成姓名、电话和省市区。"],
  [133, "库存预警", "低于设定数量时提醒店主，一天最多一次。"],
  [134, "订单导出表格", "按当前筛选条件导出，1 万单以内十秒出结果。"],
  [135, "错误页和断网提示", "断网时保留购物车，恢复后自动重试。"],
  [136, "商品评价", "买过才能评，可以带图，店主能回复。"],
  [137, "评价里的图片审核", "疑似违规的先不展示，等店主确认。"],
  [138, "后台数据看板", "今天卖了多少、哪件卖得最好，打开就能看到。"],
  [139, "下单短信通知", "付款成功和发货各一条，顾客可以关掉。"],
  [140, "压测：大促当天的下单量", "按平时的 20 倍压了 30 分钟，没有丢单，最慢 1.2 秒。"],
];
const NO_PR = new Set([131, 140]);
M2.forEach(([no, title, summary], i) =>
  add("sm_2", no, title, "done", HOUR * (3 + (M2.length - i) * 9), { ...(NO_PR.has(no) ? { summary } : merged(no - 80, summary)), parent_no: no === 137 ? 136 : null }),
);

add("sm_2", 150, "大促页面和倒计时", "running", 4, {
  main_tasks: [step(150, 1, "页面和倒计时", "done"), step(150, 2, "库存实时刷新", "doing"), step(150, 3, "手机上过一遍", "todo")], counts: { tasks_total: 5, tasks_done: 3, tasks_open: 2 },
});
add("sm_2", 151, "售后：退货退款流程", "running", 11, {
  main_tasks: [step(151, 1, "顾客申请退货", "done"), step(151, 2, "店主审核和退款", "doing"), step(151, 3, "开 PR", "todo")], counts: { tasks_total: 6, tasks_done: 3, tasks_open: 3 },
});
add("sm_2", 152, "退款原路返回的对账", "running", 16, { parent_no: 151, main_tasks: [step(152, 1, "对账规则", "done"), step(152, 2, "差额提醒", "doing")] });
add("sm_2", 153, "退货地址支持多个仓库", "queued", 25, { parent_no: 151, queue_position: 2 });
add("sm_2", 154, "商品搜索支持错别字", "paused", 130, { main_tasks: [step(154, 1, "整理同义词", "done"), step(154, 2, "接入搜索", "doing")] });
add("sm_2", 155, "运费模板按重量计算", "waiting", 18, { main_tasks: [step(155, 1, "确认计费规则", "doing"), step(155, 2, "改结算页", "todo")], counts: { waiting: 1, questions_open: 1 } });
add("sm_2", 156, "后台支持深色模式", "review", 42, { ...open(76, "18 个页面都换好了，截图附在 PR 里。"), main_tasks: [step(156, 1, "换颜色", "done"), step(156, 2, "逐页检查", "done")] });
add("sm_2", 157, "下单页支持留言", "review", 95, { ...open(77, "留言会打印在发货单上，最多 100 字。"), main_tasks: [step(157, 1, "加输入框", "done")] });
add("sm_2", 158, "旧订单数据迁移", "failed", 320, { summary: "第 3 批数据里有重复的订单号，重试两次都没过，需要先定去重规则。" });
add("sm_3", 160, "积分规则怎么定", "queued", 60, { queue_position: 3 });
add(null, 161, "整理店铺装修素材", "running", 33, { main_tasks: [step(161, 1, "收集图片", "doing"), step(161, 2, "统一尺寸", "todo")] });

const put = (from: string, summary: string) => ({ archived_from: from, summary });
add("sm_2", 141, "旧后台下线", "archived", DAY * 6, { ...put("done", "旧地址会跳到新后台，保留 30 天。") });
add("sm_2", 142, "修复规格图错位", "archived", DAY * 7, { ...put("done", "窄屏下规格图不再错位。") });
add("sm_1", 120, "试做：语音搜索", "archived", DAY * 14, { ...put("running", "识别不够准，先放一放。") });

questions[`${PID}155`] = [{
  id: "shopq1", conversation_id: `${PID}155`, thread_no: 155, asker: "lead", task_id: null, audience: "user", kind: "question", text: "不足 1 公斤按 1 公斤算，还是按实际重量算？", options: ["按 1 公斤算", "按实际重量算"], detail: {}, blocking: true,
  answer: null, status: "open", decided_by: null, created_at: ago(18), answered_at: null,
}];
const doc = (id: string, no: number, title: string, min: number) => ({ id, project_id: PID, thread_no: no, kind: "doc", title, url: "about:blank", detail: { summary: title }, published_by: "dev-1", created_at: ago(min), updated_at: ago(min) });
deliverables.unshift(doc("sd1", 140, "大促压测报告", 12 * HOUR), doc("sd2", 131, "小程序调研结论", 80 * HOUR), doc("sd3", 138, "看板指标口径", 30 * HOUR), doc("sd4", 156, "深色模式前后对比", 45), doc("sd5", 121, "首屏提速记录", 170 * HOUR));
