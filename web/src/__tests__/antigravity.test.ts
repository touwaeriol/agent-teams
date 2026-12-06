import { describe, expect, it } from "vitest";
import { promptOnly } from "@/lib/commands";
import { COMMON_MODELS, emptyRoleModel, modelName, modelSuggestions, validModel } from "@/lib/models";
import { RUNTIME_LABEL } from "@/lib/present";
import { newRole, roleProblems, runtimeCaveat } from "@/lib/roles";
import { cliRows, runtimeLine, usageView } from "@/pages/settings/nodes/nodes";
import type { RoleView } from "@/api/views";

const CAVEAT = "Antigravity 用在只读岗位时只靠 agy 原生规则禁掉写文件工具和网页访问；命令不受限制，可以通过命令写文件";
const COORD_AGY = "Antigravity 当统筹时，执行命令、写文件、访问网页等要审批的操作一律拒绝；读文件、搜索和网页搜索不经过审批，拦不住";
const COORD_CODEX = "Codex 当统筹时靠只读沙箱和关掉命令、网页搜索、子代理等功能开关，只剩平台工具；Codex 没有工具白名单，以后版本新增的内置工具关不掉";

describe("antigravity runtime", () => {
  it("may be picked by every tier, as Codex: no role problem for a coordinator or lead on them", () => {
    const base = newRole([], "#000");
    const coord = { ...base, tier: "coordinator" as const, role: "leader", title: "" };
    const lead = { ...base, tier: "lead" as const, role: "lead", title: "", runtime: "antigravity" as const, runtimes: ["antigravity" as const] };
    expect(roleProblems([coord, lead])).toEqual([]);
    expect(roleProblems([{ ...coord, runtime: "antigravity" as const, runtimes: ["antigravity" as const] }, lead])).toEqual([]);
    expect(roleProblems([{ ...coord, runtime: "codex" as const, runtimes: ["codex" as const] }, { ...lead, runtime: "codex" as const, runtimes: ["codex" as const] }])).toEqual([]);
  });

  it("warns what a non-Claude coordinator is held to only as far as its runtime can", () => {
    const coord: RoleView = { ...newRole([], "#000"), tier: "coordinator", runtime: "antigravity", runtimes: ["antigravity"] };
    expect(runtimeCaveat(coord)).toBe(COORD_AGY);
    expect(runtimeCaveat({ ...coord, runtime: "codex", runtimes: ["codex"] })).toBe(COORD_CODEX);
    expect(runtimeCaveat({ ...coord, runtime: "claude", runtimes: ["claude"] })).toBe("");
    expect(runtimeCaveat({ ...coord, agents: [{ runtime: "claude", enabled: true }, { runtime: "codex", enabled: true }, { runtime: "antigravity", enabled: false }] })).toBe(COORD_CODEX);
    expect(runtimeCaveat({ ...coord, tier: "lead", runtime: "codex", runtimes: ["codex"] })).toBe(""); // Codex's read-only is its sandbox
  });

  it("warns that a read-only Antigravity member has no sandbox", () => {
    const r: RoleView = { ...newRole([], "#000"), read_only: true, runtime: "claude", runtimes: ["claude", "antigravity"] };
    expect(runtimeCaveat(r)).toBe(CAVEAT);
    expect(runtimeCaveat({ ...r, read_only: false })).toBe("");
    expect(runtimeCaveat({ ...r, runtimes: ["claude"] })).toBe("");
    expect(runtimeCaveat({ ...r, read_only: null })).toBe("");
    expect(runtimeCaveat({ ...r, read_only: true, runtime: "antigravity", runtimes: ["antigravity"] })).toBe(CAVEAT);
    expect(runtimeCaveat({ ...r, tier: "lead", read_only: null, runtime: "antigravity", runtimes: ["antigravity"] })).toBe(CAVEAT); // the lead is read-only by default
    expect(runtimeCaveat({ ...r, tier: "lead", read_only: false, runtime: "antigravity", runtimes: ["antigravity"] })).toBe("");
    expect(runtimeCaveat({ ...r, tier: "lead", runtime: "claude", runtimes: ["claude"] })).toBe("");
    expect(runtimeCaveat({ ...r, tier: "coordinator", runtime: "antigravity", runtimes: ["antigravity"] })).toBe(COORD_AGY);
    const plans = (enabled: boolean) => [{ runtime: "claude" as const, enabled: true }, { runtime: "antigravity" as const, enabled }];
    expect(runtimeCaveat({ ...r, tier: "lead", agents: plans(true) })).toBe(CAVEAT);
    expect(runtimeCaveat({ ...r, tier: "lead", agents: plans(false) })).toBe("");
  });

  it("suggests agy's models and leaves empty to agy", () => {
    expect(COMMON_MODELS.antigravity.length).toBeGreaterThan(0);
    expect(COMMON_MODELS.antigravity.every((m) => validModel(m.id) && m.id.startsWith("gemini-"))).toBe(true);
    expect(modelSuggestions([], "antigravity")[0]).toBe("gemini-4-neon-high");
    expect(modelSuggestions([{ tier: "member", runtime: "antigravity", model: "my-model" }], "antigravity")[0]).toBe("my-model");
    expect(modelSuggestions([], "claude")).not.toContain("gemini-4-neon-high");
    expect(modelName("gemini-4-neon-high")).toBe("Gemini 4 Neon (high)");
    expect(emptyRoleModel("antigravity")).toBe("留空 = 默认");
  });

  it("shows its node state", () => {
    expect(runtimeLine("antigravity", { cli: "", auth: "none", installed: false })).toEqual({ ver: "未安装", login: "安装 agy 后运行 agy acp --login 登录", ok: false });
    expect(runtimeLine("antigravity", { cli: "1.5.14", auth: "oauth", installed: true }).ok).toBe(true);
    expect(runtimeLine("antigravity", { cli: "1.5.14", auth: "oauth" })).toEqual({ ver: "1.5.14", login: "已登录", ok: true });
    expect(runtimeLine("antigravity", { cli: "1.5.14", auth: "none" })).toEqual({ ver: "1.5.14", login: "未登录 · 用节点的 agy HOME 运行 agy acp --login，登录后点重新检测", ok: false });
    expect(runtimeLine("antigravity", { cli: "1.5.14" }).login).toBe("未登录 · 用节点的 agy HOME 运行 agy acp --login，登录后点重新检测");
    expect(runtimeLine("codex", { cli: "0.1", auth: "none" }).login).toBe("未登录");
    expect(runtimeLine("antigravity", { cli: "1.5.14", auth: "api_key" }).login).toBe("已配置 API Key");
    expect(runtimeLine("antigravity", { cli: "1.5.14", auth: "adc" }).login).toBe("已配置 ADC 凭证");
  });

  it("is named everywhere a runtime is shown", () => {
    expect(RUNTIME_LABEL.antigravity).toBe("Antigravity");
    expect(promptOnly({ tier: "member", runtime: "antigravity" })).toBe(true);
  });
});

describe("antigravity on the node card", () => {
  const at = new Date().toISOString();
  const cli = (runtime: string, auth: string, installed = true) => ({ runtime, installed, auth, expired: false, checked_at: at, updated_at: at, ready: installed && auth !== "none" && auth !== "unknown", ...(installed ? { version: "1.5.14" } : {}) });

  it("shows a new daemon's report once, with the Google login wording", () => {
    const rows = cliRows({ runtimes: { antigravity: { cli: "1.5.14", auth: "oauth" } }, clis: [cli("claude", "subscription"), cli("antigravity", "subscription")], runtime_status: true, online: true } as never);
    expect(rows.map((r) => [r.key, r.label, r.login, r.tone])).toEqual([["claude", "Claude Code", "已登录（订阅）", "ok"], ["antigravity", "Antigravity", "已登录（Google 账号）", "ok"]]);
    const off = cliRows({ runtimes: {}, clis: [cli("antigravity", "none")], runtime_status: true, online: true } as never);
    expect(off.map((r) => [r.login, r.tone])).toEqual([["未登录", "warn"]]);
    const missing = cliRows({ runtimes: {}, clis: [cli("antigravity", "unknown", false)], runtime_status: true, online: true } as never);
    expect(missing.map((r) => [r.ver, r.login])).toEqual([["未安装", "安装 agy 后运行 agy acp --login 登录"]]);
    const old = cliRows({ runtimes: {}, clis: [{ ...cli("antigravity", "unknown"), version: "1.5.10", error: "outdated: agy 1.5.10 版本过低（最低 1.5.14）：…" }], runtime_status: true, online: true } as never);
    expect(old.map((r) => [r.ver, r.login, r.tone, r.error])).toEqual([["1.5.10", "版本过低，需要升级", "warn", "outdated: agy 1.5.10 版本过低（最低 1.5.14）：…"]]);
  });

  it("keeps hello for a daemon without reports, and no Antigravity box when hello lacks it", () => {
    const keys = (runtimes: object) => cliRows({ runtimes, clis: [], runtime_status: false, online: true } as never).map((r) => r.key);
    expect(keys({ claude: { cli: "2.1", auth: "subscription" } })).toEqual(["claude", "codex"]);
    expect(keys({ claude: { cli: "2.1", auth: "subscription" }, antigravity: { cli: "1.5.14", auth: "oauth" } })).toEqual(["claude", "codex", "antigravity"]);
  });

  it("shows the model groups' quota of a Google account login", () => {
    const info = { cli: "1.5.20", auth: "subscription" };
    const usage = { auth: "subscription", status: "ok", fetched_at: new Date().toISOString(), received_at: new Date().toISOString(), windows: [
      { key: "five_hour_model", label: "Gemini", used_percent: 60, window_minutes: 300, resets_at: null },
      { key: "weekly_model", label: "Claude/GPT", used_percent: 97, window_minutes: 10080, resets_at: null },
    ] } as never;
    const v = usageView("antigravity", info, usage, { online: true });
    expect(v?.kind === "windows" && v.rows.map((r) => [r.label, r.pct])).toEqual([["5 小时 Gemini", 60], ["每周 Claude/GPT", 97]]);
    // An API key / ADC login has no quota; an older daemon that reports only Claude / Codex shows nothing, not "loading".
    expect(usageView("antigravity", { cli: "1.5.20", auth: "api_key" }, usage, { online: true })).toBeNull();
    expect(usageView("antigravity", info, undefined, { online: true, usage: { claude: usage } })).toBeNull();
    expect(usageView("antigravity", info, undefined, { online: true })).toEqual({ kind: "pending" });
  });
});
