// @vitest-environment jsdom
// 内置工具 (#96): the three modes, the names grouped by the role's runtimes, the support badges
// from the server's capability table and the fixed-limits note of read-only / coordinating roles.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, ref, type Component } from "vue";
import type { RoleView, RuntimeInfo } from "@/api/views";
import { builtinTools, hiddenTools, noNativeSkills, switchMode, toggleTool, toolGroups } from "@/lib/builtinTools";
import { newRole } from "@/lib/roles";
import AgentPlanList from "@/pages/settings/team/AgentPlanList.vue";
import BuiltinToolsField from "@/pages/settings/team/BuiltinToolsField.vue";

const CAPS: RuntimeInfo[] = [
  { id: "claude", title: "Claude", builtin_tools: "full", native_skills: true, tool_names: ["Read", "Edit", "WebFetch"] },
  { id: "codex", title: "Codex", builtin_tools: "features", native_skills: true, tool_names: ["shell_tool", "web_search"] },
  { id: "antigravity", title: "Antigravity", builtin_tools: "none", native_skills: false, tool_names: [] },
];

const agent = (runtime: "claude" | "codex" | "antigravity", enabled = true) => ({ id: "", runtime, model: "", node_ids: [], enabled });
const role = (over: Partial<RoleView> = {}): RoleView => ({ ...newRole([], "#000"), agents: [agent("claude"), agent("codex"), agent("antigravity", false)], ...over });

beforeEach(() => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const path = new URL((input as Request).url).pathname;
    const body = path.endsWith("/api/roles") ? { roles: [], warnings: [], runtimes: CAPS } : [];
    return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
  });
});
afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});
enableAutoUnmount(afterEach);

async function mountModel(c: Component, start: RoleView) {
  const value = ref<RoleView>(start);
  const Host = defineComponent(() => () => h(c, { modelValue: value.value, "onUpdate:modelValue": (v: RoleView) => (value.value = v) }));
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const w = mount(Host, { global: { plugins: [[VueQueryPlugin, { queryClient }], ElementPlus] as never[] }, attachTo: document.body });
  await flushPromises();
  return { w, value };
}

describe("builtin tools helpers", () => {
  it("fills the server's defaults and toggles names", () => {
    expect(builtinTools({})).toEqual({ mode: "all", tools: [] });
    expect(builtinTools({ builtin_tools: { tools: null } })).toEqual({ mode: "all", tools: [] });
    expect(toggleTool(["Read"], "Read", true)).toEqual(["Read"]);
    expect(toggleTool(["Read", "Edit"], "Read", false)).toEqual(["Edit"]);
  });

  it("groups by the role's enabled runtimes in order, counting checked names of each", () => {
    const g = toolGroups(role({ builtin_tools: { mode: "allow", tools: ["Edit", "web_search", "WebFetch"] } }), CAPS);
    expect(g.map((x) => [x.info.id, x.checked])).toEqual([
      ["claude", 2],
      ["codex", 1],
    ]);
  });

  it("empties the list between allow and deny, keeps it across all", () => {
    const cur = { mode: "allow" as const, tools: ["Read"] };
    expect(switchMode(cur, "deny", "allow")).toEqual({ mode: "deny", tools: [] });
    expect(switchMode(cur, "all", "allow")).toEqual({ mode: "all", tools: ["Read"] });
    expect(switchMode({ mode: "all", tools: ["Read"] }, "allow", "allow")).toEqual({ mode: "allow", tools: ["Read"] });
    expect(switchMode({ mode: "all", tools: ["Read"] }, "deny", "allow")).toEqual({ mode: "deny", tools: [] });
    expect(switchMode({ mode: "all", tools: ["Read"] }, "deny", "all")).toEqual({ mode: "deny", tools: ["Read"] });
  });

  it("finds names no shown group offers", () => {
    // antigravity is disabled; js_repl belongs to codex (shown); Nope is in no table.
    expect(hiddenTools(role({ builtin_tools: { mode: "allow", tools: ["Read", "web_search", "Nope"] }, agents: [agent("claude")] }), CAPS)).toEqual(["web_search", "Nope"]);
    expect(hiddenTools(role({ builtin_tools: { mode: "allow", tools: ["Read", "web_search"] } }), CAPS)).toEqual([]);
  });

  it("names the runtimes that cannot load skills natively", () => {
    expect(noNativeSkills(role(), CAPS)).toEqual([]);
    expect(noNativeSkills(role({ agents: [agent("claude"), agent("antigravity")] }), CAPS)).toEqual(["Antigravity"]);
  });
});

describe("BuiltinToolsField", () => {
  const pick = async (w: Awaited<ReturnType<typeof mountModel>>["w"], mode: string) => {
    await w.get(`[data-mode=${mode}] input`).setValue(true);
    await flushPromises();
  };

  it("defaults to all on with no tool list", async () => {
    const { w } = await mountModel(BuiltinToolsField, role());
    expect(w.get("[data-mode=all] input").element).toHaveProperty("checked", true);
    expect(w.get("[data-mode-hint]").text()).toContain("全部内置工具");
    expect(w.find("[data-tool-group]").exists()).toBe(false);
  });

  it("switches between the three modes: all keeps the list, allow ↔ deny empties it", async () => {
    const { w, value } = await mountModel(BuiltinToolsField, role());
    await pick(w, "allow");
    expect(value.value.builtin_tools).toEqual({ mode: "allow", tools: [] });
    expect(w.get("[data-mode-hint]").text()).toContain("TodoWrite、AskUserQuestion、计划工具、Skill");
    expect(w.get("[data-mode-hint]").text()).toContain("一个都不勾就只给这些必需工具");
    await w.get("[data-tool-group=claude] button").trigger("click");
    expect(value.value.builtin_tools).toEqual({ mode: "allow", tools: ["Read"] });
    await pick(w, "all");
    expect(value.value.builtin_tools).toEqual({ mode: "all", tools: ["Read"] });
    expect(w.find("[data-tool-group]").exists()).toBe(false);
    await pick(w, "allow");
    expect(value.value.builtin_tools).toEqual({ mode: "allow", tools: ["Read"] });
    await pick(w, "deny");
    expect(value.value.builtin_tools).toEqual({ mode: "deny", tools: [] });
    expect(w.get("[data-mode-hint]").text()).toContain("关掉勾选的工具");
    await w.get("[data-tool-group=codex] button").trigger("click");
    await pick(w, "all");
    await pick(w, "allow");
    expect(value.value.builtin_tools).toEqual({ mode: "allow", tools: [] });
  });

  it("counts names outside the current plans and clears them", async () => {
    const { w, value } = await mountModel(BuiltinToolsField, role({ builtin_tools: { mode: "deny", tools: ["Edit", "Nope", "js_repl"] }, agents: [agent("claude")] }));
    expect(w.get("[data-hidden-tools]").text()).toContain("另有 2 个不在当前方案中的名字");
    await w.get("[data-hidden-tools] button").trigger("click");
    expect(value.value.builtin_tools).toEqual({ mode: "deny", tools: ["Edit"] });
    expect(w.find("[data-hidden-tools]").exists()).toBe(false);
  });

  it("lists names by the role's enabled runtimes with their support badges", async () => {
    const { w } = await mountModel(BuiltinToolsField, role({ builtin_tools: { mode: "deny", tools: ["web_search"] }, agents: [agent("claude"), agent("codex"), agent("antigravity")] }));
    const groups = w.findAll("[data-tool-group]");
    expect(groups.map((g) => g.attributes("data-tool-group"))).toEqual(["claude", "codex", "antigravity"]);
    expect(groups[0]!.findAll("button").map((b) => b.text())).toEqual(["Read", "Edit", "WebFetch"]);
    expect(groups[0]!.text()).toContain("支持");
    expect(groups[1]!.findAll("button").map((b) => [b.text(), b.attributes("aria-pressed")])).toEqual([
      ["shell_tool", "false"],
      ["web_search", "true"],
    ]);
    expect(groups[1]!.text()).toContain("部分支持");
    expect(groups[2]!.findAll("button")).toHaveLength(0);
    expect(groups[2]!.text()).toContain("不支持");
  });

  it("hides runtimes the role has no enabled plan for", async () => {
    const { w } = await mountModel(BuiltinToolsField, role({ builtin_tools: { mode: "allow", tools: [] } }));
    expect(w.findAll("[data-tool-group]").map((g) => g.attributes("data-tool-group"))).toEqual(["claude", "codex"]);
  });

  it("says a runtime with none of its names checked keeps all of them under allow", async () => {
    const { w } = await mountModel(BuiltinToolsField, role({ builtin_tools: { mode: "allow", tools: ["Edit"] } }));
    expect(w.find("[data-tool-group=claude] [data-falls-back]").exists()).toBe(false);
    expect(w.find("[data-tool-group=codex] [data-falls-back]").exists()).toBe(true);
  });

  it("notes the fixed limits of read-only and platform-only roles, whatever their tier", async () => {
    for (const over of [{}, { tier: "lead" as const, read_only: false }, { tier: "coordinator" as const, platform_only: false }]) {
      const { w } = await mountModel(BuiltinToolsField, role(over));
      expect(w.find("[data-fixed-limits]").exists()).toBe(false);
    }
    for (const over of [{ read_only: true }, { tier: "lead" as const, read_only: true }, { tier: "coordinator" as const, platform_only: true }, { platform_only: true }]) {
      const { w } = await mountModel(BuiltinToolsField, role(over));
      expect(w.get("[data-fixed-limits]").text()).toContain("只读或只用平台工具的限制优先，勾选写工具无效");
    }
  });
});

describe("AgentPlanList support badges", () => {
  it("shows each plan's support level from the capability table", async () => {
    const r = role({ agents: [agent("claude"), agent("codex"), agent("antigravity")] });
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(AgentPlanList, { props: { role: r }, global: { plugins: [[VueQueryPlugin, { queryClient }], ElementPlus] as never[] }, attachTo: document.body });
    await flushPromises();
    expect(w.findAll("[data-builtin-support]").map((b) => b.text())).toEqual(["内置工具：支持", "内置工具：部分支持", "内置工具：不支持"]);
  });
});
