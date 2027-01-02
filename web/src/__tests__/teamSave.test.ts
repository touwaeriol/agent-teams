// @vitest-environment jsdom
// 团队岗位 (#131, #157): the list + detail page edits one draft (roles and the team default) saved by the floating
// bar in one PUT. Untouched, the draft is the server's and no bar shows (opening roles writes nothing); a refetch
// never overwrites edits; the compaction threshold (typed as 256k / 1.2M), its inheritance, range check and
// over-the-window warning; per-agent effort; the server's problems on their role; an edit of each kind reaching the PUT.
import { focusManager, QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import ElementPlus, { ElRadioGroup, ElSelect } from "element-plus";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { RoleDefaults, RoleView } from "@/api/views";
import { newRole, roleErrors } from "@/lib/roles";
import Team from "@/pages/settings/Team.vue";
import AgentPlanList from "@/pages/settings/team/AgentPlanList.vue";
import BuiltinToolsField from "@/pages/settings/team/BuiltinToolsField.vue";
import PermissionField from "@/pages/settings/team/PermissionField.vue";
import RoleDetail from "@/pages/settings/team/RoleDetail.vue";
import RoleModelSelect from "@/pages/settings/team/RoleModelSelect.vue";
import ToggleChip from "@/pages/settings/team/ToggleChip.vue";

const base = newRole([], "#4C7BD0");
const claude = (model = "") => ({ id: "claude", runtime: "claude" as const, model, node_ids: [], enabled: true });
// Shaped like production's GET /api/roles before #157 (no compact_at_tokens, no agent effort), names and ids made up.
const strip = ({ compact_at_tokens: _c, ...r }: RoleView) => r as RoleView;
const ROLES: RoleView[] = [
  strip({ ...base, id: "ro_c", tier: "coordinator", role: "coordinator", title: "项目统筹", agents: [claude()], platform_only: true, sort: 0, compact_focus: "" }),
  strip({ ...base, id: "ro_l", tier: "lead", role: "lead", title: "组长", agents: [claude()], read_only: false, sort: 1, effort: "high", compact_focus: "" }),
  { ...base, id: "ro_d", role: "dev", title: "工程师", agents: [claude("claude-opus-5-5"), { id: "codex", runtime: "codex", model: "gpt-5.5", node_ids: [], enabled: true }], read_only: false, sort: 2, effort: "xhigh", compact_at_tokens: 256000 },
  strip({ ...base, id: "ro_r", role: "reviewer", title: "审查员", agents: [claude("claude-sonnet-5-5"), { id: "agy", runtime: "antigravity", model: "", node_ids: [], enabled: true }], read_only: true, sort: 3 }),
];
const WINDOWS = { "claude-opus-5-6": 1_000_000, "claude-opus-5-5": 1_000_000, "claude-sonnet-5-5": 200_000, "gpt-5.5": 400_000 };

type Body = { roles: RoleView[]; defaults: RoleDefaults };
type Call = { method: string; path: string; body?: Body };
const calls: Call[] = [];
let roles: RoleView[];
let defaults: RoleDefaults | undefined;
let warnings: { role: string; message: string }[];
let putFails: { path: string; message: string }[] | null;

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const GET: Record<string, () => unknown> = {
  "/api/roles": () => ({ roles: structuredClone(roles), defaults, context_windows: WINDOWS, warnings, runtimes: [] }),
  "/api/skills": () => ({ skills: [{ name: "pdf", description: "", icon: "", builtin: false }] }),
  "/api/mcp-servers": () => ({ servers: [{ name: "github", description: "", icon: "", read_only: false }] }),
  "/api/servers": () => [{ id: "s1", name: "prod", host: "h", port: 22, username: "root" }],
  "/api/nodes": () => [{ id: "n1", name: "n1", online: true, isolation: "agent_user", clis: [] }],
};
function stub() {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const path = new URL(req.url).pathname;
    if (req.method !== "PUT") {
      calls.push({ method: req.method, path });
      return json(GET[path]?.() ?? {});
    }
    const body = (await req.json()) as Body;
    calls.push({ method: "PUT", path, body });
    if (putFails) return json({ title: "Unprocessable Entity", detail: "岗位模板有问题", fields: putFails }, 422);
    return json({ roles: body.roles.map((r, i) => ({ ...r, id: r.id || `ro_new${i}` })), defaults: body.defaults, context_windows: WINDOWS, warnings: [], runtimes: [] });
  });
}

const routes = [{ path: "/team", component: Team }, { path: "/other", component: { template: "<p>other</p>" } }];
async function page(client = new QueryClient({ defaultOptions: { queries: { retry: false } } })) {
  const router = createRouter({ history: createMemoryHistory(), routes });
  await router.push("/team");
  const w = mount({ template: "<router-view />" }, { global: { plugins: [[VueQueryPlugin, { queryClient: client }], ElementPlus, router] as never[] }, attachTo: document.body });
  await flushPromises();
  return { w, router };
}
const puts = () => calls.filter((c) => c.method === "PUT");
const sent = () => puts().at(-1)!.body!;
const putRole = (role: string) => sent().roles.find((r) => r.role === role)!;
const bar = () => document.body.querySelector<HTMLElement>("[data-unsaved]");
const barButton = (label: string) => [...bar()!.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === label)!;
async function saveNow() {
  expect(barButton("保存").disabled).toBe(false);
  barButton("保存").click();
  await flushPromises();
}
/** Opens the role from the list; its detail panel. */
async function open(w: VueWrapper, key: string) {
  await w.get(`[data-role-row='${key}']`).trigger("click");
  await flushPromises();
  return w.getComponent(RoleDetail);
}
async function type(el: Element, v: string) {
  const input = el.matches("input, textarea") ? (el as HTMLInputElement) : el.querySelector<HTMLInputElement>("input, textarea")!;
  input.value = v;
  input.dispatchEvent(new Event("input"));
  await flushPromises();
}
const threshold = (w: VueWrapper) => w.get("[data-compact-field] [data-token-input]").element;
const teamDefault = (w: VueWrapper) => w.get("[data-team-defaults] [data-token-input]").element;

// Mounting the whole page cold takes about 5 s under load, right at vitest's default limit.
vi.setConfig({ testTimeout: 15_000 });

beforeEach(() => {
  document.cookie = "agent_teams_csrf=tok";
  calls.length = 0;
  roles = structuredClone(ROLES);
  defaults = undefined;
  warnings = [];
  putFails = null;
});
afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});
enableAutoUnmount(afterEach);

describe("roleErrors", () => {
  it("puts each problem on its role, its agents' on their rows (not here), the rest on top", () => {
    const out = roleErrors([
      { path: "roles[2].compact_at_tokens", message: "压缩阈值至少 100000" },
      { path: "roles[2].look.outfit", message: "没有这种服装" },
      { path: "roles[0].skills[1]", message: "没有这个技能" },
      { path: "roles[3].agents[0].model", message: "模型格式不对" },
      { path: "roles", message: "需要恰好一个组长" },
      { message: "无路径" },
    ]);
    expect([...out.roles.entries()]).toEqual([
      [2, ["压缩阈值至少 100000", "没有这种服装"]],
      [0, ["没有这个技能"]],
    ]);
    expect(out.other).toEqual(["需要恰好一个组长", "无路径"]);
  });
});

describe("an untouched draft", () => {
  it("is the server's: no save bar after loading, nor after opening every role (nothing is written back)", async () => {
    stub();
    const { w } = await page();
    expect(bar()).toBeNull();
    for (const r of ROLES) {
      await open(w, r.role);
      expect(bar(), r.role).toBeNull();
    }
    expect(w.findAll("[data-role-changed]")).toHaveLength(0);
    expect(puts()).toHaveLength(0);
  });

  it("shows each role's look in its row, its tier's scheduling tag and its plans, never as an ordered chain", async () => {
    stub();
    const { w } = await page();
    await open(w, "dev"); // narrow list beside the panel
    await w.get("[data-role-detail] button[aria-label='关闭']").trigger("click");
    await flushPromises();
    for (const r of ROLES) expect(w.find(`[data-role-row='${r.role}'] [data-role-avatar] svg`).exists(), r.role).toBe(true);
    expect(w.get("[data-role-row='dev'] [data-schedule-mode]").text()).toBe("均衡");
    expect(w.get("[data-role-row='lead'] [data-schedule-mode]").text()).toBe("均衡·可切换");
    expect(w.get("[data-role-row='coordinator'] [data-schedule-mode]").text()).toBe("项目选定");
    expect(w.get("[data-role-row='dev']").text()).toContain("claude·opus-5-5codex·gpt-5.5");
    expect(w.get("[data-role-list]").text()).not.toMatch(/→|按顺序/);
  });

  it("follows the server while it has no edits", async () => {
    stub();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const { w } = await page(client);
    roles[2]!.title = "别处改的";
    defaults = { compact_at_tokens: 600000 };
    await client.refetchQueries();
    await flushPromises();
    expect(w.text()).toContain("别处改的");
    expect(w.get("[data-role-row='lead'] [data-role-threshold]").text()).toContain("继承 600k");
    expect(bar()).toBeNull();
  });

  it("keeps its edits when /api/roles is refetched with a different body", async () => {
    stub();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 0, refetchOnWindowFocus: true } } });
    const { w } = await page(client);
    await type((await open(w, "dev")).get("input").element, "工程师X");
    warnings = [{ role: "工程师", message: "node offline" }];
    const gets = calls.filter((c) => c.path === "/api/roles").length;
    focusManager.setFocused(false);
    focusManager.setFocused(true); // the user comes back to the tab
    await flushPromises();
    expect(calls.filter((c) => c.path === "/api/roles").length).toBeGreaterThan(gets);
    expect(document.body.textContent).toContain("node offline");
    expect(document.body.textContent).toContain("工程师X");
    expect(barButton("保存").disabled).toBe(false);
  });
});

describe("the floating save bar", () => {
  it("counts the edited roles, marks them in the list, saves roles and the team default in one PUT and starts again from its answer", async () => {
    stub();
    const { w } = await page();
    await type((await open(w, "lead")).get("input").element, "组长X");
    await type(teamDefault(w), "500k");
    expect(bar()!.textContent).toContain("有未保存的更改 · 1 个岗位");
    expect(w.findAll("[data-role-changed]").map((e) => e.element.closest("[data-role-row]")?.getAttribute("data-role-row"))).toEqual(["lead"]);
    await saveNow();
    expect(puts()).toHaveLength(1);
    expect(sent().defaults).toEqual({ compact_at_tokens: 500000 });
    expect(putRole("lead").title).toBe("组长X");
    expect(sent().roles.map((r) => [r.role, r.sort])).toEqual([["coordinator", 0], ["lead", 1], ["dev", 2], ["reviewer", 3]]);
    expect(bar()).toBeNull();
    expect(w.get("[data-role-row='coordinator'] [data-role-threshold]").text()).toContain("继承 500k");
  });

  it("discards back to the server's state", async () => {
    stub();
    const { w } = await page();
    await type((await open(w, "lead")).get("input").element, "组长X");
    await type(teamDefault(w), "1M");
    barButton("放弃").click();
    await flushPromises();
    expect(bar()).toBeNull();
    expect(document.body.textContent).not.toContain("组长X");
    expect((teamDefault(w) as HTMLInputElement).value).toBe("");
    expect(puts()).toHaveLength(0);
  });

  it("asks before leaving the page with edits", async () => {
    stub();
    const { w, router } = await page();
    await (await open(w, "coordinator")).findAllComponents(ToggleChip).find((c) => c.text().includes("pdf"))!.trigger("click");
    await flushPromises();
    expect(bar()).not.toBeNull();
    await router.push("/other");
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/team");
    const dialog = document.body.querySelector("[role=alertdialog]")!;
    expect(dialog.textContent).toContain("放弃未保存的更改？");
    [...dialog.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("放弃更改"))!.click();
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/other");
  });
});

describe("the compaction threshold", () => {
  it("shows inherited, overridden and over-the-window thresholds in the list", async () => {
    defaults = { compact_at_tokens: 500000 };
    roles[1]!.compact_at_tokens = 1_200_000;
    stub();
    const { w } = await page();
    const cell = (k: string) => w.get(`[data-role-row='${k}'] [data-role-threshold]`).text();
    expect(cell("coordinator")).toContain("继承 500k");
    expect(cell("dev")).toContain("256k");
    expect(cell("dev")).toContain("已覆盖");
    expect(cell("lead")).toContain("1.2M ⚠"); // above opus's 1M
    expect(cell("reviewer")).toContain("继承 500k ⚠"); // above sonnet's 200k
  });

  it("takes 256k / 1.2M / 600000 as typed and PUTs the tokens", async () => {
    stub();
    const { w } = await page();
    await open(w, "reviewer");
    expect(w.get("[data-compact-inherit]").text()).toBe("继承：各 runtime 默认（团队默认）");
    await type(threshold(w), "1.2M");
    expect(w.find("[data-compact-problem]").exists()).toBe(false);
    await saveNow();
    expect(putRole("reviewer").compact_at_tokens).toBe(1_200_000);
    expect(sent().defaults).toEqual({ compact_at_tokens: null });
  });

  it.each([
    ["50k", "压缩阈值要在 100k 到 10M 之间"],
    ["11M", "压缩阈值要在 100k 到 10M 之间"],
    ["25万", "写成 256k、1.2M 或 600000 这样的 token 数"],
  ])("refuses %s next to the field and keeps 保存 off", async (v, why) => {
    stub();
    const { w } = await page();
    await open(w, "dev");
    await type(threshold(w), v);
    expect(w.get("[data-compact-problem]").text()).toBe(why);
    expect(barButton("保存").disabled).toBe(true);
    expect(w.get("[data-problems]").text()).toContain(`工程师 的压缩阈值：${why}`);
  });

  it("refuses a team default out of range", async () => {
    stub();
    const { w } = await page();
    await type(teamDefault(w), "90000");
    expect(w.get("[data-team-defaults] [role=alert]").text()).toBe("压缩阈值要在 100k 到 10M 之间");
    expect(barButton("保存").disabled).toBe(true);
  });

  it("warns, never blocks, when the threshold is above a model's window; Antigravity is marked builtin", async () => {
    stub();
    const { w } = await page();
    await open(w, "reviewer");
    await type(threshold(w), "300k");
    expect(w.get("[data-compact-over]").text()).toContain("超过了方案 1 模型 claude-sonnet-5-5 的上下文长度 200k");
    expect(w.findAll("[data-compact-row] [data-compact-state]").map((b) => b.attributes("data-compact-state"))).toEqual(["over", "builtin"]);
    await saveNow();
    expect(putRole("reviewer").compact_at_tokens).toBe(300000);
  });

  it("恢复继承 clears the role's own threshold", async () => {
    defaults = { compact_at_tokens: 500000 };
    stub();
    const { w } = await page();
    await open(w, "dev");
    expect(w.get("[data-compact-field]").text()).toContain("团队默认 500k");
    await w.get("[data-compact-reset]").trigger("click");
    await flushPromises();
    expect(w.get("[data-compact-inherit]").text()).toBe("继承：500k（团队默认）");
    await saveNow();
    expect(putRole("dev").compact_at_tokens).toBeNull();
  });
});

describe("per-agent effort", () => {
  it("shows the role's effort as the placeholder without writing it, and saves an agent's own pick", async () => {
    stub();
    const { w } = await page();
    const d = await open(w, "dev");
    const efforts = d.findAll("[data-agent-effort]");
    expect(efforts).toHaveLength(1); // Codex takes none (the server refuses roles[i].agents[j].effort): its effort goes with the model
    expect(d.findAll("[data-agent-no-effort]")).toHaveLength(1);
    expect(efforts[0]!.text()).toContain("继承 超高");
    expect(bar()).toBeNull();
    efforts[0]!.findComponent(ElSelect).vm.$emit("update:modelValue", "low");
    await flushPromises();
    await saveNow();
    expect(putRole("dev").agents!.map((a) => a.effort)).toEqual(["low", undefined]);
    expect(putRole("dev").effort).toBe("xhigh"); // the role's own stays as the fallback
  });
});

describe("a 422 from PUT /api/roles", () => {
  it("toasts and puts each role's problems on its detail and row, the rest on top", async () => {
    putFails = [
      { path: "roles[2].compact_at_tokens", message: "压缩阈值至少 100000" },
      { path: "roles", message: "需要恰好一个组长（lead）岗位" },
    ];
    stub();
    const { w } = await page();
    await type((await open(w, "dev")).get("input").element, "工程师X");
    await saveNow();
    await vi.waitFor(() => expect(document.body.querySelector(".el-message")?.textContent).toContain("岗位模板有问题"));
    expect(w.get("[data-role-errors]").text()).toContain("压缩阈值至少 100000");
    expect(document.body.querySelector("[data-save-errors]")!.textContent).toContain("需要恰好一个组长");
    await open(w, "lead");
    expect(w.find("[data-role-errors]").exists()).toBe(false);
    // Any further edit clears them (they might point at another role now).
    await type(w.get("[data-role-detail] input").element, "组长X");
    expect(document.body.querySelector("[data-role-errors], [data-save-errors]")).toBeNull();
  });
});

describe("an edit of each kind on each tier reaches the PUT body", () => {
  type Detail = Awaited<ReturnType<typeof open>>;
  type Edit = [string, string, (d: Detail) => Promise<unknown> | void, (r: RoleView) => void];
  const chip = (name: string) => (d: Detail) => d.findAllComponents(ToggleChip).find((c) => c.text().includes(name))!.trigger("click");
  const toggle = (sw: string) => (d: Detail) => d.get(`[data-switch='${sw}'] .el-switch`).trigger("click");
  const emitTo = (find: (d: Detail) => VueWrapper, value: unknown) => (d: Detail) => find(d).vm.$emit("update:modelValue", value);
  const edits: Edit[] = [
    ["coordinator", "agent 模型", emitTo((d) => d.findComponent(RoleModelSelect), "claude-opus-5-5"), (r) => expect(r.agents![0]!.model).toBe("claude-opus-5-5")],
    ["coordinator", "只用平台工具", toggle("platform_only"), (r) => expect(r.platform_only).toBe(false)],
    ["lead", "技能", chip("pdf"), (r) => expect(r.skills).toEqual(["pdf"])],
    ["lead", "只读", toggle("read_only"), (r) => expect(r.read_only).toBe(true)],
    ["dev", "agent 方案", emitTo((d) => d.findComponent(AgentPlanList).findComponent(ElSelect), "codex"), (r) => expect(r.agents![0]).toMatchObject({ runtime: "codex", model: "" })],
    ["dev", "MCP", chip("github"), (r) => expect(r.mcp_servers).toEqual(["github"])],
    ["dev", "权限模式", emitTo((d) => d.findComponent(PermissionField).findComponent(ElSelect), "ask"), (r) => expect(r.permission_mode).toBe("ask")],
    ["dev", "内置工具三态", emitTo((d) => d.findComponent(BuiltinToolsField).findComponent(ElRadioGroup), "deny"), (r) => expect(r.builtin_tools?.mode).toBe("deny")],
    ["dev", "最多回合数", (d) => type(d.get("[data-section='advanced'] input").element, "40"), (r) => expect(r.max_turns).toBe(40)],
    ["dev", "压缩时保留", (d) => type(d.get("[data-section='advanced'] textarea").element, "保留分支"), (r) => expect(r.compact_focus).toBe("保留分支")],
    ["reviewer", "服务器", chip("prod"), (r) => expect(r.servers).toEqual(["prod"])],
    ["reviewer", "只读", toggle("read_only"), (r) => expect(r.read_only).toBe(false)],
  ];

  it.each(edits)("%s: %s", async (key, _, edit, check) => {
    stub();
    const { w } = await page();
    await edit(await open(w, key));
    await flushPromises();
    await saveNow();
    expect(puts()).toHaveLength(1);
    check(putRole(key));
  });
});
