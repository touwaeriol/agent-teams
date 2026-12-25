// 高保真 D 块（#175）：项目设置、流程交付方式、通知分级与首次开启通知卡片的共享演示状态。
import { reactive, ref } from "vue";
import type { FlowTemplate, FlowView, MyNotificationsView, ProjectView, PushDeviceView } from "@/api/views";
import { flowDelivery, type Delivery } from "@/design/plan";
import { readLocal, writeLocal } from "@/lib/persist";

export const DELIVERY_ORDER: Delivery[] = ["follow", "pr", "auto", "manual", "report"];

/** 演示数据默认交付方式：功能开发=等我验收，缺陷修复=检查通过后自动合并，调研排查=交报告。 */
export const DEMO_FLOW_DELIVERY: Record<string, Delivery> = {
  功能开发: "manual",
  缺陷修复: "auto",
  "Bug 修复": "auto",
  调研排查: "report",
  feature: "manual",
  bugfix: "auto",
  research: "report",
  wf_feature: "manual",
  wf_bugfix: "auto",
  wf_research: "report",
};

for (const [key, val] of Object.entries(DEMO_FLOW_DELIVERY)) {
  flowDelivery[key] ??= val;
}

export function syncFlowDeliveries(flows: ReadonlyArray<{ id?: string | null; name?: string }>): void {
  for (const f of flows) {
    const preset = (f.id ? flowDelivery[f.id] : undefined) ?? (f.name ? flowDelivery[f.name] : undefined) ?? (f.name ? DEMO_FLOW_DELIVERY[f.name] : undefined) ?? "follow";
    if (f.id && !(f.id in flowDelivery)) flowDelivery[f.id] = preset;
    if (f.name && !(f.name in flowDelivery)) flowDelivery[f.name] = preset;
  }
}

export function getFlowDelivery(flow: { id?: string | null; name?: string } | null | undefined): Delivery {
  if (!flow) return "follow";
  if (flow.id && flow.id in flowDelivery) return flowDelivery[flow.id]!;
  if (flow.name && flow.name in flowDelivery) return flowDelivery[flow.name]!;
  return (flow.name ? DEMO_FLOW_DELIVERY[flow.name] : undefined) ?? "follow";
}

export function setFlowDelivery(flow: { id?: string | null; name?: string }, delivery: Delivery): void {
  if (flow.id) flowDelivery[flow.id] = delivery;
  if (flow.name) flowDelivery[flow.name] = delivery;
}

export const MERGE_POLICY_CHOICES: { value: ProjectView["merge_policy"]; label: string; hint: string }[] = [
  { value: "pr", label: "开出 PR 就算完成", hint: "检查通过就结束，PR 留给你在 GitHub 上合并" },
  { value: "auto", label: "检查通过后自动合并", hint: "检查通过后直接合并进起点分支，全程不用你管" },
  { value: "manual", label: "等我验收", hint: "推送给你，点“通过并合并”才合并" },
];

export function mergePolicyLabel(policy?: ProjectView["merge_policy"]): string {
  return MERGE_POLICY_CHOICES.find((c) => c.value === policy)?.label ?? MERGE_POLICY_CHOICES[0]!.label;
}

/** 校验从项目设置跳转全局页时的返回路径，只允许站内项目设置地址。 */
export function safeSettingsReturn(raw: unknown): string | null {
  if (typeof raw !== "string") return null;
  return /^\/projects\/[^/?#]+\/settings(\/[a-z-]+)?$/.test(raw) ? raw : null;
}

/** 通知设置新增项（马上推新增 2 项 + 每日摘要及发送时间）。 */
export interface DesignNotifyPrefs {
  milestone_done: boolean;
  observer_drift: boolean;
  digest_enabled: boolean;
  digest_time: string;
}

const NOTIFY_PREFS_KEY = "design:notify-prefs:v1";

function loadNotifyPrefs(): DesignNotifyPrefs {
  const raw = readLocal(NOTIFY_PREFS_KEY);
  if (raw) {
    try {
      const parsed = JSON.parse(raw) as Partial<DesignNotifyPrefs>;
      return {
        milestone_done: parsed.milestone_done ?? true,
        observer_drift: parsed.observer_drift ?? true,
        digest_enabled: parsed.digest_enabled ?? true,
        digest_time: typeof parsed.digest_time === "string" && parsed.digest_time ? parsed.digest_time : "09:00",
      };
    } catch {
      // ignore corrupted local state
    }
  }
  return { milestone_done: true, observer_drift: true, digest_enabled: true, digest_time: "09:00" };
}

export const designNotifyPrefs = reactive<DesignNotifyPrefs>(loadNotifyPrefs());

export function saveDesignNotifyPrefs(): void {
  writeLocal(NOTIFY_PREFS_KEY, JSON.stringify(designNotifyPrefs));
}

/** 单项目推送开关与里程碑推送开关（当未静音时默认开启）。 */
export const projectPushDisabled = reactive<Record<string, boolean>>({});
export const projectMilestoneNotify = reactive<Record<string, boolean>>({});

/** 首次新建项目后的右上角开启通知引导状态。 */
const PUSH_PENDING_KEY = "design:push-prompt-pending:v1";
const PUSH_DONE_KEY = "design:push-prompt-done:v1";

export const pushPromptPending = ref(readLocal(PUSH_PENDING_KEY) === "1");
export const pushPromptDone = ref(readLocal(PUSH_DONE_KEY) === "1");

export function markFirstProjectCreated(): void {
  if (pushPromptDone.value) return;
  pushPromptPending.value = true;
  writeLocal(PUSH_PENDING_KEY, "1");
}

export function dismissFirstProjectPushPrompt(): void {
  pushPromptPending.value = false;
  pushPromptDone.value = true;
  writeLocal(PUSH_PENDING_KEY, null);
  writeLocal(PUSH_DONE_KEY, "1");
}

/** 当独立运行 mock 服务未提供 /api/workflows 时的兜底演示流程数据（接口返回 200 时以接口为准）。 */
export const fallbackFlows = reactive<FlowView[]>([
  {
    id: "wf_feature",
    name: "功能开发",
    description: "做一个新功能或较大的改动：需求和代码调研并行，定好契约后并行开发，审查检查通过后交付。",
    enabled_by_default: true,
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-20T00:00:00Z",
    steps: [
      { id: "design", kind: "work", name: "需求和方案", role: "", instructions: "理清目标、范围和验收标准，定下推荐方案。", x: 0, y: -65 },
      { id: "survey", kind: "work", name: "调研现有代码", role: "", instructions: "读相关代码，列出改动点和可复用模块。", x: 0, y: 65 },
      { id: "contract", kind: "decision", name: "定契约", role: "lead", instructions: "定下接口签名、数据结构和文件归属。", x: 240, y: 0 },
      { id: "dev_a", kind: "work", name: "开发实现", role: "dev", instructions: "按契约改代码并跑通过本地测试。", x: 480, y: 0 },
      { id: "verify", kind: "review", name: "审查和检查", role: "review", instructions: "核对改动与本地检查结果，不通过退回修改。", x: 720, y: 0 },
    ],
    edges: [
      { from: "design", to: "contract", kind: "next" },
      { from: "survey", to: "contract", kind: "next" },
      { from: "contract", to: "dev_a", kind: "next" },
      { from: "dev_a", to: "verify", kind: "next" },
      { from: "verify", to: "dev_a", kind: "reject", label: "有问题退回" },
    ],
  },
  {
    id: "wf_bugfix",
    name: "缺陷修复",
    description: "先稳定复现并定位根因，再最小范围修复并补齐回归测试。",
    enabled_by_default: true,
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-20T00:00:00Z",
    steps: [
      { id: "repro", kind: "work", name: "复现问题", role: "", instructions: "构造最小复现步骤或失败用例。", x: 0, y: -65 },
      { id: "root", kind: "work", name: "定位根因", role: "", instructions: "结合日志和代码查明真正根因。", x: 0, y: 65 },
      { id: "pick", kind: "decision", name: "选修法", role: "lead", instructions: "评估影响面，定下低侵入修法。", x: 240, y: 0 },
      { id: "fix", kind: "work", name: "修复与回归测试", role: "dev", instructions: "修复缺陷并加上防回归单测。", x: 480, y: 0 },
    ],
    edges: [
      { from: "repro", to: "pick", kind: "next" },
      { from: "root", to: "pick", kind: "next" },
      { from: "pick", to: "fix", kind: "next" },
    ],
  },
  {
    id: "wf_research",
    name: "调研排查",
    description: "只读查清代码、日志和资料，汇总证据写出调研报告，不改仓库代码。",
    enabled_by_default: true,
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-20T00:00:00Z",
    steps: [
      { id: "scope", kind: "work", name: "拆分方向", role: "lead", instructions: "明确要查的问题与验证方向。", x: 0, y: 0 },
      { id: "code", kind: "work", name: "查代码", role: "research", instructions: "只读排查代码与提交历史。", x: 240, y: -65 },
      { id: "logs", kind: "work", name: "查日志和数据", role: "research", instructions: "只读核查运行状态与日志证据。", x: 240, y: 65 },
      { id: "report", kind: "work", name: "汇总写报告", role: "", instructions: "整理结论、证据和建议并发布报告。", x: 480, y: 0 },
    ],
    edges: [
      { from: "scope", to: "code", kind: "next" },
      { from: "scope", to: "logs", kind: "next" },
      { from: "code", to: "report", kind: "next" },
      { from: "logs", to: "report", kind: "next" },
    ],
  },
  {
    id: "wf_security",
    name: "安全审计",
    description: "先确认目标归属和授权范围，对代码和部署配置做非破坏性安全核查。",
    enabled_by_default: false,
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-20T00:00:00Z",
    steps: [
      { id: "targets", kind: "work", name: "明确目标和归属", role: "", instructions: "列出审计范围并核实归属。", x: 0, y: 0 },
      { id: "scope_ok", kind: "approval", name: "等用户确认范围", role: "", instructions: "请用户确认目标清单和测试方式。", x: 240, y: 0 },
      { id: "audit", kind: "review", name: "代码与配置审计", role: "review", instructions: "核查鉴权、输入校验、端口与密钥处理。", x: 480, y: 0 },
      { id: "report", kind: "work", name: "审计报告", role: "lead", instructions: "按等级汇总风险并给出修复建议。", x: 720, y: 0 },
    ],
    edges: [
      { from: "targets", to: "scope_ok", kind: "next" },
      { from: "scope_ok", to: "audit", kind: "next" },
      { from: "audit", to: "report", kind: "next" },
    ],
  },
]);

export const fallbackTemplates: FlowTemplate[] = fallbackFlows.map((f, i) => ({
  key: ["feature", "bugfix", "research", "security"][i] ?? `tpl_${i}`,
  name: f.name,
  description: f.description ?? "",
  enabled_by_default: f.enabled_by_default,
  steps: f.steps,
  edges: f.edges,
}));

/** 当独立运行 mock 服务未提供 /api/me/notifications 时的兜底演示通知设置。 */
export const fallbackNotifications = reactive<MyNotificationsView>({
  settings: {
    enabled: true,
    types: { question: true, approval: true, acceptance: true, ai_request: true },
    dnd: { enabled: true, start: "23:00", end: "08:00", timezone: "Asia/Shanghai" },
    muted_projects: [],
  },
  push: { vapid_public_key: "BEl62iUYgUivxIkv69yViEuiBIa-Ib9-SkvMeAtA3LFgDzkrxZJjSgSnfckjBJuBkr3qBUYIHBQFLXYp5Nksh8U", apns_configured: true },
  unread_total: 3,
});

export const fallbackPushDevices = reactive<PushDeviceView[]>([
  { id: "dev_ios_1", platform: "ios", device_name: "iPhone", current_session: false, last_active_at: new Date(Date.now() - 18 * 60_000).toISOString(), created_at: "2026-12-01T00:00:00Z" },
  { id: "dev_web_1", platform: "web", device_name: "Chrome · macOS", current_session: true, last_active_at: new Date(Date.now() - 2 * 60_000).toISOString(), created_at: "2026-12-01T00:00:00Z" },
]);
