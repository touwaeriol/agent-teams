// Demo data for the mock API: made-up projects; their goals, milestones and changes are in home.mjs.
const now = Date.now();
export const ago = (min) => new Date(now - min * 60_000).toISOString();

export const me = {
  id: "u1", email: "lin@example.com", display_name: "lin", role: "admin", active: true, max_nodes: null,
  must_change_password: false, created_at: ago(60 * 24 * 4), locale: "zh-CN",
};

const delivery = {
  gates: { review: true, decision: true, merge_queue: true },
  ci: { mode: "checks", required: [], appear_timeout_s: 300, timeout_s: 3600, on_missing: "pass" },
  merge_method: "squash", approval_timeout_s: null, notify_on_ask: true, allow_workflow_edits: false, lead_review_timeout_s: 120,
};

const project = (id, name, extra = {}) => ({
  repos: extra.repo ? [{ repo: extra.repo, branch: extra.branch ?? "main", git_connection_id: extra.git_connection_id ?? null }] : [], workflows_enabled: [], workflows_disabled: [], agent_runs_per_thread: 4,
  id, name, description: "", context: "", repo: null, branch: "main", git_connection_id: null, pinned: false, archived: false,
  work_mode: "worktree", auto_approve: false, merge_policy: "pr", delivery, waiting: 0,
  icon: "", coordinator_pick: { agent: "claude", model: "", effort: "" }, lead_pick: { agent: "", model: "", effort: "" }, auto_resume: false, title_source: "manual",
  threads_active: 0, created_at: ago(60 * 24 * 3), updated_at: ago(30), ...extra,
});

export const projects = [
  project("p1", "小队指挥台", {
    icon: "color:#2E7D4F", auto_resume: true, lead_pick: { agent: "", model: "", effort: "medium" },
    pinned: true, waiting: 4, merge_policy: "manual", threads_active: 2, repo: "acme/crew-console", git_connection_id: "g1", updated_at: ago(1),
    description: "在网页上指挥一组 AI 员工干活",
    context: "后端 FastAPI + asyncpg，前端 React + Vite（pnpm）。改完跑 ruff、mypy、pytest 和 vite build。提交信息用中文。",
  }),
  project("p2", "口袋记账", { icon: "color:#C8622A", description: "三秒记一笔的记账小程序", repo: "acme/pocket-ledger", branch: "develop", git_connection_id: "g1", updated_at: ago(40) }),
  project("p3", "天气卡片", { icon: "color:#4C7BD0", description: "桌面天气小组件", threads_active: 1, repo: "acme/weather-cards", git_connection_id: "g1", updated_at: ago(90) }),
  project("p4", "读书笔记", { description: "把划线整理成笔记", updated_at: ago(300) }),
  project("p5", "旧官网", { archived: true }),
  project("p6", "实验田", { archived: true }),
];

const look = (color, outfit, accessory, hair = null) => ({ color, outfit, accessory, hair });
const node = (id, name) => ({ id, name, online: true });
const st = (state, bubble, extra = {}) => ({ state, substate: "", bubble, bubble_kind: "", task_id: "", task_kind: "", tier: "", role: "", since: ago(4), seq: 1, ...extra });
const emp = (id, name, tier, role, title, runtime, nodeRef, lk, status) => ({ id, name, tier, role, title, runtime, node: nodeRef, look: lk, status });

const RC = node("n1", "studio-1");
const CVP = node("n2", "studio-2");

export const coordinator = emp("e0", "统筹", "coordinator", "coordinator", "项目统筹", "claude", RC, look("#7A4FD1", "hoodie", "headset", "#3B2A20"), st("idle", ""));

const step = (id, pos, title, status, done = 0, total = 0) => ({ id, pos, title, status, auto_done: status === "done", tasks_total: total, tasks_done: done });
const counts = (c) => ({ waiting: 0, questions_open: 0, approvals_open: 0, tasks_total: 0, tasks_done: 0, main_total: 0, main_done: 0, tasks_open: Math.max(0, (c.tasks_total ?? 0) - (c.tasks_done ?? 0)), ...c });

const members12 = [
  emp("e12l", "lead-12", "lead", "lead", "组长", "claude", RC, look("#C8622A", "suit", "none", "#3B2A20"), st("reading", "审查 dev-1 的提交（只读，不改代码）")),
  emp("e12d1", "dev-1", "member", "dev", "开发", "claude", RC, look("#4C7BD0", "tee", "none"), st("waiting", "等审查：审批走 permission-prompt-tool", { substate: "review" })),
  emp("e12d2", "dev-2", "member", "dev", "开发", "claude", CVP, look("#4C7BD0", "tee", "none"), st("raising_hand", "提问 / 审批卡片 · 等你批准一条命令", { bubble_kind: "ask" })),
  emp("e12q", "qa-1", "member", "qa", "测试", "codex", CVP, look("#3F8F6B", "coat", "glasses"), st("running", "PG 往返测试", { substate: "test" })),
];
const members13 = [
  emp("e13l", "lead-13", "lead", "lead", "组长", "claude", RC, look("#C8622A", "suit", "none", "#3B2A20"), st("thinking", "")),
  emp("e13d", "dev-1", "member", "dev", "开发", "claude", RC, look("#4C7BD0", "tee", "none"), st("idle", "")),
  emp("e13q", "qa-1", "member", "qa", "测试", "codex", CVP, look("#3F8F6B", "coat", "glasses"), st("raising_hand", "等你的回答")),
  // An Antigravity member with no node that has agy logged in (#41/#42): queued · no_runtime, the reason in its bubble.
  emp("e13g", "rev-1", "member", "reviewer", "审查", "antigravity", null, look("#2F6FB0", "coat", "none"), st("queued", "没有已登录 Antigravity 的在线节点", { substate: "no_runtime" })),
];

const thread = (no, title, status, extra) => ({
  id: `t${no}`, project_id: "p1", no, title, brief: "", status, queue_position: null, pause_reason: "", branch: `thread/${no}`, base_branch: "main",
  pr_number: null, pr_url: null, pr_state: null, merge_error: null, merge_policy: "pr", summary: "", auto_approve: false, opened_by: "coordinator", members: [], main_tasks: [],
  counts: counts({}), lead_last: null, cost_usd_est: null, finish_ready_at: null, created_at: ago(70), updated_at: ago(10), dispatch: null, ...extra,
});

export const threads = [
  thread(15, "部署正式环境", "running", {
    brief: "把控制台部署到正式环境 https://console.example.com，跑通一次从新建项目到验收的完整流程。",
    branch: "thread/15-deploy", updated_at: ago(51), started_at: ago(300),
    members: [emp("e15l", "lead-15", "lead", "lead", "组长", "claude", RC, look("#C8622A", "suit", "none"), st("idle", "")), emp("e15d", "dev-1", "member", "dev", "开发", "claude", RC, look("#4C7BD0", "tee", "none"), st("idle", ""))],
    summary: "已部署到 console.example.com，健康检查和冒烟测试全部通过。",
    main_tasks: [step("m151", 1, "准备服务器和域名", "done", 1, 1), step("m152", 2, "部署并跑健康检查", "done", 2, 2), step("m153", 3, "跑通一次完整流程", "done", 2, 2), step("m154", 4, "收尾：写部署说明", "doing", 0, 1)],
    lead_last: { text: "部署完成，完整流程跑通了。\n我把部署说明写完就收尾。", at: ago(51) },
    counts: counts({ tasks_total: 6, tasks_done: 5, main_total: 4, main_done: 3 }),
  }),
  thread(14, "落地页改版", "running", {
    brief: "重做落地页：首屏说清楚产品是干什么的，加上定价，手机上也要好看。",
    branch: "thread/14-landing", updated_at: ago(2), started_at: ago(90),
    members: [emp("e14l", "lead-14", "lead", "lead", "组长", "claude", RC, look("#C8622A", "suit", "none"), st("idle", "")), emp("e14d", "designer-1", "member", "designer", "设计", "claude", CVP, look("#A2346B", "tee", "none"), st("typing", "调整首屏排版"))],
    summary: "首屏和定价区完成，正在调整移动端。",
    main_tasks: [step("m141", 1, "首屏和定价区", "done", 2, 2), step("m142", 2, "手机端排版", "doing", 0, 1), step("m143", 3, "上线前检查：链接、速度、分享图", "todo", 0, 1)],
    lead_last: { text: "首屏和定价区发布了第 2 版，designer-1 在调手机端排版。", at: ago(2) },
    counts: counts({ tasks_total: 4, tasks_done: 2, main_total: 3, main_done: 1 }),
  }),
  thread(13, "Codex 员工接入", "running", {
    pinned_at: ago(30),
    branch: "thread/13-codex", updated_at: ago(8), started_at: ago(66), members: members13,
    summary: "组长问：节点上还没装 codex，先用 CODEX_API_KEY 还是你去登录？",
    main_tasks: [step("m131", 1, "CodexWorker 与事件解析", "done", 2, 2), step("m132", 2, "节点安装与登录", "doing", 1, 3), step("m133", 3, "联调", "todo", 0, 1)],
    counts: counts({ waiting: 1, questions_open: 1, tasks_total: 6, tasks_done: 3, main_total: 3, main_done: 1 }),
    lead_last: { text: "代码部分已完成并通过测试，剩下要在节点上装好 codex 才能联调。", at: ago(9) },
    // The brief the coordinator handed the lead, from the user's project-chat message 1 (with a screenshot).
    brief: "## 目标\n\n让 **Codex 员工**能像 Claude 员工一样领任务、汇报和提问。\n\n## 要做\n\n1. 节点上实现 `CodexWorker`：启动、事件流解析、中断与恢复\n2. 员工配置里可以选 `codex`，模型在岗位里手动填写\n3. 提问 / 审批卡片在网页上能点，结果回传给 Codex\n4. 节点安装脚本检测并安装 codex CLI\n\n## 验收\n\n- 在 studio-2 节点上用 Codex 员工跑通一个小任务\n- `go test ./...` 与 web 测试全部通过",
    dispatch: {
      opened_by: "coordinator",
      at: ago(66),
      source: { message_id: 1, content: "员工之间要能互相沟通，审批卡片要能在网页上点。另外 Codex 员工也接上。", attachments: [{ id: "img_seed", name: "截图.png", content_type: "image/svg+xml", size: 0 }], created_at: ago(75) },
    },
  }),
  thread(12, "员工通信与审批", "running", {
    branch: "thread/12-employee-comms", updated_at: ago(0.5), created_at: ago(70), started_at: ago(68), members: members12,
    brief: "审批卡片要能在网页上直接点，员工之间也要能互相发消息。细节见 `docs/agent-comms.md`。",
    dispatch: { opened_by: "user", at: ago(70), source: null },
    summary: "后端已完成待审查，网页卡片进行中；dev-2 有一条命令等你批准。",
    main_tasks: [
      step("m121", 1, "实现约定：工具、事件、数据表和接口", "done", 1, 1),
      step("m122", 2, "后端通信与审批", "done", 5, 5),
      step("m123", 3, "网页卡片：提问 / 审批、计划、子任务", "doing", 2, 4),
      step("m124", 4, "联调验证：真实节点跑通", "todo", 0, 3),
      step("m125", 5, "开 PR 并交统筹验收", "todo"),
    ],
    counts: counts({ waiting: 1, approvals_open: 1, tasks_total: 13, tasks_done: 7, main_total: 5, main_done: 2 }),
    lead_last: { text: "后端已合并进任务分支，网页卡片还差计划和子任务展示，预计再 1 小时。", at: ago(3) },
  }),
  thread(11, "项目菜单（置顶 / 归档 / 删除）", "review", {
    branch: "thread/11-project-menu", updated_at: ago(20), merge_policy: "manual", pr_number: 41, pr_url: "https://github.com/acme/crew-console/pull/41", pr_state: "open",
    members: [emp("e11l", "lead-11", "lead", "lead", "组长", "claude", RC, look("#C8622A", "suit", "none"), st("idle", "")), emp("e11d", "dev-1", "member", "dev", "开发", "claude", RC, look("#4C7BD0", "tee", "none"), st("idle", "已完成")), emp("e11q", "qa-1", "member", "qa", "测试", "codex", CVP, look("#3F8F6B", "coat", "glasses"), st("idle", "已完成"))],
    summary: "全部完成，测试 248 项通过，PR #41 等你验收。",
    main_tasks: [step("m111", 1, "后端字段与接口", "done", 2, 2), step("m112", 2, "侧栏菜单", "done", 3, 3), step("m113", 3, "测试与 PR", "done", 1, 1)],
    counts: counts({ tasks_total: 6, tasks_done: 6, main_total: 3, main_done: 3 }), lead_last: { text: "全部完成，PR 已开。", at: ago(20) },
  }),
  thread(10, "新建项目的仓库和分支下拉框", "done", {
    remind_at: ago(-60 * 18),
    branch: "thread/10-repo-combobox", updated_at: ago(60), pr_number: 39, pr_state: "merged",
    members: [emp("e10l", "lead-10", "lead", "lead", "组长", "claude", RC, look("#C8622A", "suit", "none"), st("idle", "")), emp("e10d", "dev-2", "member", "dev", "开发", "claude", CVP, look("#4C7BD0", "tee", "none"), st("idle", "已完成"))],
    summary: "仓库、基准分支改为可搜索下拉，已合并到 main。",
    main_tasks: [step("m101", 1, "仓库下拉", "done", 1, 1), step("m102", 2, "分支下拉", "done", 1, 1)],
    counts: counts({ tasks_total: 2, tasks_done: 2, main_total: 2, main_done: 2 }), lead_last: { text: "已合并。", at: ago(60) },
  }),
  thread(9, "GitHub 一键连接", "done", {
    branch: "thread/9-github-app", updated_at: ago(180), pr_number: 36, pr_state: "merged",
    members: [emp("e9l", "lead-9", "lead", "lead", "组长", "claude", RC, look("#C8622A", "suit", "none"), st("idle", "")), emp("e9d1", "dev-1", "member", "dev", "开发", "claude", RC, look("#4C7BD0", "tee", "none"), st("idle", "")), emp("e9d2", "dev-2", "member", "dev", "开发", "claude", CVP, look("#4C7BD0", "tee", "none"), st("idle", ""))],
    summary: "GitHub App 安装授权，令牌每次运行现取。",
    main_tasks: ["注册 GitHub App", "安装授权页", "令牌按需现取", "测试与 PR"].map((t, i) => step(`m9${i + 1}`, i + 1, t, "done", 1, 1)),
    counts: counts({ tasks_total: 4, tasks_done: 4, main_total: 4, main_done: 4 }),
  }),
  thread(6, "CI 缓存提速", "failed", {
    branch: "thread/6-ci-cache", updated_at: ago(60 * 24 * 2), summary: "缓存键冲突，两次重试都失败。",
    main_tasks: [step("m61", 1, "复现并定位", "done", 1, 1), step("m62", 2, "修好缓存键", "doing", 0, 1)],
    counts: counts({ tasks_total: 2, tasks_done: 1, main_total: 2, main_done: 1 }),
  }),
  thread(8, "旧版 YAML 团队配置迁移", "archived", {
    branch: "thread/8-yaml", updated_at: ago(60 * 26), summary: "迁移脚本已合并，旧配置自动转换。",
    counts: counts({ tasks_total: 3, tasks_done: 3, main_total: 2, main_done: 2 }),
  }),
  thread(7, "节点安装脚本", "archived", { branch: "thread/7-install", updated_at: ago(60 * 40), summary: "一行命令安装节点。" }),
];

/** The other projects' threads: 天气卡片 is an older project whose work was never put into milestones. */
const other = (pid, no, title, status, extra) => ({ ...thread(no, title, status, extra), id: `${pid}t${no}`, project_id: pid });
const lead = (id, state = "idle") => [emp(id, "lead", "lead", "lead", "组长", "claude", RC, look("#C8622A", "suit", "none"), st(state, ""))];
threads.push(
  other("p3", 7, "小组件支持深色", "running", {
    updated_at: ago(12), started_at: ago(140), members: lead("e3a", "typing"), summary: "颜色已经换好，正在核对图标在深色下的对比度。",
    main_tasks: [step("p3m1", 1, "整理颜色", "done", 1, 1), step("p3m2", 2, "图标和背景适配", "doing", 1, 2), step("p3m3", 3, "测试与 PR", "todo", 0, 1)],
    counts: counts({ tasks_total: 4, tasks_done: 2, main_total: 3, main_done: 1 }),
  }),
  other("p3", 6, "定位失败时给出手动选城市", "paused", {
    updated_at: ago(60 * 26), started_at: ago(60 * 30), members: lead("e3b"), pause_reason: "user", summary: "城市列表做好了，先暂停，等深色做完再继续。",
    main_tasks: [step("p3m4", 1, "城市列表", "done", 1, 1), step("p3m5", 2, "搜索和最近选过的", "todo", 0, 1)],
    counts: counts({ tasks_total: 2, tasks_done: 1, main_total: 2, main_done: 1 }),
  }),
  other("p3", 5, "一周预报改成横向滑动", "done", { updated_at: ago(60 * 50), finished_at: ago(60 * 50), pr_number: 18, pr_state: "merged", summary: "一周预报可以左右滑，已合并。", counts: counts({ tasks_total: 3, tasks_done: 3, main_total: 2, main_done: 2 }) }),
  other("p3", 4, "修复跨时区日期错一天", "done", { updated_at: ago(60 * 98), finished_at: ago(60 * 98), pr_number: 15, pr_state: "merged", summary: "按城市时区取日期，补了 6 个用例。", counts: counts({ tasks_total: 2, tasks_done: 2, main_total: 2, main_done: 2 }) }),
  other("p4", 2, "导出成 Markdown", "done", { updated_at: ago(60 * 80), finished_at: ago(60 * 80), summary: "按书导出，一本一个文件。", counts: counts({ tasks_total: 2, tasks_done: 2, main_total: 1, main_done: 1 }) }),
);

const flowStep = (id, name, role, x, y, instructions, extra = {}) => ({ id, name, role, x: x * 240, y: y * 130, kind: "work", instructions, ...extra });
const chain = (...ids) => ids.slice(1).map((to, i) => ({ from: ids[i], to, kind: "next" }));
const flow = (id, name, description, min, steps, edges) => ({ id, name, description, enabled_by_default: true, delivery: id === "wf_research" ? "report" : "follow", steps, edges, created_at: ago(60 * 24 * 20), updated_at: ago(min) });
/** GET /api/workflows; home.mjs says which threads follow them. */
export const workflows = [
  flow("wf_feature", "功能开发", "做一个新功能或较大的改动：先定方案，前后端并行，审查和测试都过了再交付。", 60 * 20, [
    flowStep("plan", "定方案", "lead", 0, 1, "写清目标、改哪些地方、接口怎么约定、怎么算做完。"),
    flowStep("back", "后端开发", "dev", 1, 0, "按约定的接口实现，带测试。"),
    flowStep("front", "前端开发", "dev", 1, 2, "电脑和手机两种宽度都要看过。"),
    flowStep("review", "审查", "review", 2, 1, "对照方案看改动，有问题退回。", { kind: "review" }),
    flowStep("test", "测试", "qa", 3, 1, "跑全量测试，走一遍主要流程。", { kind: "review" }),
  ], [{ from: "plan", to: "back", kind: "next" }, { from: "plan", to: "front", kind: "next" }, { from: "back", to: "review", kind: "next" }, { from: "front", to: "review", kind: "next" }, { from: "review", to: "test", kind: "next" }, { from: "review", to: "plan", kind: "reject" }]),
  flow("wf_bugfix", "缺陷修复", "修一个已知的缺陷：先复现，再改，补上回归测试。", 60 * 24 * 2, [
    flowStep("repro", "复现并定位", "dev", 0, 0, "写出能稳定复现的步骤或失败的测试，说明根因在哪一行。"),
    flowStep("fix", "修复", "dev", 1, 0, "改根因，不绕过；改动尽量小。"),
    flowStep("test", "回归测试", "qa", 2, 0, "先前失败的测试通过，再跑一遍相关的全部测试。", { kind: "review" }),
  ], [...chain("repro", "fix", "test"), { from: "test", to: "fix", kind: "reject" }]),
  flow("wf_research", "调研排查", "弄清一个问题或比较几个选项：只读代码和资料，给出结论，不改代码。", 60 * 24 * 6, [
    flowStep("scope", "说清问题", "lead", 0, 0, "列出要回答的问题和判断标准。"),
    flowStep("look", "分头调查", "research", 1, 0, "每个结论写明依据。", { multi: { count: 2, agents: ["claude", "antigravity"] } }),
    flowStep("report", "写结论", "lead", 2, 0, "一页以内：结论、依据、建议。"),
  ], chain("scope", "look", "report")),
];

const q = (id, thread_no, asker, kind, text, extra = {}) => ({
  id, conversation_id: thread_no ? `t${thread_no}` : "c0", thread_no, asker, task_id: null, audience: "user", kind, text, options: [], detail: {}, blocking: true, answer: null, status: "open",
  decided_by: null, created_at: ago(5), answered_at: null, ...extra,
});

export const questions = {
  t12: [
    q("q0", 12, "a1", "approval", "允许执行命令？", { detail: { tool_name: "Bash", input: { command: "pnpm test" }, reviewer: "lead-12", review: { by: "lead:lead-12", decision: "allow", reason: "任务要跑测试" } }, status: "answered", answer: "allow", decided_by: "lead:lead-12", answered_at: ago(4) }),
    q("q1", 12, "a2", "approval", "请求在容器中安装虚拟滚动依赖并执行前端测试", { detail: { tool_name: "Bash", input: { command: "npm add -D @tanstack/vue-virtual && npm test" }, reviewer: "lead-12", review: { by: "lead:lead-12", decision: "ask_user", reason: "要加新依赖，请你确认" } }, task_id: "t6" }),
  ],
  t13: [q("q2", 13, "lead-13", "question", "节点上还没装 codex，先用 CODEX_API_KEY 还是你去登录？", { created_at: ago(8), options: ["用 CODEX_API_KEY", "我去登录"], detail: { questions: [{ question: "节点上还没装 codex，先用 CODEX_API_KEY 还是你去登录？", header: "登录方式", options: [
    { label: "用 CODEX_API_KEY", description: "按用量计费，马上能用；以后可以再换成登录。", recommended: true },
    { label: "我去登录", description: "用你的订阅额度，要你在节点上登录一次。" },
  ] }] } })],
  c0: [
    q("q8", null, "统筹", "question", "旧的登录令牌要不要一次切掉？", {
      blocking: false, created_at: ago(3), options: ["一次切掉", "先留着"],
      detail: { questions: [{ question: "旧的登录令牌要不要一次切掉？", header: "登录令牌", options: [
        { label: "一次切掉", description: "代码最简单；上线后所有人要重新登录一次。", recommended: true },
        { label: "先留着", description: "新登录用新令牌，旧的等它过期；要多维护一个版本。" },
      ] }] },
    }),
  ],
};

const msg = (id, role, author, content, min, meta = {}) => ({ id, role, author, kind: "chat", content, meta, created_at: ago(min) });

export const messages = {
  c0: [
    msg("1", "user", "lin", "员工之间要能互相沟通，审批卡片要能在网页上点。另外 Codex 员工也接上。", 75),
    msg("2", "leader", "统筹", "这是两件独立的事，我开了两个任务分别去做，有结论会回到这里告诉你。", 74, { opens_thread: 12 }),
    msg("3", "system", "platform", "已开任务 #13", 74, { opens_thread: 13 }),
    msg("4", "user", "lin", "项目菜单那个做完了吗？", 6),
    msg("5", "leader", "统筹", "#11「项目菜单」做完了：置顶、重命名、归档、删除都好了，测试通过。PR #41 在右侧“等你处理”里，点开就能验收。", 5),
    { ...msg("6", "system", "统筹", "会话已恢复", 4, { employee: "统筹" }), kind: "resumed" },
    msg("7", "leader", "统筹", "现在开始改，改完照样走审查和设备验证。下面这个要你定一下：", 3.5),
  ],
  t12: [
    msg("a1", "user", "lin", "审批卡片要能在网页上直接点，员工之间也要能互相发消息。", 70),
    msg("a2", "leader", "lead-12", "收到。拆成 5 步、13 个小任务：\n\n1. **后端通信**：信箱、提问、计划（dev-1）\n2. **审批走 permission-prompt-tool**（dev-1）\n3. **网页卡片**：提问 / 审批卡片、侧栏小圆点（dev-2）\n4. **联调测试**：PG 往返、超时不中断（qa-1）\n\n实现约定写在 `docs/agent-comms.md`，有结论我会在这里汇报。", 62),
    msg("a3", "employee", "dev-1 → 组长", "审批工具的返回格式按 permission-prompt-tool 要求做好了，请审查。", 24),
    msg("a4", "user", "lin", "卡片的按钮太挤了，照这个改，红框那块不要", 20, { attachments: [{ id: "img_seed", name: "截图.png", content_type: "image/svg+xml", size: 0 }] }),
    msg("a42", "user", "lin", "需求和日志都在附件里，上周那份导出也附上了", 20, {
      attachments: [
        { id: "img_spec", name: "需求说明.pdf", content_type: "application/pdf", size: 18_874_368 },
        { id: "img_data", name: "日志与数据.zip", content_type: "application/zip", size: 157_286_400 },
        { id: "img_old", name: "上周的导出.csv", content_type: "text/csv", size: 2_411_724, expired: true },
      ],
    }),
    { ...msg("a45", "system", "lead-12", "[x] 后端通信\n[~] 网页卡片\n[ ] 联调测试", 19, { employee: "lead-12", todos: [
      { content: "后端通信：信箱、提问、计划", status: "completed", active_form: "做后端通信" },
      { content: "审批走 permission-prompt-tool", status: "completed", active_form: "改审批" },
      { content: "网页卡片：提问 / 审批卡片", status: "in_progress", active_form: "正在做网页卡片（dev-2）" },
      { content: "联调测试：PG 往返、超时不中断", status: "pending", active_form: "联调测试" },
    ] }), kind: "todos" },
    { ...msg("a46", "system", "dev-2", "## 卡片改版计划\n\n1. 按钮改成一行三个，去掉红框里的说明\n2. 提问卡片用字母标出选项，推荐项加标签\n3. 回答后收起，只留选中的那一项\n\n> 不动审批的接口，只改 `cards.tsx`。", 15, { employee: "dev-2" }), kind: "plan" },
    { ...msg("a47", "system", "dev-2", "dev-2 发布了交付物：审批卡片样式", 12, { employee: "dev-2", deliverable: { id: "d1", kind: "design", title: "审批卡片样式", url: "", hosted: true, entry: "index.html", version: 3 } }), kind: "artifact" },
    { ...msg("a48", "system", "dev-2", "dev-2 上传了截图：卡片改版后", 10, { employee: "dev-2", title: "卡片改版后", attachments: [{ id: "img_seed", name: "卡片改版后.png", content_type: "image/svg+xml", size: 0 }] }), kind: "image" },
    msg("a5", "leader", "lead-12", "已改，按钮换成一行三个，红框那块去掉了。目前进度：\n\n| 步骤 | 状态 |\n| --- | --- |\n| 后端通信 | 已合并 |\n| 审批走 permission-prompt-tool | 审查中 |\n| 网页卡片 | 进行中 |\n\n- `pnpm test` 全部通过\n- dev-2 想加一个依赖做长列表虚拟滚动，我拿不准，**需要你定一下**（下面的卡片）。", 8),
  ],
  t13: [], t11: [], t10: [], t9: [],
};

const task = (id, thread_no, main, role, who, status, instruction, extra = {}) => ({
  id, thread_no, main_task_id: main, assignee: "", role, claimed_by: who, kind: role === "测试" ? "test" : "dev", instruction, status, depends_on: [],
  parent: "", priority: 0, attempt: 1, summary: "", branch: "", head_sha: "", created_at: ago(60), claimed_at: null, finished_at: null, ...extra,
});

export const tasks = {
  t12: [
    task("t1", 12, "m122", "开发", "dev-1", "done", "Comms：信箱、提问、计划"),
    task("t2", 12, "m123", "开发", "dev-2", "done", "侧栏待处理小圆点"),
    task("t6", 12, "m123", "开发", "dev-2", "running", "提问 / 审批卡片"),
    task("t8", 12, "m123", "开发", "", "pending", "计划与子任务展示"),
    task("t5", 12, "m122", "开发", "dev-1", "review", "审批走 permission-prompt-tool"),
    task("t7", 12, "m122", "测试", "qa-1", "running", "PG 往返测试"),
    task("t9", 12, "m124", "测试", "", "pending", "审批超过 5 分钟不中断", { depends_on: ["t6"] }),
    ...[3, 4, 10, 11, 12].map((n) => task(`t${n}`, 12, "m122", "开发", "dev-1", "done", `后端小任务 ${n}`)),
  ],
};

export const activity = {
  t12: [
    { employee: "qa-1", text: "在等「后端通信」完成，暂时领了 PG 往返测试", at: ago(30) },
    { employee: "lead-12", text: "把「审批走 permission-prompt-tool」移到待审查", at: ago(20) },
    { employee: "dev-1 → dev-2", text: "接口字段 detail.tool_name 已定，按这个渲染", at: ago(12) },
    { employee: "dev-2", text: "领取了「提问 / 审批卡片」", at: ago(6) },
  ],
};

export const mergeQueue = {
  t12: [
    { id: "mq1", thread_no: 12, task_id: "t1", employee: "dev-1", head_branch: "thread/12/dev-1", status: "merged", attempts: 1, error: "", created_at: ago(40), updated_at: ago(35) },
    { id: "mq2", thread_no: 12, task_id: "t5", employee: "dev-2", head_branch: "thread/12/dev-2", status: "ci_running", attempts: 1, error: "", created_at: ago(10), updated_at: ago(2) },
  ],
};

export const checks = { t12: [{ name: "verify", status: "completed", conclusion: "success", url: "", summary: "" }, { name: "integration", status: "in_progress", conclusion: null, url: "", summary: "" }] };

const memoryFile = (name, description, content, updated_by, min) => ({ name, description, content, updated_by, created_at: ago(min + 600), updated_at: ago(min) });

/** Shared files by project (api.md §3.5.1); data is base64 so structuredClone keeps it. */
const shared = (path, text, uploaded_by, thread, min) => ({
  path, data: Buffer.from(text).toString("base64"), uploaded_by, ...(thread ? { uploaded_by_thread_no: thread } : {}), created_at: ago(min), updated_at: ago(min),
});
export const sharedFiles = {
  p1: [
    shared("data/sample-orders.csv", "id,amount\n1,19.9\n2,5\n", "dev-2", 12, 95),
    shared("exports/2026-11/report.json", '{"threads":12,"merged":9}\n', "lead-12", 12, 30),
    shared("notes/部署检查清单.md", "# 部署检查清单\n- 备份\n- 迁移\n", "coordinator", null, 600),
  ],
};

export const memory = [
  memoryFile("MEMORY.md", "", "# 项目记忆\n- 用户喜欢小 PR，提交信息用中文。\n- 部署走滚动发布，不停渠道。\n- [testing.md](testing.md) — 怎么跑测试、常见失败\n- [github.md](github.md) — GitHub App 授权与令牌\n- [thread-summaries.md](thread-summaries.md) — 已结束任务的总结（最近 30 个）\n", "coordinator", 600),
  memoryFile("github.md", "GitHub App 授权与令牌", "# GitHub\n- 用 App 安装授权，令牌每次运行现取，不落盘。\n", "lead-1 · #9", 500),
  memoryFile("testing.md", "怎么跑测试、常见失败", "# 测试\n- 后端测试在 dev 容器里跑。\n- 改完前端要跑 tsc 和 vite build，构建产物不提交。\n", "lead-1 · #10", 1000),
  memoryFile("thread-summaries.md", "已结束任务的总结（最近 30 个）", "## #12 审批卡片\n员工工具走 /mcp；审批用 permission-prompt-tool，等待期间每 30 秒发心跳。\n", "platform", 2000),
];

const deliverable = (id, kind, title, thread_no, min, summary, extra = {}) => ({
  id, project_id: "p1", thread_no, kind, title, url: "about:blank", detail: { summary, ...extra }, published_by: "dev-2", created_at: ago(min), updated_at: ago(min),
});

export const deliverables = [
  deliverable("d1", "design", "审批卡片样式", 12, 12, "审批与提问卡片", { version: 3, author: "dev-2" }),
  deliverable("d3", "doc", "员工通信实现约定", 12, 60, "docs/agent-comms.md"),
  deliverable("d4", "design", "新建项目下拉框", 10, 120, "仓库与基准分支"),
  deliverable("d5", "data", "审批耗时统计", 12, 60 * 20, "平均等待 4 分钟"),
  hosted("d8", "doc", "e2e 验收报告.html", 60 * 31, 381_800, "user", "report.html"),
  hosted("d9", "doc", "架构说明.md", 60 * 33, 24_100, "designer-1"),
  hosted("d10", "design", "落地页改版", 2, 208_600, "designer-1", "index.html", 14, 2),
  // History: an image published before images stopped being deliverables. The console hides it.
  hosted("d11", "design", "部署后的控制台截图.png", 52, 48_200, "dev-1", "console.png", 15),
];

function hosted(id, kind, title, min, size, by, entry = title, thread_no = by === "user" ? null : 12, version = 1) {
  return { id, project_id: "p1", thread_no, kind, title, url: "", detail: { hosted: true, entry, size, version, files: 1, by, render: entry.endsWith(".md") ? "markdown" : entry.endsWith(".html") ? "html" : "image" }, published_by: by, created_at: ago(min), updated_at: ago(min) };
}

export const schedules = [
  { id: "sc1", project_id: "p1", name: "每日进展", cron: "0 9 * * *", timezone: "Asia/Shanghai", message: "汇总昨天各任务的进展，有卡住的告诉我。", enabled: true, next_run_at: ago(-600), last_run_at: ago(840), last_error: "", created_at: ago(60 * 24 * 3), updated_at: ago(840) },
  { id: "sc2", project_id: "p1", name: "周一清理", cron: "0 10 * * 1", timezone: "Asia/Shanghai", message: "列出超过一周没动的任务，建议归档哪些。", enabled: false, next_run_at: null, last_run_at: null, last_error: "", created_at: ago(60 * 24 * 2), updated_at: ago(60) },
];

const tok = (input, output) => ({ input, output, cache_read: input * 3, cache_write: Math.round(input / 4) });
export const usage = {
  days: 7, cost_usd_est: 18.42, turns: 214, tokens: tok(1_240_000, 182_000),
  by_day: [6, 5, 4, 3, 2, 1, 0].map((d, i) => ({ day: new Date(Date.now() - d * 86_400_000).toISOString().slice(0, 10), cost_usd: [1.2, 2.8, 0, 3.4, 4.1, 2.2, 4.72][i], tokens: tok(100_000, 15_000) })),
  by_thread: [
    { thread_no: 12, title: "员工通信与审批", cost_usd: 9.8, tokens: tok(640_000, 96_000) },
    { thread_no: 13, title: "Codex 员工接入", cost_usd: 5.1, tokens: tok(380_000, 52_000) },
    { thread_no: null, title: "", cost_usd: 3.52, tokens: tok(220_000, 34_000) },
  ],
  by_employee: [
    { employee: "dev-2", thread_no: 12, cost_usd: 5.2, tokens: tok(330_000, 51_000) },
    { employee: "lead-12", thread_no: 12, cost_usd: 3.1, tokens: tok(210_000, 30_000) },
    { employee: "coordinator", thread_no: null, cost_usd: 3.52, tokens: tok(220_000, 34_000) },
    { employee: "dev-1", thread_no: 13, cost_usd: 2.9, tokens: tok(190_000, 26_000) },
  ],
};

const later = (min) => new Date(now + min * 60_000).toISOString();
const usageOf = (auth, windows, extra = {}) => ({ auth, status: "ok", windows, fetched_at: ago(3), received_at: ago(3), ...extra });
// Four quota states: subscription with windows (studio-2), fetch failed (studio-1 claude), API Key (ci-box), not logged in / still fetching (laptop).
// clis (node.runtimes, #42): what each daemon with runtime_status last reported; old-box is an old daemon (clis empty, no 重新检测).
const cli = (runtime, auth, version, min, extra = {}) => ({ runtime, installed: !!version, ...(version ? { version, path: `/usr/local/bin/${runtime}` } : {}), auth, expired: false, checked_at: ago(min), updated_at: ago(min + 30), ready: !!version && auth !== "none" && auth !== "unknown", ...extra });
export const nodes = [
  { id: "n1", name: "studio-1", online: true, runtime_status: true, clis: [cli("claude", "subscription", "2.1.322", 2), cli("codex", "none", "", 2)], usage_supported: true, since: ago(120), last_seen_at: ago(0), version: "2.0.3", protocol: 2, isolation: "agent_user", runtimes: { claude: { sdk: "0.3.325", cli: "2.1.322", auth: "subscription" }, codex: {} }, usage: { claude: { auth: "subscription", status: "error", windows: [], error: "读取 ~/.claude/.credentials.json 失败：令牌已过期，请在节点上重新运行 claude login", fetched_at: ago(12), received_at: ago(1) } }, capacity: { max_active_sessions: 4 }, active_sessions: 2, parked_sessions: 1, queued: 0, isolated: true, labels: [], max_active_sessions: 4, park_after_s: null, created_at: ago(9000) },
  { id: "n2", name: "studio-2", online: true, runtime_status: true, clis: [cli("claude", "subscription", "2.1.322", 1), cli("codex", "chatgpt", "0.169.0", 1), cli("antigravity", "subscription", "1.5.14", 1, { path: "/usr/local/bin/agy" })], usage_supported: true, since: ago(120), last_seen_at: ago(0), version: "2.0.3", protocol: 2, isolation: "sandbox", runtimes: { claude: { cli: "2.1.322", auth: "subscription" }, codex: { cli: "0.169.0", auth: "chatgpt" }, antigravity: { cli: "1.5.14", auth: "oauth" } },
    usage: {
      claude: usageOf("subscription", [{ key: "five_hour", used_percent: 42, window_minutes: 300, resets_at: later(130) }, { key: "weekly", used_percent: 83.4, window_minutes: 10080, resets_at: later(60 * 24 * 3 + 200) }, { key: "weekly_model", label: "Fable", used_percent: 61, window_minutes: 10080, resets_at: later(60 * 24 * 3 + 200) }], { plan: "Max 20x" }),
      codex: usageOf("chatgpt", [{ key: "primary", used_percent: 96, window_minutes: 300, resets_at: later(25) }, { key: "secondary", used_percent: 37, window_minutes: 10080, resets_at: later(60 * 24 * 5) }], { plan: "Pro" }),
    },
    capacity: { max_active_sessions: 4 }, active_sessions: 2, parked_sessions: 0, queued: 0, isolated: true, labels: ["big-disk"], max_active_sessions: 4, park_after_s: null, created_at: ago(9000) },
  { id: "n3", name: "ci-box", online: true, runtime_status: true, clis: [cli("claude", "api_key", "2.1.325", 4), cli("codex", "chatgpt", "0.169.0", 4, { expired: true, ready: false, error: "~/.codex/auth.json 里的令牌已过期，请在节点上重新运行 codex login" }), cli("antigravity", "unknown", "", 4, { error: "agy not found" })], usage_supported: true, since: ago(300), last_seen_at: ago(0), version: "2.0.3", protocol: 2, isolation: "sandbox", runtimes: { claude: { cli: "2.1.325", auth: "api_key" }, codex: { cli: "0.169.0", auth: "api_key" }, antigravity: { cli: "", auth: "none", installed: false } }, usage: { claude: { auth: "api_key", status: "unsupported", windows: [], fetched_at: ago(2), received_at: ago(2) }, codex: { auth: "api_key", status: "unsupported", windows: [], fetched_at: ago(2), received_at: ago(2) } }, capacity: { max_active_sessions: 2 }, active_sessions: 0, parked_sessions: 0, queued: 0, isolated: true, labels: [], max_active_sessions: 2, park_after_s: null, created_at: ago(5000) },
  { id: "n4", name: "laptop", online: true, runtime_status: true, clis: [cli("claude", "none", "2.1.325", 0), cli("codex", "chatgpt", "0.169.0", 0), cli("antigravity", "none", "1.5.14", 0, { path: "/usr/local/bin/agy" })], usage_supported: true, since: ago(8), last_seen_at: ago(0), version: "2.0.3", protocol: 2, isolation: "none", runtimes: { claude: { cli: "2.1.325", auth: "none" }, codex: { cli: "0.169.0", auth: "chatgpt" }, antigravity: { cli: "1.5.14", auth: "none" } }, usage: null, capacity: { max_active_sessions: 1 }, active_sessions: 0, parked_sessions: 0, queued: 0, isolated: false, labels: [], max_active_sessions: 1, park_after_s: null, created_at: ago(100) },
  { id: "n6", name: "backup-1", online: false, runtime_status: false, clis: [], usage_supported: false, since: null, last_seen_at: ago(180), version: "2.0.2", protocol: 2, isolation: "sandbox", runtimes: {}, usage: null, capacity: { max_active_sessions: 4 }, active_sessions: 0, parked_sessions: 0, queued: 0, isolated: true, labels: [], max_active_sessions: 4, park_after_s: null, created_at: ago(9000) },
  // Old daemon (no "usage" feature): subscription login but never any quota, and no "loading" hint.
  { id: "n5", name: "old-box", online: true, runtime_status: false, clis: [], usage_supported: false, since: ago(40), last_seen_at: ago(0), version: "2.0.1", protocol: 2, isolation: "none", runtimes: { claude: { cli: "2.1.300", auth: "subscription" }, codex: { cli: "0.160.0", auth: "chatgpt" } }, usage: null, capacity: { max_active_sessions: 1 }, active_sessions: 0, parked_sessions: 0, queued: 0, isolated: false, labels: [], max_active_sessions: 1, park_after_s: null, created_at: ago(60) },
];

export const nodeSessions = {
  n1: [
    { session_id: "s1", employee: "统筹 · 小队指挥台", project: "小队指挥台", thread_no: null, state: "active", runtime: "claude", last_active_at: ago(1) },
    { session_id: "s2", employee: "lead-12", project: "员工通信与审批 · 只读", thread_no: 12, state: "active", runtime: "claude", last_active_at: ago(0) },
  ],
  n2: [
    { session_id: "s3", employee: "dev-2", project: "提问 / 审批卡片", thread_no: 12, state: "active", runtime: "claude", last_active_at: ago(0) },
    { session_id: "s4", employee: "qa-1", project: "PG 往返测试", thread_no: 12, state: "active", runtime: "codex", last_active_at: ago(0) },
  ],
};

const role = (id, tier, roleKey, title, runtime, node_ids, description, lk, extra = {}) => ({
  id, tier, role: roleKey, title, runtime, node_ids, description, instructions: "", model: "", effort: "", permission_mode: "bypass",
  can_delegate: false, read_only: null, allowed_tools: [], disallowed_tools: [], sandbox: "", max_turns: null, task_kinds: [], skills: [], plugins: [], look: lk, sort: 0, compact_at_tokens: null, compact_focus: "", ...extra,
});

export const roles = [
  role("r0", "coordinator", "coordinator", "项目统筹", "claude", ["n1", "n2"], "和你对话，判断要做什么，开任务、跟进状态、向你汇报。", look("#7A4FD1", "hoodie", "headset", "#3B2A20"), {
    model: "claude-fable-5-2",
    runtimes: ["claude", "codex"],
    agents: [
      { id: "claude", runtime: "claude", model: "claude-fable-5-2", node_ids: ["n1"], enabled: true },
      { id: "codex", runtime: "codex", model: "", node_ids: ["n2"], enabled: true },
    ],
    platform_only: true,
  }),
  role("r1", "lead", "lead", "组长", "claude", ["n1", "n2"], "列步骤、拆小任务、审查成员提交并合并，完成后向统筹交总结。", look("#C8622A", "suit", "none", "#3B2A20"), {
    model: "claude-opus-5-6",
    runtimes: ["claude", "codex", "antigravity"],
    models: { codex: "gpt-5.5-codex", antigravity: "gemini-4-neon-high" },
    agents: [
      { id: "claude", runtime: "claude", model: "claude-opus-5-6", node_ids: ["n1"], enabled: true },
      { id: "codex", runtime: "codex", model: "gpt-5.5-codex", node_ids: ["n2"], enabled: true },
      { id: "antigravity", runtime: "antigravity", model: "gemini-4-neon-high", node_ids: ["n2"], enabled: true },
    ],
    read_only: true,
    compact_at_tokens: 800000,
  }),
  role("r2", "member", "dev", "开发", "claude", ["n1", "n2"], "领开发类小任务，在自己的 worktree 里改代码、跑测试、提交。", look("#4C7BD0", "tee", "none", "#8A5A36"), { model: "claude-sonnet-5-5", runtimes: ["claude", "codex", "antigravity"], models: { codex: "gpt-5.5-codex", antigravity: "gemini-4-neon-high" }, sort: 1, task_kinds: ["dev"], skills: ["docs"], plugins: ["release-notes@2", "pr-review"], compact_at_tokens: 256000 }),
  role("r3", "member", "qa", "测试", "codex", ["n2"], "领测试类小任务：补用例、跑全量测试、复现问题并报告。", look("#3F8F6B", "coat", "glasses", "#6B4A2E"), { sort: 2, permission_mode: "ask", sandbox: "workspace-write", task_kinds: ["test"], plugins: ["playwright-kit"] }),
  role("r4", "member", "review", "审查", "claude", ["n1"], "审查合并前的改动，指出问题，不改代码。", look("#4A4843", "suit", "glasses", "#1F1E1C"), { sort: 3, read_only: true, model: "opus" }),
  role("r5", "member", "research", "调研", "antigravity", ["n4"], "查资料、读代码，写调研结论。", look("#2F6FB0", "coat", "none", "#3B2A20"), { sort: 4, model: "gemini-4-neon-high" }),
];

// GET/PUT /api/roles → defaults (the team's compaction threshold) and context_windows (observed, by model; #157).
export const roleDefaults = { compact_at_tokens: 500000 };
export const contextWindows = { "claude-opus-5-6": 1000000, "claude-sonnet-5-6": 1000000, "claude-opus-5-5": 1000000, "claude-fable-5-2": 1000000, "claude-sonnet-5-5": 200000, "gpt-5.5-codex": 400000, "gemini-4-neon-high": 1000000 };

// GET /api/roles/presets (roles.Presets): 从预设添加.
// What each runtime supports (server runtimes.Info, #96): GET/PUT /api/roles → runtimes.
export const runtimeCaps = [
  { id: "claude", title: "Claude", builtin_tools: "full", native_skills: true, tool_names: ["Read", "Glob", "Grep", "Edit", "Write", "NotebookEdit", "Bash", "WebFetch", "WebSearch", "Agent", "Skill", "TodoWrite", "AskUserQuestion", "EnterPlanMode", "ExitPlanMode", "ToolSearch", "LSP", "Monitor", "TaskCreate", "TaskGet", "TaskList", "TaskUpdate", "TaskStop", "CronCreate", "CronDelete", "CronList", "ScheduleWakeup", "EnterWorktree", "ExitWorktree", "ListMcpResourcesTool", "ReadMcpResourceTool"] },
  { id: "codex", title: "Codex", builtin_tools: "features", native_skills: true, tool_names: ["shell_tool", "unified_exec", "view_image", "web_search", "agents", "update_plan", "image_generation", "js_repl"] },
  { id: "antigravity", title: "Antigravity", builtin_tools: "none", native_skills: true, tool_names: [] },
];

export const rolePresets = [
  role("", "member", "designer", "设计师", "claude", [], "做 HTML 原型、界面稿、示意图和设计文档，发布成交付物", look("#4C7BD0", "tee", "glasses"), { task_kinds: ["design", "doc"], skills: ["design", "docs"], read_only: false }),
  role("", "member", "reviewer", "审查员", "claude", [], "审查每个开发任务的改动，不改被审代码", look("#4C7BD0", "tee", "headset")),
  role("", "member", "helper", "助手", "claude", [], "做简单、机械的杂活：跑命令收集信息、批量改文案或配置、格式化、更新文档", look("#4C7BD0", "tee", "cap"), { read_only: false }),
];

export const connections = [
  { id: "g1", name: "acme", provider: "github", login: "acme", kind: "app", installation_id: 1234, created_at: ago(60 * 24 * 1), permissions: { contents: "write", pull_requests: "write" }, needs_permission_approval: false, installation_settings_url: "https://github.com/settings/installations/1234" },
];

const repo = (full_name, default_branch, priv, used, min) => ({ full_name, private: priv, default_branch, description: "", html_url: `https://github.com/${full_name}`, pushed_at: ago(min), used_by_projects: used });
export const repos = [
  repo("acme/crew-console", "main", true, [{ id: "p1", name: "小队指挥台" }], 5),
  repo("acme/pocket-ledger", "develop", true, [{ id: "p2", name: "口袋记账" }], 50),
  repo("acme/weather-cards", "main", true, [{ id: "p3", name: "天气卡片" }], 90),
  repo("acme/docs-site", "main", false, [], 300),
  ...Array.from({ length: 33 }, (_, i) => repo(`acme/repo-${i + 1}`, "main", i % 3 === 0, [], 1000 + i * 60)),
];

export const adminUsers = [
  { ...me, email: "admin@example.com", nodes: 2, running_tasks: 0, last_login_at: ago(5), max_running_threads: null },
  { id: "u2", email: "dev@example.com", display_name: "小周", role: "user", active: true, max_nodes: null, must_change_password: false, created_at: ago(60 * 24), nodes: 1, running_tasks: 0, last_login_at: ago(600), max_running_threads: null },
  { id: "u3", email: "old@example.com", display_name: "", role: "user", active: false, max_nodes: null, must_change_password: false, created_at: ago(60 * 24 * 5), nodes: 0, running_tasks: 0, last_login_at: null, max_running_threads: null },
];

export const adminSettings = { registration_open: true, default_max_nodes: 5, max_running_threads: 4, delivery_default: delivery, office_default: "default" };

export const skills = [
  { id: "", name: "design", description: "单文件 HTML 原型、界面稿和 SVG 示意图，做完用 publish_file 发布。", builtin: true, size: 4200 },
  { id: "", name: "docs", description: "设计文档和说明文档的写法：结构、术语、图示。", builtin: true, size: 3100 },
  { id: "sk_brand", name: "brand-voice", description: "公司对外文案的语气和用词规范。", builtin: true, size: 2400 },
  { id: "sk_1", name: "pitch", description: "路演材料的结构和讲法。", builtin: false, size: 1800 },
];

const contents = (skills, commands, agents, hooks, mcp) => ({ skills, commands, agents, hooks, mcp_servers: mcp });
const pversion = (version, manifest_version, description, c, min, size = 18_400) => ({ version, manifest_version, description, size, sha256: "0".repeat(64), contents: c, created_at: ago(min) });
export const plugins = [
  { id: "pl_1", name: "release-notes", builtin: false, enabled: true, latest: 3, versions: [
    pversion(3, "1.2.0", "从合并的 PR 生成发布说明和变更日志。", contents(["changelog"], ["release-notes"], ["notes-writer"], false, []), 90),
    pversion(2, "1.1.0", "从合并的 PR 生成发布说明。", contents(["changelog"], ["release-notes"], [], false, []), 60 * 24 * 2),
    pversion(1, "1.0.0", "", contents(["changelog"], [], [], false, []), 60 * 24 * 6),
  ] },
  { id: "pl_2", name: "sql-helper", builtin: false, enabled: false, latest: 1, versions: [
    pversion(1, "0.3.0", "只读查询测试库，给出执行计划。", contents([], ["explain"], [], false, ["pg"]), 60 * 24 * 3, 6_200),
  ] },
  { id: "pl_3", name: "pr-review", builtin: true, enabled: true, latest: 2, versions: [
    pversion(2, "2.0.1", "按公司规范审查改动：安全、测试覆盖、命名。", contents(["review-checklist"], ["review"], ["security-reviewer", "test-reviewer"], true, []), 60 * 5),
    pversion(1, "2.0.0", "", contents(["review-checklist"], ["review"], ["security-reviewer"], true, []), 60 * 24 * 9),
  ] },
  { id: "pl_4", name: "playwright-kit", builtin: true, enabled: true, latest: 1, versions: [
    pversion(1, "1.56.0", "浏览器端到端测试：录制、断言和截图。", contents(["e2e"], ["screenshot"], [], false, ["playwright"]), 60 * 24, 42_000),
  ] },
];

export const adminPlugins = [
  plugins[2],
  plugins[3],
  { id: "pl_5", name: "legacy-deploy", builtin: true, enabled: false, latest: 4, versions: [
    pversion(4, "0.9.4", "旧的部署脚本封装，已被 CI 取代。", contents([], ["deploy"], [], true, []), 60 * 24 * 30, 9_800),
  ] },
];

// ── Sessions (多仓库会话, #53; sessions.md): three sessions, one per CLI, each a project of kind
// session with its thread 1. session-controls, session-options and the context breakdown
// (api.md) come from the templates below; server.mjs keeps the live state.
const sessionProject = (id, name, status, min) =>
  project(id, name, { kind: "session", title_source: "generated", session_status: status, repo: "acme/crew-console", git_connection_id: "g1", repos: [{ repo: "acme/crew-console", git_connection_id: "g1" }], updated_at: ago(min) });
projects.push(
  sessionProject("s1", "修复登录后的跳转", "finished", 2),
  sessionProject("s2", "补齐 Codex 回归用例", "working", 25),
  sessionProject("s3", "整理 README", "resolved", 120),
  // A session without repositories: a local folder on studio-1 (pinned there).
  { ...sessionProject("s4", "整理周会纪要", "finished", 8), repo: null, git_connection_id: null, repos: [] },
);
const soloEmp = (id, name, runtime, nodeRef, state = "idle", bubble = "") => emp(id, name, "lead", "dev", "开发", runtime, nodeRef, look("#4C7BD0", "tee", "none"), st(state, bubble));
const solo = (pid, title, status, runtime, empl, session) => ({
  ...thread(1, title, status, { members: [empl], opened_by: "user", dispatch: { opened_by: "user", at: ago(30), source: null } }),
  id: `t${pid}`, project_id: pid, branch: `session/${pid}`, solo: true,
  session: { node_id: "n1", runtime, state: "active", cwd: `/srv/agent/projects/${pid}/threads/1/lead`, context_used: null, context_max: null, ...session },
});
export const sessionThreads = [
  solo("s1", "修复登录后的跳转", "running", "claude", soloEmp("es1", "dev-1", "claude", RC), { context_used: 77000, context_max: 1000000 }),
  solo("s2", "补齐 Codex 回归用例", "running", "codex", soloEmp("es2", "qa-1", "codex", CVP, "running", "跑 go test ./internal/approvals/..."), { node_id: "n2", context_used: 41000, context_max: 272000 }),
  solo("s3", "整理 README", "done", "antigravity", soloEmp("es3", "rev-1", "antigravity", RC), { state: "parked" }),
  { ...solo("s4", "整理周会纪要", "running", "claude", soloEmp("es4", "dev-2", "claude", RC), { cwd: "/srv/agent/projects/s4/threads/1/lead", context_used: 23000, context_max: 1000000 }), branch: "", repos: [] },
];
Object.assign(messages, {
  ts1: [msg("s1a", "user", "lin", "登录后应该回到原来的页面，现在总是跳到首页。", 30), msg("s1b", "leader", "dev-1", "找到了：`/login` 没带 `redirect` 参数。我改成登录前记下原地址，登录后跳回去，再补一个测试。", 28)],
  ts2: [msg("s2a", "user", "lin", "把 approvals 包的回归用例补齐。", 26), msg("s2b", "leader", "qa-1", "好，先跑一遍现有用例看哪些分支没覆盖。", 25)],
  ts4: [msg("s4a", "user", "lin", "把这几次周会的纪要整理成一份 Markdown，放在文件夹里。", 12), msg("s4b", "leader", "dev-2", "整理好了：`周会纪要-11月.md` 在工作目录里，按议题分了五节，待办单独列在最后。", 8)],
  ts3: [msg("s3a", "user", "lin", "README 的安装步骤过时了，整理一下。", 130), msg("s3b", "leader", "rev-1", "改好了：安装、登录、开会话三段，PR 已开。", 121)],
});

const modeOpt = (id, label, hint, applies = "now") => ({ id, label, hint, applies });
const HINT = {
  auto: "模型自动判断哪些操作可以直接做，有风险的才拦下",
  default: "需要权限的操作逐条请你确认，不会超时",
  acceptEdits: "文件编辑直接通过，其他需要权限的操作请你确认",
  plan: "只读代码、给出计划，不改文件",
  bypassPermissions: "所有操作直接执行，不再确认",
};
const CLAUDE_EFFORTS = ["low", "medium", "high", "xhigh", "max"];
/** Per runtime: every mode it has (the server filters by model and role), its models and the session's starting values. */
export const sessionRuntimes = {
  claude: {
    modes: [modeOpt("auto", "自动", HINT.auto), modeOpt("default", "手动", HINT.default), modeOpt("acceptEdits", "接受编辑", HINT.acceptEdits), modeOpt("plan", "计划", HINT.plan), modeOpt("bypassPermissions", "跳过权限确认", HINT.bypassPermissions)],
    models: [
      { id: "claude-opus-5-6", name: "Opus 5.6", description: "复杂任务", efforts: CLAUDE_EFFORTS, supports_auto: true, default: true },
      { id: "claude-opus-5-5", name: "Opus 5.5", efforts: CLAUDE_EFFORTS, supports_auto: true },
      { id: "claude-fable-5-2", name: "Fable 5.2", efforts: CLAUDE_EFFORTS, supports_auto: true },
      { id: "claude-sonnet-5-6", name: "Sonnet 5.6", efforts: CLAUDE_EFFORTS, supports_auto: true },
      { id: "claude-sonnet-5-5", name: "Sonnet 5.5", description: "日常任务", efforts: CLAUDE_EFFORTS, supports_auto: true },
      { id: "claude-haiku-4-5-20251001", name: "Haiku 4.5", description: "最快", efforts: [], supports_auto: false },
    ],
  },
  codex: {
    modes: [modeOpt("auto", "自动", "Codex 的审核子代理判断哪些请求可以放行", "next_turn"), modeOpt("default", "手动", HINT.default, "next_turn"), modeOpt("bypassPermissions", "跳过权限确认", HINT.bypassPermissions, "next_turn")],
    models: [
      { id: "gpt-5.5-codex", name: "GPT-5.5 Codex", efforts: ["low", "medium", "high", "xhigh"], default_effort: "medium", supports_auto: false, default: true },
      { id: "gpt-5.5-mini", name: "GPT-5.5 mini", efforts: ["low", "medium", "high"], default_effort: "medium", supports_auto: false },
    ],
  },
  antigravity: {
    modes: [modeOpt("default", "手动", HINT.default, "next_turn"), modeOpt("bypassPermissions", "跳过权限确认", HINT.bypassPermissions, "next_turn")],
    models: [
      { id: "gemini-4-neon-high", name: "Gemini 4 Neon (high)", efforts: [], supports_auto: false, default: true },
      { id: "gemini-4-neon-xhigh", name: "Gemini 4 Neon (xhigh)", efforts: [], supports_auto: false },
    ],
  },
};
/** What each session runs (thread id → picks); the menus come from sessionRuntimes. */
export const sessionPicks = {
  ts1: { permission_mode: "auto", model: "claude-opus-5-5", effort: "high" },
  ts2: { permission_mode: "bypassPermissions", model: "gpt-5.5-codex", effort: "medium" },
  ts3: { permission_mode: "bypassPermissions", model: "gemini-4-neon-high", effort: "" },
  ts4: { permission_mode: "auto", model: "claude-opus-5-5", effort: "" },
};

/** GET /api/conversations/{cid}/context/detail of a Claude session (protocol.md §4.10). */
export const contextDetail = {
  supported: true, runtime: "claude", session_id: "as_s1", state: "active", can_refresh: true, detail: "summary", updated_at: ago(3),
  model: "claude-opus-5-5", total_tokens: 77000, max_tokens: 1000000, raw_max_tokens: 1000000, auto_compact: true, auto_compact_threshold: 967000,
  categories: [
    { id: "system_prompt", name: "System prompt", tokens: 3200, kind: "used" },
    { id: "system_tools", name: "System tools", tokens: 16800, kind: "used" },
    { id: "mcp_tools", name: "MCP tools", tokens: 9600, kind: "used" },
    { id: "mcp_instructions", name: "MCP server instructions", tokens: 1100, kind: "used" },
    { id: "memory_files", name: "Memory files", tokens: 2400, kind: "used" },
    { id: "skills", name: "Skills", tokens: 1900, kind: "used" },
    { id: "messages", name: "Messages", tokens: 42000, kind: "used" },
    { id: "autocompact_buffer", name: "Autocompact buffer", tokens: 33000, kind: "buffer" },
    { id: "free_space", name: "Free space", tokens: 890000, kind: "free" },
    { id: "mcp_tools_deferred", name: "MCP tools (deferred)", tokens: 12400, kind: "deferred" },
    { id: "system_tools_deferred", name: "System tools (deferred)", tokens: 8700, kind: "deferred" },
  ],
  mcp_tools: [
    { name: "mcp__platform__publish_file", server: "platform", tokens: 1380, loaded: true },
    { name: "mcp__platform__ask_user", server: "platform", tokens: 1240, loaded: true },
    { name: "mcp__platform__set_status", server: "platform", tokens: 410, loaded: true },
    { name: "mcp__plugin_github_github__create_pull_request", server: "plugin_github_github", tokens: 1580, loaded: true },
    { name: "mcp__plugin_github_github__search_code", server: "plugin_github_github", tokens: 1000, loaded: false },
  ],
  mcp_servers: [{ server: "platform", tokens: 1100 }],
  memory_files: [{ path: "/srv/agent/projects/s1/threads/1/lead/CLAUDE.md", type: "Project", tokens: 2400 }],
  skills: [{ name: "docs", source: "plugin", tokens: 1900 }],
};

// ── Agent Runs (subagents + Office v2) ──────────────────────────────────────
const runUsage = (input, output, cost, turns = 12) => ({
  input_tokens: input,
  output_tokens: output,
  cache_read_tokens: input * 3,
  cache_write_tokens: Math.round(input * 0.25),
  cost_usd: cost,
  turns,
});

export const agentRuns = [
  {
    id: "ar_12_a1",
    thread_id: "t12",
    thread_no: 12,
    thread_title: "员工通信与审批",
    handle: "a1",
    title: "实现办公室三标签页与共用 Run 详情抽屉",
    def_kind: "role",
    def_name: "dev",
    runtime: "claude",
    model: "claude-opus-5-5",
    node_id: "n1",
    node_name: "studio-1",
    status: "running",
    queue_reason: "",
    group: "frontend",
    branch: "thread/12/agent/a1",
    merged: false,
    merge_handle: "",
    read_only: false,
    progress: "已完成像素工作间排座与抽屉 4 标签组装，正在跑 vitest 与 vue-tsc 检查",
    session_id: "ses_12_a1",
    timeout_min: 120,
    timeout_at: later(85),
    warned_at: null,
    attempts: 1,
    error_kind: "",
    created_at: ago(28),
    started_at: ago(27),
    finished_at: null,
    usage: runUsage(148_200, 19_400, 0.96, 18),
    instruction: "重写 web 的「办公室」页面：总览 / 岗位与历史 / 项目汇总三个标签，共用 Run 详情抽屉，保留轻量像素工作间并退役旧平面图引擎。",
    inputs: { files: ["web/src/pages/Office.vue", "web/src/components/app/agents/AgentOutputBody.vue", "web/src/pages/office/PixelWorkspace.vue"], context: "对齐设计交付物 v2 与后端 schema.d.ts 生成类型。" },
    output_tail: "✓ src/__tests__/officeBoard.test.ts (8 tests) 273ms\n✓ src/__tests__/subagents.test.ts (9 tests) 120ms\nRunning vue-tsc -b ...\n0 errors found.",
    result: null,
    timeline: [
      { at: ago(28), kind: "spawned", text: "组长 lead-12 派发任务（岗位 dev · claude-opus-5-5）", actor: "lead-12" },
      { at: ago(27), kind: "started", text: "在节点 studio-1 启动会话 ses_12_a1，检出分支 thread/12/agent/a1", actor: "platform" },
      { at: ago(23), kind: "tool", text: "Read web/src/pages/Office.vue", actor: "a1" },
      { at: ago(22), kind: "tool", text: "Edit web/src/pages/office/PixelWorkspace.vue", actor: "a1" },
      { at: ago(21), kind: "tool", text: "Edit web/src/components/app/agents/AgentOutputBody.vue", actor: "a1" },
      { at: ago(16), kind: "message", text: "注意：窄屏（<700px）像素工作间默认折叠成一行状态条，点击可展开。", actor: "lead-12" },
      { at: ago(11), kind: "deliverable", text: "发布交付物：审批卡片样式 (d1)", actor: "a1" },
      { at: ago(3), kind: "progress", text: "已完成像素工作间排座与抽屉 4 标签组装，正在跑 vitest 与 vue-tsc 检查", actor: "a1" },
    ],
    // The saved chat (#141): what the run detail's 对话 tab renders.
    entries: [
      { id: 1, kind: "message", role: "lead", author: "lead-12", content: "重写 web 的「办公室」页面：总览 / 岗位与历史 / 项目汇总三个标签，共用 Run 详情抽屉，保留轻量像素工作间并退役旧平面图引擎。\n\n要求：\n1. 宽屏左侧画布自适应铺满，右侧固定会话详情栏，可收起；\n2. 手机端房间整宽纵向排布，点人打开全屏详情（带返回）；\n3. 详情复用 AgentOutputBody，不要另写一套；\n4. 补 vitest，跑通 typecheck / lint / build。\n\n参考设计交付物 v2，类型以 schema.d.ts 为准。", created_at: ago(28) },
      { id: 2, kind: "thinking", role: "assistant", author: "a1", content: "先看现有 Office.vue 和 AgentOutputBody 的结构，确认抽屉能否直接复用；平面图要按容器尺寸重新排布，旧的 1180×860 固定画布需要改成 ResizeObserver 驱动。", created_at: ago(27) },
      { id: 3, kind: "tool", role: "assistant", author: "a1", content: "", tool: "Read", category: "read", summary: "web/src/pages/Office.vue", ok: true, duration_ms: 40, created_at: ago(27) },
      { id: 4, kind: "tool", role: "assistant", author: "a1", content: "", tool: "Read", category: "read", summary: "web/src/pages/office/OfficeLiveTab.vue", ok: true, duration_ms: 31, created_at: ago(27) },
      { id: 5, kind: "tool", role: "assistant", author: "a1", content: "", tool: "Read", category: "read", summary: "web/src/components/app/agents/AgentOutputBody.vue", ok: true, duration_ms: 35, created_at: ago(26) },
      { id: 6, kind: "tool", role: "assistant", author: "a1", content: "", tool: "Read", category: "read", summary: "web/src/office/floorplan.ts", ok: true, duration_ms: 28, created_at: ago(26) },
      { id: 7, kind: "message", role: "assistant", author: "a1", content: "看完了。现有抽屉 **可以直接复用**：`AgentOutputBody` 只依赖 `tid` / `handle`，放进右侧栏即可。接下来：\n\n- `planFloor(width, height)` 按容器尺寸排布房间\n- `OfficeFloor.vue` 用 `ResizeObserver` 上报尺寸\n- `Office.vue` 加「收起详情栏」按钮", created_at: ago(25) },
      { id: 8, kind: "tool", role: "assistant", author: "a1", content: "", tool: "Edit", category: "edit", summary: "web/src/office/floorplan.ts", input: "-export function planFloor(desks: number) {\n+export function planFloor(desks: number, width = 1180, height = 860) {\n+  const wide = width >= 680;", output: "The file web/src/office/floorplan.ts has been updated.", ok: true, duration_ms: 120, created_at: ago(22) },
      { id: 9, kind: "tool", role: "assistant", author: "a1", content: "", tool: "Edit", category: "edit", summary: "web/src/pages/office/OfficeFloor.vue", input: "+const ro = new ResizeObserver(([e]) => emit(\"resize\", e.contentRect));", output: "The file web/src/pages/office/OfficeFloor.vue has been updated.", ok: true, duration_ms: 95, created_at: ago(21) },
      { id: 10, kind: "message", role: "lead", author: "lead-12", content: "注意：窄屏（<700px）房间整宽纵向排布，不要横向滚动。", created_at: ago(16) },
      { id: 11, kind: "tool", role: "assistant", author: "a1", content: "", tool: "Bash", category: "shell", summary: "npx vitest run src/__tests__/officeBoard.test.ts", input: "cd web && npx vitest run src/__tests__/officeBoard.test.ts src/office", output: " ✓ src/office/__tests__/paint.test.ts (6 tests) 41ms\n ✓ src/__tests__/officeBoard.test.ts (15 tests) 304ms\n\n Test Files  2 passed (2)\n      Tests  21 passed (21)\n   Duration  2.53s", ok: true, duration_ms: 4120, created_at: ago(8) },
      { id: 12, kind: "tool", role: "assistant", author: "a1", content: "", tool: "Bash", category: "shell", summary: "npm run typecheck", input: "cd web && npm run typecheck", output: "> vue-tsc -b\n\n0 errors found.", ok: true, duration_ms: 18_400, created_at: ago(4) },
      { id: 13, kind: "message", role: "assistant", author: "a1", content: "## 进度\n\n| 项 | 状态 |\n| --- | --- |\n| 自适应平面图 | 完成 |\n| 右侧会话栏 / 收起 | 完成 |\n| 手机全屏详情 | 完成 |\n| vitest + typecheck | 21 个用例通过 |\n\n还剩 lint 和 build，跑完就交付。", created_at: ago(3) },
    ],
    files: {
      base: "thread/12-employee-comms",
      head: "thread/12/agent/a1",
      truncated: false,
      files: [
        { filename: "web/src/pages/Office.vue", status: "modified", additions: 148, deletions: 212 },
        { filename: "web/src/pages/office/PixelWorkspace.vue", status: "added", additions: 196, deletions: 0 },
        { filename: "web/src/pages/office/logic.ts", status: "added", additions: 284, deletions: 0 },
        { filename: "web/src/components/app/agents/AgentOutputBody.vue", status: "modified", additions: 340, deletions: 56 },
        { filename: "web/src/office/director.ts", status: "removed", additions: 0, deletions: 418 },
      ],
    },
  },
  {
    id: "ar_12_a2",
    thread_id: "t12",
    thread_no: 12,
    thread_title: "员工通信与审批",
    handle: "a2",
    title: "审批卡片与长列表虚拟滚动优化",
    def_kind: "role",
    def_name: "dev",
    runtime: "claude",
    model: "claude-sonnet-5-5",
    node_id: "n2",
    node_name: "studio-2",
    status: "running",
    queue_reason: "",
    group: "frontend",
    branch: "thread/12/agent/a2",
    merged: false,
    merge_handle: "",
    read_only: false,
    progress: "等待你确认安装 @tanstack/vue-virtual 依赖",
    session_id: "ses_12_a2",
    timeout_min: 90,
    timeout_at: later(55),
    warned_at: null,
    attempts: 1,
    error_kind: "",
    created_at: ago(22),
    started_at: ago(21),
    finished_at: null,
    usage: runUsage(92_400, 12_800, 0.54, 11),
    instruction: "实现网页端提问与审批卡片操作，并优化超长消息列表的滚动帧率。",
    inputs: { files: ["web/src/components/app/QuestionCard.vue"], context: "" },
    output_tail: "Waiting for user approval on Bash command...",
    result: null,
    timeline: [
      { at: ago(22), kind: "spawned", text: "组长 lead-12 派发任务", actor: "lead-12" },
      { at: ago(21), kind: "started", text: "在节点 studio-2 启动会话 ses_12_a2", actor: "platform" },
      { at: ago(5), kind: "question", text: "发起权限审批：npm add -D @tanstack/vue-virtual && npm test", actor: "a2" },
    ],
    files: {
      base: "thread/12-employee-comms",
      head: "thread/12/agent/a2",
      truncated: false,
      files: [{ filename: "web/src/components/app/QuestionCard.vue", status: "modified", additions: 64, deletions: 19 }],
    },
  },
  {
    id: "ar_12_a3",
    thread_id: "t12",
    thread_no: 12,
    thread_title: "员工通信与审批",
    handle: "a3",
    title: "PostgreSQL 审批超时与并发回归测试",
    def_kind: "role",
    def_name: "qa",
    runtime: "codex",
    model: "gpt-5.5-codex",
    node_id: "n2",
    node_name: "studio-2",
    status: "running",
    queue_reason: "",
    group: "qa",
    branch: "thread/12/agent/a3",
    merged: false,
    merge_handle: "",
    read_only: false,
    progress: "正在跑 go test ./internal/approvals/... (12/14 通过)",
    session_id: "ses_12_a3",
    timeout_min: 60,
    timeout_at: later(6),
    warned_at: ago(2),
    attempts: 1,
    error_kind: "",
    created_at: ago(54),
    started_at: ago(54),
    finished_at: null,
    usage: runUsage(186_000, 24_100, 1.18, 24),
    instruction: "跑通 approvals 与 agentrun 的并发回归测试并核验超时宽限逻辑。",
    inputs: { files: ["server/internal/approvals/approvals_test.go"], context: "" },
    output_tail: "=== RUN   TestApprovalConcurrentGrace\n--- PASS: TestApprovalConcurrentGrace (4.12s)",
    result: null,
    timeline: [
      { at: ago(54), kind: "spawned", text: "组长 lead-12 派发任务", actor: "lead-12" },
      { at: ago(54), kind: "started", text: "在节点 studio-2 启动会话 ses_12_a3", actor: "platform" },
      { at: ago(2), kind: "warned", text: "距离超时还剩 6 分钟，已发送超时预警", actor: "platform" },
    ],
    files: {
      base: "thread/12-employee-comms",
      head: "thread/12/agent/a3",
      truncated: false,
      files: [{ filename: "server/internal/approvals/approvals_test.go", status: "modified", additions: 88, deletions: 12 }],
    },
  },
  {
    id: "ar_13_a1",
    thread_id: "t13",
    thread_no: 13,
    thread_title: "Codex 员工接入",
    handle: "a1",
    title: "实现 CodexWorker 事件流解析与中断恢复",
    def_kind: "role",
    def_name: "dev",
    runtime: "claude",
    model: "claude-opus-5-5",
    node_id: "n1",
    node_name: "studio-1",
    status: "running",
    queue_reason: "",
    group: "daemon",
    branch: "thread/13/agent/a1",
    merged: false,
    merge_handle: "",
    read_only: false,
    progress: "正在补齐 node/src/codex.test.ts 断线重连用例",
    session_id: "ses_13_a1",
    timeout_min: 90,
    timeout_at: later(62),
    warned_at: null,
    attempts: 1,
    error_kind: "",
    created_at: ago(28),
    started_at: ago(27),
    finished_at: null,
    usage: runUsage(112_000, 16_300, 0.72, 15),
    instruction: "节点守护进程接入 codex app-server，支持流式 delta 与中断恢复。",
    inputs: { files: ["node/src/codex.ts"], context: "" },
    output_tail: "✓ src/codex.test.ts (14 tests) 88ms",
    result: null,
    timeline: [
      { at: ago(28), kind: "spawned", text: "组长 lead-13 派发任务", actor: "lead-13" },
      { at: ago(27), kind: "started", text: "在节点 studio-1 启动会话 ses_13_a1", actor: "platform" },
      { at: ago(4), kind: "progress", text: "正在补齐 node/src/codex.test.ts 断线重连用例", actor: "a1" },
    ],
    files: {
      base: "thread/13-codex",
      head: "thread/13/agent/a1",
      truncated: false,
      files: [
        { filename: "node/src/codex.ts", status: "added", additions: 215, deletions: 0 },
        { filename: "node/src/codex.test.ts", status: "added", additions: 142, deletions: 0 },
      ],
    },
  },
  {
    id: "ar_13_a2",
    thread_id: "t13",
    thread_no: 13,
    thread_title: "Codex 员工接入",
    handle: "a2",
    title: "调研 Antigravity 与 Codex 多运行时权限映射差异",
    def_kind: "role",
    def_name: "research",
    runtime: "antigravity",
    model: "gemini-4-neon-high",
    node_id: null,
    node_name: "",
    status: "queued",
    queue_reason: "等待节点空位（当前并发槽已满）",
    group: "research",
    branch: "",
    merged: false,
    merge_handle: "",
    read_only: true,
    progress: "",
    session_id: null,
    timeout_min: 60,
    timeout_at: null,
    warned_at: null,
    attempts: 0,
    error_kind: "",
    created_at: ago(9),
    started_at: null,
    finished_at: null,
    usage: runUsage(0, 0, 0, 0),
    instruction: "只读对比 node/src 下三套 CLI 权限映射表，输出差异矩阵。",
    inputs: { files: ["node/src/permissions.ts"], context: "" },
    output_tail: "",
    result: null,
    timeline: [
      { at: ago(9), kind: "spawned", text: "组长 lead-13 派发只读调研任务", actor: "lead-13" },
      { at: ago(9), kind: "queued", text: "等待节点空位（当前并发槽已满）", actor: "platform" },
    ],
    files: { base: "thread/13-codex", head: "", truncated: false, files: [] },
  },
  {
    id: "ar_14_a1",
    thread_id: "t14",
    thread_no: 14,
    thread_title: "落地页改版",
    handle: "a1",
    title: "移动端首屏排版与暗色对比度微调",
    def_kind: "role",
    def_name: "dev",
    runtime: "claude",
    model: "claude-sonnet-5-5",
    node_id: "n2",
    node_name: "studio-2",
    status: "interrupted",
    queue_reason: "",
    group: "ui",
    branch: "thread/14/agent/a1",
    merged: false,
    merge_handle: "",
    read_only: false,
    progress: "节点守护进程升级重启，等待重连恢复第 2 次尝试",
    session_id: "ses_14_a1",
    timeout_min: 60,
    timeout_at: later(40),
    warned_at: null,
    attempts: 1,
    error_kind: "node_lost",
    created_at: ago(19),
    started_at: ago(18),
    finished_at: null,
    usage: runUsage(46_000, 6_800, 0.28, 7),
    instruction: "修正 390px 视口下落地页首屏标题折行与按钮间距。",
    inputs: { files: ["web/src/pages/Landing.vue"], context: "" },
    output_tail: "Reconnecting to node studio-2...",
    result: null,
    timeline: [
      { at: ago(19), kind: "spawned", text: "组长 lead-14 派发任务", actor: "lead-14" },
      { at: ago(18), kind: "started", text: "在节点 studio-2 启动会话 ses_14_a1", actor: "platform" },
      { at: ago(2), kind: "interrupted", text: "节点 studio-2 连接短暂断开，平台正在恢复运行", actor: "platform" },
    ],
    files: {
      base: "thread/14-landing",
      head: "thread/14/agent/a1",
      truncated: false,
      files: [{ filename: "web/src/pages/Landing.vue", status: "modified", additions: 38, deletions: 21 }],
    },
  },
  {
    id: "ar_12_a0",
    thread_id: "t12",
    thread_no: 12,
    thread_title: "员工通信与审批",
    handle: "a0",
    title: "后端办公室新接口与分支改动统计实现",
    def_kind: "role",
    def_name: "dev",
    runtime: "claude",
    model: "claude-opus-5-5",
    node_id: "n1",
    node_name: "studio-1",
    status: "completed",
    queue_reason: "",
    group: "backend",
    branch: "thread/12/agent/a0",
    merged: true,
    merge_handle: "mg1",
    read_only: false,
    progress: "已完成并合并至任务分支",
    session_id: "ses_12_a0",
    timeout_min: 90,
    timeout_at: null,
    warned_at: null,
    attempts: 1,
    error_kind: "",
    created_at: ago(95),
    started_at: ago(94),
    finished_at: ago(62),
    usage: runUsage(210_500, 31_200, 1.42, 22),
    instruction: "实现 GET /api/projects/:pid/agents、/agents/stats、/files 与 timeline 聚合。",
    inputs: { files: ["server/internal/orchapi/agents.go"], context: "" },
    output_tail: "ok  \tgithub.com/acme/crew-console/internal/orchapi\t3.41s",
    result: {
      status: "completed",
      summary: "已完成办公室运行列表、统计、分支文件改动与执行时间线接口，并通过全部 Go 测试与 OpenAPI 校验。",
      deliverables: ["d3"],
      checks: [
        { command: "server/scripts/test.sh -run TestOfficeAgents", ok: true, summary: "14 passed" },
        { command: "server/scripts/test.sh -run TestOpenAPIUpToDate", ok: true, summary: "ok" },
      ],
    },
    timeline: [
      { at: ago(95), kind: "spawned", text: "组长 lead-12 派发任务", actor: "lead-12" },
      { at: ago(94), kind: "started", text: "在节点 studio-1 启动会话 ses_12_a0", actor: "platform" },
      { at: ago(68), kind: "deliverable", text: "发布交付物：员工通信实现约定 (d3)", actor: "a0" },
      { at: ago(62), kind: "finished", text: "已完成办公室运行列表、统计、分支文件改动与执行时间线接口", actor: "a0" },
      { at: ago(58), kind: "merged", text: "组长合并分支 thread/12/agent/a0 → thread/12-employee-comms (mg1)", actor: "lead-12" },
    ],
    files: {
      base: "thread/12-employee-comms",
      head: "thread/12/agent/a0",
      truncated: false,
      files: [
        { filename: "server/internal/orchapi/agents.go", status: "modified", additions: 182, deletions: 14 },
        { filename: "server/internal/core/agent_run_timeline.go", status: "added", additions: 282, deletions: 0 },
      ],
    },
  },
  {
    id: "ar_11_a1",
    thread_id: "t11",
    thread_no: 11,
    thread_title: "项目菜单（置顶 / 归档 / 删除）",
    handle: "a1",
    title: "侧栏项目排序与归档菜单交互实现",
    def_kind: "role",
    def_name: "dev",
    runtime: "claude",
    model: "claude-sonnet-5-5",
    node_id: "n1",
    node_name: "studio-1",
    status: "completed",
    queue_reason: "",
    group: "web",
    branch: "thread/11/agent/a1",
    merged: true,
    merge_handle: "mg2",
    read_only: false,
    progress: "全部测试通过",
    session_id: "ses_11_a1",
    timeout_min: 60,
    timeout_at: null,
    warned_at: null,
    attempts: 1,
    error_kind: "",
    created_at: ago(180),
    started_at: ago(179),
    finished_at: ago(152),
    usage: runUsage(128_000, 18_900, 0.78, 16),
    instruction: "实现项目置顶、拖拽排序与归档菜单。",
    inputs: { files: ["web/src/components/shell/ProjectShell.vue"], context: "" },
    output_tail: "248 tests passed.",
    result: {
      status: "completed",
      summary: "已完成侧栏菜单置顶、归档与删除确认。",
      deliverables: [],
      checks: [{ command: "cd web && npm test", ok: true, summary: "248 passed" }],
    },
    timeline: [
      { at: ago(180), kind: "spawned", text: "组长 lead-11 派发任务", actor: "lead-11" },
      { at: ago(152), kind: "finished", text: "已完成侧栏菜单置顶、归档与删除确认", actor: "a1" },
      { at: ago(150), kind: "merged", text: "已合并到任务分支 (mg2)", actor: "lead-11" },
    ],
    files: {
      base: "thread/11-project-menu",
      head: "thread/11/agent/a1",
      truncated: false,
      files: [{ filename: "web/src/components/shell/ProjectShell.vue", status: "modified", additions: 74, deletions: 18 }],
    },
  },
  {
    id: "ar_13_a0",
    thread_id: "t13",
    thread_no: 13,
    thread_title: "Codex 员工接入",
    handle: "a0",
    title: "审查节点凭证边界与沙盒只读策略",
    def_kind: "role",
    def_name: "review",
    runtime: "claude",
    model: "claude-opus-5-5",
    node_id: "n1",
    node_name: "studio-1",
    status: "completed",
    queue_reason: "",
    group: "security",
    branch: "",
    merged: false,
    merge_handle: "",
    read_only: true,
    progress: "审查通过",
    session_id: "ses_13_a0",
    timeout_min: 45,
    timeout_at: null,
    warned_at: null,
    attempts: 1,
    error_kind: "",
    created_at: ago(240),
    started_at: ago(239),
    finished_at: ago(228),
    usage: runUsage(84_000, 9_200, 0.52, 8),
    instruction: "只读审查 Codex 接入对节点短期 GitHub 令牌的访问边界。",
    inputs: { files: ["node/src/git.ts"], context: "" },
    output_tail: "No privilege escalation vectors found.",
    result: { status: "completed", summary: "审查通过：短期凭证按需拉取且不落盘。", deliverables: [], checks: [] },
    timeline: [
      { at: ago(240), kind: "spawned", text: "组长 lead-13 派发只读审查", actor: "lead-13" },
      { at: ago(228), kind: "finished", text: "审查通过：短期凭证按需拉取且不落盘", actor: "a0" },
    ],
    files: { base: "thread/13-codex", head: "", truncated: false, files: [] },
  },
  {
    id: "ar_14_a0",
    thread_id: "t14",
    thread_no: 14,
    thread_title: "落地页改版",
    handle: "a0",
    title: "旧版落地页视觉基准截图对比",
    def_kind: "role",
    def_name: "qa",
    runtime: "codex",
    model: "gpt-5.5-codex",
    node_id: "n3",
    node_name: "ci-box",
    status: "failed",
    queue_reason: "",
    group: "qa",
    branch: "thread/14/agent/a0",
    merged: false,
    merge_handle: "",
    read_only: false,
    progress: "ci-box 缺少 Chromium 依赖导致截图失败",
    session_id: "ses_14_a0",
    timeout_min: 45,
    timeout_at: null,
    warned_at: null,
    attempts: 1,
    error_kind: "agent_failed",
    created_at: ago(320),
    started_at: ago(319),
    finished_at: ago(311),
    usage: runUsage(39_000, 5_100, 0.21, 6),
    instruction: "在 ci-box 上截取改版前后的视觉对比图。",
    inputs: { files: [], context: "" },
    output_tail: "Error: browserType.launch: Executable doesn't exist",
    result: {
      status: "failed",
      summary: "ci-box 未安装 Playwright Chromium，建议改派至 studio-2 节点执行。",
      deliverables: [],
      checks: [{ command: "npx playwright test", ok: false, summary: "missing browser binary" }],
    },
    timeline: [
      { at: ago(320), kind: "spawned", text: "组长 lead-14 派发任务", actor: "lead-14" },
      { at: ago(311), kind: "finished", text: "失败：ci-box 未安装 Playwright Chromium", actor: "a0" },
    ],
    files: { base: "thread/14-landing", head: "thread/14/agent/a0", truncated: false, files: [] },
  },
];
