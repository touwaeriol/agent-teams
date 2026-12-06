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
    const body = path.endsWith("/servers") ? [{ id: "s1", name: "do", host: "h", port: 22, username: "root" }] : {};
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
});
