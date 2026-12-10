// @vitest-environment jsdom
// Every role is configured alike (#125, now in the detail panel of #157): skills, MCP and servers for every role,
// the read-only and platform-only switches, only the coordinator and the lead cannot be deleted, a note (never a
// block) where a built-in role is given write tools or servers, and every tier may list several agent plans.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { RoleView } from "@/api/views";
import { newRole } from "@/lib/roles";
import { serverNote, toolsRisk } from "@/lib/roleRisk";
import { BUILTIN_LAYOUT } from "@/office";
import RoleDetail from "@/pages/settings/team/RoleDetail.vue";

const base = newRole([], "#111");
const coord: RoleView = { ...base, tier: "coordinator", role: "coordinator", title: "统筹", platform_only: true };
const lead: RoleView = { ...base, tier: "lead", role: "lead", title: "组长", read_only: true };
const dev: RoleView = { ...base, role: "dev", title: "开发" };
const review: RoleView = { ...base, role: "review", title: "审查员", read_only: true };

function stub() {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const path = new URL((input as Request).url).pathname;
    const body = path.endsWith("/servers")
      ? [{ id: "s1", name: "do", host: "h", port: 22, username: "root" }]
      : path.endsWith("/nodes")
        ? [
            { id: "n1", name: "rc-erio", online: true, isolation: "agent_user", clis: [] },
            { id: "n2", name: "cvp", online: true, isolation: "agent_user", clis: [] },
          ]
        : {};
    return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
  });
}
const plugins = () => [[VueQueryPlugin, { queryClient: new QueryClient({ defaultOptions: { queries: { retry: false } } }) }], ElementPlus] as never[];
const detail = (role: RoleView, onChange?: (p: Partial<RoleView>) => void) =>
  mount(RoleDetail, { props: { role, roles: [role], layout: BUILTIN_LAYOUT, defaults: { compact_at_tokens: null }, onChange }, global: { plugins: plugins() }, attachTo: document.body });

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});
enableAutoUnmount(afterEach);

describe("role risk notes", () => {
  it("notes write tools only on a built-in role that has them", () => {
    expect([coord, lead, dev, review].map(toolsRisk)).toEqual(["", "", "", ""]);
    expect(toolsRisk({ ...coord, platform_only: false })).toContain("能直接修改文件");
    expect(toolsRisk({ ...coord, platform_only: false, read_only: true })).toBe("");
    expect(toolsRisk({ ...lead, read_only: false })).toContain("能直接修改文件");
    expect(toolsRisk({ ...dev, platform_only: true })).toBe("");
  });
  it("tells a read-only or platform-only role that it cannot use servers", () => {
    expect(serverNote(review)).toContain("执行不了 ssh");
    expect(serverNote({ ...review, read_only: false })).toBe("");
  });
});

describe("RoleDetail", () => {
  it.each([coord, lead, dev, review])("has every section for $title", async (role) => {
    stub();
    const w = detail(role);
    await flushPromises();
    expect(w.findAll("[data-section]").map((s) => s.attributes("data-section"))).toEqual(["basic", "agents", "compact", "servers", "skills", "mcp", "tools", "permission", "advanced"]);
    expect(w.text()).not.toContain("编制");
    expect(w.text()).not.toContain("上下文上限");
    expect(w.text()).not.toContain("领任务时压缩");
    expect(w.text()).not.toContain("思考强度");
  });

  it("shows the role's look on top (two figures, random, palette), not folded under 高级; the order note says load ties", async () => {
    stub();
    const w = detail(dev);
    await flushPromises();
    expect(w.get("button[aria-label^='颜色 ']").element.closest("[data-section='advanced']")).toBeNull();
    expect(w.get("[data-look-area] [data-look-random]").text()).toBe("随机换一个");
    expect(w.findAll("[data-look-stage] svg")).toHaveLength(2); // dev-1 and dev-2
    expect(w.get("[data-agent-order-note]").text()).toContain("顺序只在负载相同时起作用");
    expect(w.text()).not.toContain("按顺序");
  });

  it("shows the coordinator alone on the stage (one per project)", async () => {
    stub();
    const w = detail(coord);
    await flushPromises();
    expect(w.findAll("[data-look-stage] svg")).toHaveLength(1);
    expect(w.get("[data-look-stage]").text()).toBe("leader");
  });

  it("disables 删除岗位 for the coordinator and the lead, and lets any member (the reviewer too) be deleted", async () => {
    stub();
    for (const role of [coord, lead, dev, review]) {
      const w = detail(role);
      await flushPromises();
      w.get<HTMLElement>("button[aria-label$='的菜单']").element.click();
      await vi.waitFor(() => expect(document.body.querySelector("[data-remove-role]")).not.toBeNull());
      const item = document.body.querySelector<HTMLElement>("[data-remove-role]")!;
      const builtin = role.tier !== "member";
      expect(item.classList.contains("is-disabled"), role.role).toBe(builtin);
      expect(item.getAttribute("title")).toBe(builtin ? "内置岗位不能删除" : null);
      w.unmount();
      document.body.innerHTML = "";
    }
  });

  it("notes a coordinator given write tools or servers, and permission mode appears once it can write", async () => {
    stub();
    const w = detail(coord);
    await flushPromises();
    expect(w.find("[data-risk-tools]").exists()).toBe(false);
    expect(w.find("[data-section='permission'] .el-select").exists()).toBe(false);
    await w.setProps({ role: { ...coord, platform_only: false, servers: ["do"] } });
    expect(w.get("[data-risk-tools]").text()).toBe("打开后这个岗位能直接修改文件、执行命令。");
    expect(w.get("[data-server-note]").text()).toBe("打开后这个岗位能直接登录服务器执行命令。");
    expect(w.find("[data-section='permission'] .el-select").exists()).toBe(true);
  });

  it("emits each switch as a patch of the draft", async () => {
    stub();
    const patches: Partial<RoleView>[] = [];
    const w = detail(lead, (p) => patches.push(p));
    await flushPromises();
    await w.get("[data-switch='read_only'] .el-switch").trigger("click");
    await w.get("[data-switch='can_delegate'] .el-switch").trigger("click");
    expect(patches).toEqual([{ read_only: false }, { can_delegate: true }]);
  });

  it("lists a coordinator's plans with their nodes and adds one", async () => {
    stub();
    const patches: Partial<RoleView>[] = [];
    const w = detail(
      {
        ...coord,
        agents: [
          { id: "a1", runtime: "claude", model: "claude-fable-5-2", node_ids: ["n1"], enabled: true },
          { id: "a2", runtime: "codex", model: "", node_ids: ["n2"], enabled: true },
        ],
      },
      (p) => patches.push(p),
    );
    await flushPromises();
    expect(w.get("[data-agent-count]").text()).toBe("共 2 个方案");
    expect(w.findAll("[data-agent-row]")[0]!.text()).toContain("rc-erio");
    expect(w.findAll("[data-agent-row]")[1]!.text()).toContain("cvp");
    expect(w.text()).toContain("2/2 方案启用");
    await w.findAll("button").find((b) => b.text().includes("添加方案"))!.trigger("click");
    expect(patches.at(-1)?.agents).toHaveLength(3);
  });
});
