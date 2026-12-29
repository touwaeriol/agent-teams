// Settings of the redesign for the mock API (docs/v2/redesign.md): the user's flows and templates, notification settings
// and push devices. A flow named "…失败" is refused, to see a failed save.
const ago = (min) => new Date(Date.now() - min * 60_000).toISOString();
const step = (id, kind, col, row, name, role = "", extra = {}) => ({ id, kind, name, role, instructions: `${name}，写清结果和依据。`, x: col * 240, y: row * 130, ...extra });
const next = (...ids) => ids.slice(1).map((to, i) => ({ from: ids[i], to, kind: "next" }));

const TEMPLATES = [
  {
    key: "feature", name: "功能开发", description: "做一个新功能或较大的改动：需求和代码调研并行，定好契约后开发，审查通过后交付。", delivery: "manual", ci: "checks", enabled_by_default: true,
    steps: [step("design", "work", 0, -0.5, "需求和方案"), step("survey", "work", 0, 0.5, "调研现有代码"), step("contract", "decision", 1, 0, "定契约", "lead"), step("dev", "work", 2, 0, "开发实现", "dev"), step("verify", "review", 3, 0, "审查和检查", "review")],
    edges: [...next("design", "contract", "dev", "verify"), ...next("survey", "contract"), { from: "verify", to: "dev", kind: "reject", label: "有问题退回" }],
  },
  {
    key: "bugfix", name: "Bug 修复", description: "先稳定复现并定位根因，再小范围修复并补回归测试。", delivery: "auto", ci: "checks", enabled_by_default: true,
    steps: [step("repro", "work", 0, -0.5, "复现问题"), step("root", "work", 0, 0.5, "定位根因"), step("pick", "decision", 1, 0, "选修法", "lead"), step("fix", "work", 2, 0, "修复与回归测试", "dev")],
    edges: [...next("repro", "pick", "fix"), ...next("root", "pick")],
  },
  {
    key: "research", name: "调研排查", description: "只读查清代码、日志和资料，写出调研报告，不改代码。", delivery: "report", ci: "off", enabled_by_default: true,
    steps: [step("scope", "work", 0, 0, "拆分方向", "lead"), step("code", "work", 1, -0.5, "查代码"), step("logs", "work", 1, 0.5, "查日志和数据"), step("report", "work", 2, 0, "汇总写报告")],
    edges: [...next("scope", "code", "report"), ...next("scope", "logs", "report")],
  },
  {
    key: "security", name: "安全审计", description: "先确认目标归属和授权范围，再做非破坏性的安全检查。", delivery: "pr", ci: "background", enabled_by_default: false,
    steps: [step("targets", "work", 0, 0, "明确目标和归属"), step("scope", "approval", 1, 0, "等用户确认范围"), step("audit", "review", 2, 0, "代码与配置审计", "review"), step("report", "work", 3, 0, "审计报告", "lead")],
    edges: next("targets", "scope", "audit", "report"),
  },
];

/** Templates name no member role (the lead decides), the user's flows do. */
const templates = TEMPLATES.map((t) => ({ ...t, no_delivery: false, steps: t.steps.map((s) => ({ ...s, role: s.role === "lead" ? "lead" : "" })) }));

const PUSH = { vapid_public_key: "BEl62iUYgUivxIkv69yViEuiBIa-Ib9-SkvMeAtA3LFgDzkrxZJjSgSnfckjBJuBkr3qBUYIHBQFLXYp5Nksh8U", apns_configured: true };

export function settingsRoutes({ json, fail, body, unread }) {
  let seq = 0;
  const saved = (d) => ({ delivery: "pr", ci: "checks", no_delivery: false, description: "", enabled_by_default: true, edges: [], created_at: ago(0), ...d, id: `wf_${++seq}`, updated_at: ago(0) });
  let flows = [...TEMPLATES.map(({ key: _, ...d }) => saved(d)), saved({ name: "日常维护", delivery: "report", no_delivery: true, enabled_by_default: false, steps: [step("do", "work", 0, 0, "动手处理", "dev"), step("check", "review", 1, 0, "确认结果", "review")], edges: next("do", "check") })];
  let settings = {
    enabled: true,
    types: { question: true, approval: true, acceptance: true, ai_request: true, milestone_done: true, observer_drift: true },
    digest: { enabled: true, time: "09:00" },
    dnd: { enabled: true, start: "23:00", end: "08:00", timezone: "Asia/Shanghai" },
    muted_projects: [],
  };
  let devices = [
    { id: "dev_ios", platform: "ios", device_name: "iPhone", current_session: false, last_active_at: ago(18), created_at: ago(60 * 24 * 9) },
    { id: "dev_web", platform: "web", device_name: "Chrome · macOS", current_session: true, last_active_at: ago(2), created_at: ago(60 * 24 * 9) },
  ];
  const mine = () => ({ settings, push: PUSH, unread_total: unread() });
  return [
    ["GET", /^\/api\/workflows$/, (req, res) => json(res, 200, { workflows: flows })],
    ["GET", /^\/api\/workflow-templates$/, (req, res) => json(res, 200, { templates })],
    ["POST", /^\/api\/workflows$/, async (req, res) => {
      const f = saved(await body(req));
      flows.push(f);
      json(res, 201, f);
    }],
    ["POST", /^\/api\/workflows\/batch$/, async (req, res) => {
      const added = (await body(req)).workflows.map(saved);
      flows.push(...added);
      json(res, 201, { workflows: added });
    }],
    ["PUT", /^\/api\/workflows\/([^/]+)$/, async (req, res, [id]) => {
      const f = flows.find((x) => x.id === id);
      const b = await body(req);
      if (b.name?.endsWith("失败")) return fail(res, 422, "流程没有保存", "validation");
      json(res, 200, Object.assign(f, b, { updated_at: ago(0) }, (b.no_delivery ?? f.no_delivery) ? { delivery: "report" } : {}));
    }],
    ["DELETE", /^\/api\/workflows\/([^/]+)$/, (req, res, [id]) => {
      flows = flows.filter((f) => f.id !== id);
      json(res, 204);
    }],
    ["GET", /^\/api\/me\/notifications$/, (req, res) => json(res, 200, mine())],
    ["PUT", /^\/api\/me\/notifications$/, async (req, res) => {
      settings = { ...settings, ...(await body(req)) };
      json(res, 200, mine());
    }],
    ["POST", /^\/api\/me\/notifications\/test$/, (req, res) => json(res, 200, { sent: devices.length, sse: true, errors: null })],
    ["GET", /^\/api\/me\/push-devices$/, (req, res) => json(res, 200, { items: devices })],
    ["POST", /^\/api\/me\/push-devices$/, async (req, res) => json(res, 201, { id: "dev_new", current_session: true, last_active_at: ago(0), created_at: ago(0), ...(await body(req)) })],
    ["DELETE", /^\/api\/me\/push-devices\/([^/]+)$/, (req, res, [id]) => {
      devices = devices.filter((d) => d.id !== id);
      json(res, 204);
    }],
  ];
}
