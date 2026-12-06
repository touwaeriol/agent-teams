// @vitest-environment jsdom
// 团队岗位 编辑 → 确定 → 保存 (#131): server-valid numbers the browser's step check used to block
// silently, a refetch no longer overwrites the draft, the floating save bar, the server's problems on
// their role's card, and an edit of each kind on each tier reaching the PUT body.
import { focusManager, QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import ElementPlus, { ElRadioGroup, ElSelect } from "element-plus";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { RoleView } from "@/api/views";
import { newRole, roleErrors } from "@/lib/roles";
import Team from "@/pages/settings/Team.vue";
import AgentPlanList from "@/pages/settings/team/AgentPlanList.vue";
import BuiltinToolsField from "@/pages/settings/team/BuiltinToolsField.vue";
import PermissionField from "@/pages/settings/team/PermissionField.vue";
import RoleCard from "@/pages/settings/team/RoleCard.vue";
import RoleModelSelect from "@/pages/settings/team/RoleModelSelect.vue";
import ToggleChip from "@/pages/settings/team/ToggleChip.vue";

const base = newRole([], "#4C7BD0");
const claude = (model = "") => ({ id: "claude", runtime: "claude" as const, model, node_ids: [], enabled: true });
// Shaped like production's GET /api/roles, names and ids made up.
const ROLES: RoleView[] = [
  { ...base, id: "ro_c", tier: "coordinator", role: "coordinator", title: "项目统筹", agents: [claude()], platform_only: true, sort: 0, context_limit: 600000, compact_in_task_pct: 70, compact_between_pct: null, clear_after_tasks: null, compact_focus: "" },
  { ...base, id: "ro_l", tier: "lead", role: "lead", title: "组长", agents: [claude()], read_only: false, sort: 1, context_limit: 600000, compact_in_task_pct: 70, compact_between_pct: null, clear_after_tasks: null, compact_focus: "" },
  { ...base, id: "ro_d", role: "dev", title: "工程师", agents: [claude("claude-opus-5-5")], read_only: false, sort: 2, context_limit: 600000 },
  { ...base, id: "ro_r", role: "reviewer", title: "审查员", agents: [claude("claude-opus-5-5")], read_only: true, sort: 3, context_limit: 300000 },
];

type Call = { method: string; path: string; body?: { roles: RoleView[] } };
const calls: Call[] = [];
let roles: RoleView[];
let warnings: { role: string; message: string }[];
let putFails: { path: string; message: string }[] | null;

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const GET: Record<string, () => unknown> = {
  "/api/roles": () => ({ roles: structuredClone(roles), warnings, runtimes: [] }),
  "/api/skills": () => ({ skills: [{ name: "pdf", description: "", icon: "", builtin: false }] }),
  "/api/mcp-servers": () => ({ servers: [{ name: "github", description: "", icon: "", read_only: false }] }),
  "/api/servers": () => [{ id: "s1", name: "prod", host: "h", port: 22, username: "root" }],
  "/api/nodes": () => [],
};
function stub() {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const path = new URL(req.url).pathname;
    if (req.method !== "PUT") {
      calls.push({ method: req.method, path });
      return json(GET[path]?.() ?? {});
    }
    const body = (await req.json()) as { roles: RoleView[] };
    calls.push({ method: "PUT", path, body });
    if (putFails) return json({ title: "Unprocessable Entity", detail: "岗位模板有问题", fields: putFails }, 422);
    return json({ roles: body.roles.map((r, i) => ({ ...r, id: r.id || `ro_new${i}` })), warnings: [], runtimes: [] });
  });
}

function page(client = new QueryClient({ defaultOptions: { queries: { retry: false } } })) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { template: "<div/>" } }] });
  return mount(Team, { global: { plugins: [[VueQueryPlugin, { queryClient: client }], ElementPlus, router] as never[] }, attachTo: document.body });
}
const puts = () => calls.filter((c) => c.method === "PUT");
const putRole = (role: string) => puts().at(-1)!.body!.roles.find((r) => r.role === role)!;
const saveButton = () => [...document.body.querySelectorAll<HTMLButtonElement>("main header button")].find((b) => b.textContent?.trim() === "保存")!;
const bar = () => document.body.querySelector<HTMLElement>("[data-unsaved]");
/** Clicks the card's chip (技能 / MCP / 服务器) named name. */
const chip = (title: string, name: string) => async (w: VueWrapper) => {
  await cardOf(w, title).findAllComponents(ToggleChip).find((c) => c.text().includes(name))!.trigger("click");
};
const cardOf = (w: VueWrapper, title: string) => w.findAllComponents(RoleCard).find((c) => (c.props("role") as RoleView).title === title)!;

async function openDialog(title: string) {
  const card = [...document.body.querySelectorAll("article")].find((a) => a.textContent?.includes(title))!;
  card.querySelector<HTMLElement>("button[aria-label$='的菜单']")!.click();
  await vi.waitFor(() => expect([...document.body.querySelectorAll(".el-dropdown-menu__item")].some((e) => e.textContent?.includes("编辑详情"))).toBe(true));
  [...document.body.querySelectorAll<HTMLElement>(".el-dropdown-menu__item")].filter((e) => e.textContent?.includes("编辑详情")).at(-1)!.click();
  await vi.waitFor(() => expect(document.body.querySelector(".el-dialog form")).not.toBeNull());
  await flushPromises();
  return document.body.querySelector<HTMLFormElement>(".el-dialog form")!;
}
/** The input a Field labels (label text up to the first "（"). */
function field(form: HTMLElement, label: string) {
  const l = [...form.querySelectorAll("label")].find((e) => e.textContent?.trim().startsWith(label))!;
  return document.getElementById(l.htmlFor) as HTMLInputElement;
}
async function type(el: HTMLInputElement, v: string) {
  el.value = v;
  el.dispatchEvent(new Event("input"));
  await flushPromises();
}
const submit = (form: HTMLFormElement) => form.querySelector<HTMLButtonElement>("button[type=submit]")!;
/** 确定 with a real click (the browser's constraint validation runs), then 保存. */
async function confirmAndSave(form: HTMLFormElement) {
  submit(form).click();
  await flushPromises();
  expect(saveButton().disabled).toBe(false);
  saveButton().click();
  await flushPromises();
}

beforeEach(() => {
  document.cookie = "agent_teams_csrf=tok";
  calls.length = 0;
  roles = structuredClone(ROLES);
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
      { path: "roles[2].context_limit", message: "上下文上限至少 100000 token" },
      { path: "roles[2].look.outfit", message: "没有这种服装" },
      { path: "roles[0].skills[1]", message: "没有这个技能" },
      { path: "roles[3].agents[0].model", message: "模型格式不对" },
      { path: "roles", message: "需要恰好一个组长" },
      { message: "无路径" },
    ]);
    expect([...out.roles.entries()]).toEqual([
      [2, ["上下文上限至少 100000 token", "没有这种服装"]],
      [0, ["没有这个技能"]],
    ]);
    expect(out.other).toEqual(["需要恰好一个组长", "无路径"]);
  });
});

describe("RoleDialog 确定", () => {
  it.each(["256000", "1048576"])("takes a context limit of %s (server-valid, off the old step) and the page PUTs it", async (v) => {
    stub();
    page();
    await flushPromises();
    const form = await openDialog("工程师");
    await type(field(form, "上下文上限"), v);
    expect(submit(form).disabled).toBe(false);
    await confirmAndSave(form);
    expect(puts()).toHaveLength(1);
    expect(putRole("dev").context_limit).toBe(Number(v));
  });

  it("takes a rename of a role that already has an off-step limit saved", async () => {
    roles[2]!.context_limit = 256000;
    stub();
    page();
    await flushPromises();
    const form = await openDialog("工程师");
    await type(field(form, "名称"), "工程师X");
    await confirmAndSave(form);
    expect(putRole("dev")).toMatchObject({ title: "工程师X", context_limit: 256000 });
  });

  it.each([
    ["上下文上限", "50000", "上下文上限至少 100000"],
    ["上下文上限", "25万", "要填整数"],
    ["最多回合数", "0", "最多回合数要是至少 1 的整数"],
    ["最多回合数", "1.5", "最多回合数要是至少 1 的整数"],
  ])("disables 确定 and says why when %s = %s", async (label, v, why) => {
    stub();
    page();
    await flushPromises();
    const form = await openDialog("工程师");
    await type(field(form, label), v);
    expect(submit(form).disabled).toBe(true);
    expect([...form.querySelectorAll("[role=alert]")].map((e) => e.textContent).join()).toContain(why);
    expect(saveButton().disabled).toBe(true);
  });
});

describe("the draft", () => {
  it("keeps its edits when /api/roles is refetched with a different body", async () => {
    stub();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 0, refetchOnWindowFocus: true } } });
    page(client);
    await flushPromises();
    const form = await openDialog("工程师");
    await type(field(form, "名称"), "工程师X");
    submit(form).click();
    await flushPromises();
    warnings = [{ role: "工程师", message: "node offline" }];
    const gets = calls.filter((c) => c.path === "/api/roles").length;
    focusManager.setFocused(false);
    focusManager.setFocused(true); // the user comes back to the tab
    await flushPromises();
    expect(calls.filter((c) => c.path === "/api/roles").length).toBeGreaterThan(gets);
    expect(document.body.textContent).toContain("node offline");
    expect(document.body.textContent).toContain("工程师X");
    expect(saveButton().disabled).toBe(false);
  });

  it("follows the server while it has no edits", async () => {
    stub();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    page(client);
    await flushPromises();
    roles[2]!.title = "别处改的";
    await client.refetchQueries();
    await flushPromises();
    expect(document.body.textContent).toContain("别处改的");
    expect(bar()).toBeNull();
  });

  it("starts again from the PUT's answer once saved", async () => {
    stub();
    const w = page();
    await flushPromises();
    cardOf(w, "工程师").vm.$emit("change", { title: "工程师X" });
    await flushPromises();
    bar()!.querySelector<HTMLButtonElement>(".el-button--primary")!.click();
    await flushPromises();
    const sent = puts().at(-1)!.body!.roles;
    expect(w.findAllComponents(RoleCard).map((c) => c.props("role"))).toEqual(sent.map((r, i) => ({ ...r, id: r.id || `ro_new${i}` })));
    expect(bar()).toBeNull();
    expect(saveButton().disabled).toBe(true);
  });
});

describe("the floating save bar", () => {
  it("shows while there are edits, saves from there and discards back to the server's list", async () => {
    stub();
    const w = page();
    await flushPromises();
    expect(bar()).toBeNull();
    cardOf(w, "组长").vm.$emit("change", { title: "组长X" });
    await flushPromises();
    expect(bar()!.textContent).toContain("有未保存的更改");
    [...bar()!.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "放弃")!.click();
    await flushPromises();
    expect(bar()).toBeNull();
    expect(document.body.textContent).not.toContain("组长X");
    expect(puts()).toHaveLength(0);
  });

  it("asks before leaving the page with edits", async () => {
    stub();
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/team", component: Team }, { path: "/other", component: { template: "<p>other</p>" } }] });
    await router.push("/team");
    const w = mount({ template: "<router-view />" }, { global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], ElementPlus, router] as never[] }, attachTo: document.body });
    await flushPromises();
    const cards = document.body.querySelectorAll("article");
    expect(cards.length).toBe(4);
    await chip("项目统筹", "pdf")(w);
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

describe("a 422 from PUT /api/roles", () => {
  it("toasts and puts each role's problems on its card, the rest on top", async () => {
    putFails = [
      { path: "roles[2].context_limit", message: "上下文上限至少 100000 token" },
      { path: "roles[3].look.outfit", message: "当前办公室布局里没有这种服装：x" },
      { path: "roles", message: "需要恰好一个组长（lead）岗位" },
    ];
    stub();
    const w = page();
    await flushPromises();
    cardOf(w, "工程师").vm.$emit("change", { title: "工程师X" });
    await flushPromises();
    saveButton().click();
    await flushPromises();
    await vi.waitFor(() => expect(document.body.querySelector(".el-message")?.textContent).toContain("岗位模板有问题"));
    const errorsOf = (title: string) => cardOf(w, title).find("[data-role-errors]");
    expect(errorsOf("工程师X").text()).toContain("上下文上限至少 100000 token");
    expect(errorsOf("审查员").text()).toContain("没有这种服装");
    expect(errorsOf("组长").exists()).toBe(false);
    expect(document.body.querySelector("[data-save-errors]")!.textContent).toContain("需要恰好一个组长");
    // Any further edit clears them (they might point at another role now).
    cardOf(w, "组长").vm.$emit("change", { title: "组长X" });
    await flushPromises();
    expect(document.body.querySelector("[data-role-errors], [data-save-errors]")).toBeNull();
  });
});

describe("an edit of each kind on each tier reaches the PUT body", () => {
  type Edit = [string, string, (w: VueWrapper) => Promise<void>, (r: RoleView) => void];
  const onCard = (title: string, find: (card: VueWrapper) => VueWrapper, value: unknown) => async (w: VueWrapper) => {
    find(cardOf(w, title) as VueWrapper).vm.$emit("update:modelValue", value);
  };
  const inDialog = (title: string, act: (form: HTMLFormElement, w: VueWrapper) => void) => async (w: VueWrapper) => {
    const form = await openDialog(title);
    act(form, w);
    await flushPromises();
    submit(form).click();
  };
  const toggle = (sw: string) => (form: HTMLFormElement) => form.querySelector<HTMLElement>(`[data-switch='${sw}'] .el-switch`)!.click();
  const edits: Edit[] = [
    ["项目统筹", "agent 模型", onCard("项目统筹", (c) => c.findComponent(RoleModelSelect), "claude-opus-5-5"), (r) => expect(r.agents![0]!.model).toBe("claude-opus-5-5")],
    ["项目统筹", "只用平台工具", inDialog("项目统筹", toggle("platform_only")), (r) => expect(r.platform_only).toBe(false)],
    ["组长", "技能", chip("组长", "pdf"), (r) => expect(r.skills).toEqual(["pdf"])],
    ["组长", "只读", inDialog("组长", toggle("read_only")), (r) => expect(r.read_only).toBe(true)],
    ["工程师", "agent 方案", onCard("工程师", (c) => c.findComponent(AgentPlanList).findComponent(ElSelect), "codex"), (r) => expect(r.agents![0]).toMatchObject({ runtime: "codex", model: "" })],
    ["工程师", "MCP", chip("工程师", "github"), (r) => expect(r.mcp_servers).toEqual(["github"])],
    ["工程师", "权限模式", onCard("工程师", (c) => c.findComponent(PermissionField).findComponent(ElSelect), "ask"), (r) => expect(r.permission_mode).toBe("ask")],
    [
      "工程师",
      "内置工具三态",
      inDialog("工程师", (_, w) => w.findComponent(BuiltinToolsField).findComponent(ElRadioGroup).vm.$emit("update:modelValue", "deny")),
      (r) => expect(r.builtin_tools?.mode).toBe("deny"),
    ],
    ["审查员", "服务器", chip("审查员", "prod"), (r) => expect(r.servers).toEqual(["prod"])],
    ["审查员", "只读", inDialog("审查员", toggle("read_only")), (r) => expect(r.read_only).toBe(false)],
  ];
  const ROLE_KEY: Record<string, string> = { 项目统筹: "coordinator", 组长: "lead", 工程师: "dev", 审查员: "reviewer" };

  it.each(edits)("%s: %s", async (title, _, edit, check) => {
    stub();
    const w = page();
    await flushPromises();
    await edit(w);
    await flushPromises();
    expect(saveButton().disabled).toBe(false);
    saveButton().click();
    await flushPromises();
    expect(puts()).toHaveLength(1);
    check(putRole(ROLE_KEY[title]!));
  });
});
