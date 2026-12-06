// @vitest-environment jsdom
// Every role is configured alike (#125): skills, MCP and servers on every card, the read-only and
// platform-only switches for every role, only the coordinator and the lead cannot be deleted, and a
// note (never a block) where a built-in role is given write tools or servers.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { RoleView } from "@/api/views";
import { newRole } from "@/lib/roles";
import { serverNote, toolsRisk } from "@/lib/roleRisk";
import { BUILTIN_LAYOUT } from "@/office";
import RoleCard from "@/pages/settings/team/RoleCard.vue";
import RoleDialog from "@/pages/settings/team/RoleDialog.vue";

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
const card = (role: RoleView) => mount(RoleCard, { props: { role, layout: BUILTIN_LAYOUT }, global: { plugins: plugins() }, attachTo: document.body });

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

describe("RoleCard", () => {
  it.each([coord, lead, dev, review])("offers skills, MCP and servers on the $title card", async (role) => {
    stub();
    const w = card(role);
    await flushPromises();
    expect(w.text()).toContain("技能");
    expect(w.text()).toContain("MCP");
    expect(w.text()).toContain("服务器");
    expect(w.text()).not.toContain("编制");
    if (role.tier === "member") expect(w.text()).toContain("按需启动");
  });

  it("disables 删除岗位 for the coordinator and the lead, and lets any member (the reviewer too) be deleted", async () => {
    stub();
    for (const role of [coord, lead, dev, review]) {
      const w = card(role);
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
    const w = card(coord);
    await flushPromises();
    expect(w.find("[data-risk-tools]").exists()).toBe(false);
    expect(w.text()).not.toContain("权限");
    await w.setProps({ role: { ...coord, platform_only: false, servers: ["do"] } });
    expect(w.get("[data-risk-tools]").text()).toBe("打开后这个岗位能直接修改文件、执行命令。");
    expect(w.get("[data-server-note]").text()).toBe("打开后这个岗位能直接登录服务器执行命令。");
    expect(w.text()).toContain("权限");
  });
});

describe("RoleDialog", () => {
  it("shows the read-only and platform-only switches for the lead, which can turn read-only off", async () => {
    stub();
    const saved: RoleView[] = [];
    const w = mount(RoleDialog, { props: { role: lead, open: true, onSave: (r: RoleView) => saved.push(r) }, global: { plugins: plugins() }, attachTo: document.body });
    await flushPromises();
    expect(document.body.textContent).not.toContain("项目编制");
    const sw = (k: string) => document.body.querySelector<HTMLElement>(`[data-switch='${k}'] .el-switch`)!;
    expect(sw("read_only").classList.contains("is-checked")).toBe(true);
    expect(sw("platform_only").classList.contains("is-checked")).toBe(false);
    expect(document.body.querySelector("[data-risk-tools]")).toBeNull();
    sw("read_only").click();
    await flushPromises();
    expect(document.body.querySelector("[data-risk-tools]")?.textContent).toContain("能直接修改文件");
    document.body.querySelector<HTMLFormElement>(".el-dialog form")!.dispatchEvent(new Event("submit"));
    await flushPromises();
    expect(saved[0]?.read_only).toBe(false);
    w.unmount();
  });

  it("lets coordinator and lead add Claude Code + Codex + Antigravity plans with per-plan nodes on both card and RoleDialog", async () => {
    stub();
    // 1. Coordinator card: add plans and show count + node names
    const coordPatches: Partial<RoleView>[] = [];
    const cw = mount(RoleCard, {
      props: {
        role: {
          ...coord,
          agents: [
            { id: "a1", runtime: "claude", model: "claude-fable-5-2", node_ids: ["n1"], enabled: true },
            { id: "a2", runtime: "codex", model: "", node_ids: ["n2"], enabled: true },
          ],
        },
        layout: BUILTIN_LAYOUT,
        onChange: (p: Partial<RoleView>) => coordPatches.push(p),
      },
      global: { plugins: plugins() },
      attachTo: document.body,
    });
    await flushPromises();
    expect(cw.get("[data-agent-count]").text()).toBe("共 2 个方案");
    expect(cw.findAll("[data-agent-row]")).toHaveLength(2);
    expect(cw.findAll("[data-agent-row]")[0]!.text()).toContain("rc-erio");
    expect(cw.findAll("[data-agent-row]")[1]!.text()).toContain("cvp");
    await cw.findAll("button").find((b) => b.text().includes("添加方案"))!.trigger("click");
    expect(coordPatches.at(-1)?.agents).toHaveLength(3);
    cw.unmount();
    document.body.innerHTML = "";

    // 2. Lead RoleDialog: configure Claude Code + Codex + Antigravity and save
    const saved: RoleView[] = [];
    const dw = mount(RoleDialog, {
      props: {
        role: {
          ...lead,
          agents: [
            { id: "a1", runtime: "claude", model: "claude-opus-5-5", node_ids: ["n1"], enabled: true },
            { id: "a2", runtime: "codex", model: "gpt-5.5-codex", node_ids: ["n2"], enabled: true },
          ],
        },
        open: true,
        onSave: (r: RoleView) => saved.push(r),
      },
      global: { plugins: plugins() },
      attachTo: document.body,
    });
    await flushPromises();
    const dialog = document.body.querySelector(".el-dialog")!;
    expect(dialog.querySelector("[data-agent-count]")?.textContent).toBe("共 2 个方案");
    const addBtn = [...dialog.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("添加方案"))!;
    addBtn.click();
    await flushPromises();
    expect(dialog.querySelectorAll("[data-agent-row]")).toHaveLength(3);
    expect(dialog.querySelector("[data-agent-count]")?.textContent).toBe("共 3 个方案");
    const agentInput3 = dialog.querySelector<HTMLInputElement>("input[aria-label='方案 3 的 agent']")!;
    const listbox = document.getElementById(agentInput3.getAttribute("aria-controls")!)!;
    [...listbox.querySelectorAll<HTMLElement>(".el-select-dropdown__item")].find((o) => o.textContent?.includes("Antigravity"))!.click();
    await flushPromises();
    expect(dialog.textContent).toContain("Codex 沙箱");
    dialog.querySelector<HTMLFormElement>("form")!.dispatchEvent(new Event("submit"));
    await flushPromises();
    expect(saved[0]?.agents?.map((a) => [a.runtime, a.node_ids])).toEqual([
      ["claude", ["n1"]],
      ["codex", ["n2"]],
      ["antigravity", []],
    ]);
    dw.unmount();
  });
});
