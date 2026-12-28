// @vitest-environment jsdom
// Remote server screens (任务 #38): the add / edit dialog (write-only password, a key picked from the
// SSH key list, #163), the SSH key dialog and tab, the test connection result with host key reset, and
// project grants (every role tickable, notes for risky ticks).
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Component } from "vue";
import { createMemoryHistory, createRouter, type Router } from "vue-router";
import type { ProjectServersView, ServerView, SshKeyView } from "@/api/views";
import ServerTestPanel from "@/components/app/servers/ServerTestPanel.vue";
import ServersSection from "@/pages/projectSettings/ServersSection.vue";
import ServerDialog from "@/pages/settings/servers/ServerDialog.vue";
import Servers from "@/pages/settings/Servers.vue";
import SshKeyDialog from "@/pages/settings/servers/SshKeyDialog.vue";
import { readTextFile } from "@/lib/sshKeys";

type Route = [method: string, path: RegExp, body: unknown, status?: number];

function api(routes: Route[]) {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const path = new URL(req.url).pathname;
    const hit = routes.find(([m, re]) => m === req.method && re.test(path));
    const status = hit ? (hit[3] ?? 200) : 404;
    return new Response(status === 204 ? null : JSON.stringify(hit ? hit[2] : {}), { status, headers: { "Content-Type": "application/json" } });
  });
}
const calls = (spy: ReturnType<typeof api>, method: string, re: RegExp) =>
  spy.mock.calls.map((c) => c[0] as Request).filter((r) => r.method === method && re.test(new URL(r.url).pathname));
const bodyOf = async (r: Request) => JSON.parse(await r.clone().text());

let queryClient: QueryClient;
let router: Router;
function mountWith(c: Component, props: Record<string, unknown> = {}) {
  router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return mount(c, { props, global: { plugins: [[VueQueryPlugin, { queryClient }], router, ElementPlus] as never[] }, attachTo: document.body });
}

beforeEach(() => {
  document.cookie = "agent_teams_csrf=tok";
});
afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

const prod: ServerView = {
  id: "srv_1", name: "prod", host: "203.0.113.10", port: 22, username: "deploy", auth_kind: "password", has_passphrase: false, key_fingerprint: "",
  host_key_fp: "SHA256:pinned", host_key_confirmed_at: "2026-11-01T00:00:00Z", cred_updated_at: "2026-11-01T00:00:00Z", created_at: "2026-11-01T00:00:00Z",
  updated_at: "2026-11-01T00:00:00Z", projects: [{ id: "p1", name: "agent team" }], roles: ["dev"], key_missing: false, via_server_id: null,
};

function input(label: string): HTMLInputElement | HTMLTextAreaElement {
  const l = [...document.body.querySelectorAll("label")].find((x) => x.textContent?.trim() === label && x.htmlFor && document.getElementById(x.htmlFor));
  return document.getElementById(l!.htmlFor) as HTMLInputElement | HTMLTextAreaElement;
}
async function type(label: string, value: string) {
  const el = input(label);
  el.value = value;
  el.dispatchEvent(new Event("input"));
  await flushPromises();
}
const submit = async () => {
  document.body.querySelector<HTMLFormElement>(".el-dialog form")!.dispatchEvent(new Event("submit"));
  await flushPromises();
};
const radio = async (text: string) => {
  const el = [...document.body.querySelectorAll<HTMLElement>(".el-radio-button")].find((b) => b.textContent?.trim() === text)!;
  el.querySelector("input")!.click();
  await flushPromises();
};

const deployKey: SshKeyView = {
  id: "sk_1", name: "deploy-ed25519", kind: "ed25519", bits: 256, fingerprint: "SHA256:mD2cJ6v0pB+u8Q1t3wK0yZr5XhLwq9nEf9Aq", public_key: "ssh-ed25519 AAAAC3Nza deploy",
  has_passphrase: false, generated: true, used_by: [{ id: "srv_1", name: "prod" }, { id: "srv_2", name: "staging" }], created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z",
};
const button = async (text: string) => {
  [...document.body.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === text)!.click();
  await flushPromises();
};
/** Picks an option of the (only) el-select by its key name. */
async function chooseOption(name: string) {
  const item = [...document.body.querySelectorAll<HTMLElement>(".el-select-dropdown__item")].find((o) => o.textContent?.includes(name))!;
  item.click();
  await flushPromises();
}
/** The 新增 SSH 密钥 dialog stacked over the server dialog. */
const keyDialog = () => [...document.body.querySelectorAll<HTMLElement>(".el-dialog")].find((d) => d.textContent?.includes("新增 SSH 密钥"))!;
async function typeIn(root: HTMLElement, label: string, value: string) {
  const l = [...root.querySelectorAll("label")].find((x) => x.textContent?.trim() === label)!;
  const el = document.getElementById(l.htmlFor) as HTMLInputElement;
  el.value = value;
  el.dispatchEvent(new Event("input"));
  await flushPromises();
}
const submitIn = async (root: HTMLElement) => {
  root.querySelector("form")!.dispatchEvent(new Event("submit"));
  await flushPromises();
};

describe("ServerDialog", () => {
  it("adds a password server, and a key server by picking a key of the list", async () => {
    const spy = api([["POST", /\/api\/servers$/, prod], ["GET", /\/api\/ssh-keys$/, [deployKey]]]);
    mountWith(ServerDialog, { open: true, server: null });
    await flushPromises();
    await type("名称", "prod");
    await type("主机", "203.0.113.10");
    await type("用户", "deploy");
    await submit();
    expect(calls(spy, "POST", /\/api\/servers$/)).toHaveLength(0);
    expect(document.body.textContent).toContain("请填写密码");
    await type("密码", "s3cret");
    await submit();
    expect(await bodyOf(calls(spy, "POST", /\/api\/servers$/)[0])).toEqual({ name: "prod", host: "203.0.113.10", port: 22, username: "deploy", auth: { kind: "password", password: "s3cret" } });

    document.body.innerHTML = "";
    mountWith(ServerDialog, { open: true, server: null });
    await flushPromises();
    await type("名称", "key-box");
    await type("主机", "box.example.com");
    await type("用户", "ops");
    await radio("SSH 密钥");
    expect(document.body.textContent).not.toContain("私钥口令");
    expect(document.body.querySelector("textarea")).toBeNull();
    await submit();
    expect(document.body.textContent).toContain("请选择一把 SSH 密钥");
    await chooseOption("deploy-ed25519");
    await submit();
    expect((await bodyOf(calls(spy, "POST", /\/api\/servers$/)[1])).auth).toEqual({ kind: "private_key", key_id: "sk_1" });
  });

  it("keeps the saved credential when left blank, and asks for it after a host change", async () => {
    const spy = api([["PATCH", /\/api\/servers\/srv_1$/, prod]]);
    mountWith(ServerDialog, { open: true, server: prod });
    await flushPromises();
    expect(input("密码").getAttribute("placeholder")).toBe("已保存，留空不修改");
    expect(input("密码").value).toBe("");
    await type("名称", "prod2");
    await submit();
    expect(await bodyOf(calls(spy, "PATCH", /srv_1$/)[0])).toEqual({ name: "prod2" });

    document.body.innerHTML = "";
    mountWith(ServerDialog, { open: true, server: prod });
    await flushPromises();
    await type("主机", "198.51.100.1");
    expect(document.body.textContent).toContain("旧凭证随之作废");
    expect(input("密码").getAttribute("placeholder")).toBe("");
    await submit();
    expect(calls(spy, "PATCH", /srv_1$/)).toHaveLength(1);
    expect(document.body.textContent).toContain("要重新填写凭证");
    await type("密码", "new");
    await submit();
    expect(await bodyOf(calls(spy, "PATCH", /srv_1$/)[1])).toEqual({ host: "198.51.100.1", auth: { kind: "password", password: "new" } });
  });

  it("connects through another server picked under 连接方式", async () => {
    const jump: ServerView = { ...prod, id: "srv_9", name: "ec2pool" };
    const spy = api([["GET", /\/api\/servers$/, [prod, jump]], ["POST", /\/api\/servers$/, prod], ["GET", /\/api\/ssh-keys$/, []]]);
    mountWith(ServerDialog, { open: true, server: null });
    await flushPromises();
    expect(document.body.querySelector("[data-via-select]")?.textContent).toContain("直接连接");
    await type("名称", "inner");
    await type("主机", "10.60.1.7");
    await type("用户", "ubuntu");
    await chooseOption("经由 ec2pool");
    const shown = vi.fn();
    Element.prototype.scrollIntoView = shown;
    await submit();
    expect(shown.mock.contexts.map((e) => (e as Element).textContent)).toContain("请填写密码");
    await type("密码", "pw");
    await submit();
    expect(await bodyOf(calls(spy, "POST", /\/api\/servers$/)[0])).toMatchObject({ name: "inner", host: "10.60.1.7", via_server_id: "srv_9" });
  });

  it("keeps a key server's key when the address changes, and asks for one when its key was deleted", async () => {
    const keyed: ServerView = { ...prod, auth_kind: "private_key", ssh_key: { id: "sk_1", name: "deploy-ed25519", kind: "ed25519", fingerprint: deployKey.fingerprint } };
    const spy = api([["PATCH", /\/api\/servers\/srv_1$/, keyed], ["GET", /\/api\/ssh-keys$/, [deployKey]]]);
    mountWith(ServerDialog, { open: true, server: keyed });
    await flushPromises();
    await type("主机", "198.51.100.1");
    expect(document.body.textContent).not.toContain("旧凭证随之作废");
    await submit();
    expect(await bodyOf(calls(spy, "PATCH", /srv_1$/)[0])).toEqual({ host: "198.51.100.1" });

    document.body.innerHTML = "";
    const missing: ServerView = { ...prod, auth_kind: "private_key", key_missing: true };
    mountWith(ServerDialog, { open: true, server: missing });
    await flushPromises();
    expect(document.body.querySelector("[data-key-missing]")?.textContent).toContain("原来用的 SSH 密钥已删除");
    await submit();
    expect(calls(spy, "PATCH", /srv_1$/)).toHaveLength(1);
    expect(document.body.textContent).toContain("请选择一把 SSH 密钥");
    await chooseOption("deploy-ed25519");
    await submit();
    expect(await bodyOf(calls(spy, "PATCH", /srv_1$/)[1])).toEqual({ auth: { kind: "private_key", key_id: "sk_1" } });
  });

  it("adds a key in place and picks it, or picks the one already in the list", async () => {
    const added = { ...deployKey, id: "sk_new", name: "laptop", generated: false, used_by: [] };
    const spy = api([
      ["POST", /\/api\/servers$/, prod],
      ["GET", /\/api\/ssh-keys$/, [deployKey]],
      ["POST", /\/api\/ssh-keys$/, added, 201],
    ]);
    mountWith(ServerDialog, { open: true, server: null });
    await flushPromises();
    await type("名称", "key-box");
    await type("主机", "box.example.com");
    await type("用户", "ops");
    await radio("SSH 密钥");
    await button("新增密钥");
    expect(document.body.textContent).toContain("新增 SSH 密钥");
    await typeIn(keyDialog(), "名称", "laptop");
    await typeIn(keyDialog(), "私钥", "-----BEGIN OPENSSH PRIVATE KEY-----\nabc");
    await typeIn(keyDialog(), "私钥口令（可选）", "pp");
    await submitIn(keyDialog());
    expect(await bodyOf(calls(spy, "POST", /\/api\/ssh-keys$/)[0])).toEqual({ name: "laptop", private_key: "-----BEGIN OPENSSH PRIVATE KEY-----\nabc", passphrase: "pp" });
    await submit();
    expect((await bodyOf(calls(spy, "POST", /\/api\/servers$/)[0])).auth).toEqual({ kind: "private_key", key_id: "sk_new" });

    // The same key again: 409 key_exists names the key there, and 直接选用 picks it.
    document.body.innerHTML = "";
    vi.restoreAllMocks();
    const spy2 = api([
      ["POST", /\/api\/servers$/, prod],
      ["GET", /\/api\/ssh-keys$/, [deployKey]],
      ["POST", /\/api\/ssh-keys$/, { code: "key_exists", detail: "这把密钥已经在列表里了：deploy-ed25519", message: { key: "这把密钥已经在列表里了：{name}", params: { id: "sk_1", name: "deploy-ed25519" } } }, 409],
    ]);
    mountWith(ServerDialog, { open: true, server: null });
    await flushPromises();
    await type("名称", "key-box");
    await type("主机", "box.example.com");
    await type("用户", "ops");
    await radio("SSH 密钥");
    await button("新增密钥");
    await typeIn(keyDialog(), "名称", "again");
    await typeIn(keyDialog(), "私钥", "KEY");
    await submitIn(keyDialog());
    expect(keyDialog().querySelector("[data-key-exists]")?.textContent).toContain("这把密钥已经在列表里了：deploy-ed25519");
    keyDialog().querySelector<HTMLButtonElement>("[data-pick-existing]")!.click();
    await flushPromises();
    await submit();
    expect((await bodyOf(calls(spy2, "POST", /\/api\/servers$/)[0])).auth).toEqual({ kind: "private_key", key_id: "sk_1" });
  });
});

describe("SshKeyDialog", () => {
  it("reads a picked file in the browser and shows a taken name under the field", async () => {
    const spy = api([["POST", /\/api\/ssh-keys$/, { code: "key_name_taken", detail: "已经有同名的密钥了" }, 409]]);
    mountWith(SshKeyDialog, { open: true });
    await flushPromises();
    const file = document.body.querySelector<HTMLInputElement>("[data-key-file]")!;
    Object.defineProperty(file, "files", { value: [new File(["-----BEGIN OPENSSH PRIVATE KEY-----\nfrom-file"], "id_ed25519")], configurable: true });
    file.dispatchEvent(new Event("change"));
    await vi.waitFor(() => expect((input("私钥") as HTMLTextAreaElement).value).toBe("-----BEGIN OPENSSH PRIVATE KEY-----\nfrom-file"));
    await type("名称", "laptop");
    await submit();
    expect(await bodyOf(calls(spy, "POST", /ssh-keys$/)[0])).toEqual({ name: "laptop", private_key: "-----BEGIN OPENSSH PRIVATE KEY-----\nfrom-file" });
    expect(document.body.textContent).toContain("已经有同名的密钥了，换个名字");
    expect(document.body.querySelector("[data-pick-existing]")).toBeNull();
  });

  it("generates a key, shows its public key, downloads the private key and drops it on close", async () => {
    const pem = "-----BEGIN OPENSSH PRIVATE KEY-----\nGENERATED\n-----END OPENSSH PRIVATE KEY-----";
    const spy = api([["POST", /\/api\/ssh-keys$/, { ...deployKey, used_by: [], private_key: pem }, 201]]);
    const saved: Blob[] = [];
    URL.createObjectURL = vi.fn((b: Blob) => (saved.push(b), "blob:key")) as typeof URL.createObjectURL;
    URL.revokeObjectURL = vi.fn();
    const names: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      names.push(this.download);
    });
    const w = mountWith(SshKeyDialog, { open: true });
    await flushPromises();
    [...document.body.querySelectorAll<HTMLButtonElement>("[role=tab]")].find((b) => b.textContent?.trim() === "生成新密钥")!.click();
    await flushPromises();
    await type("名称", "deploy-ed25519");
    await submit();
    expect(await bodyOf(calls(spy, "POST", /ssh-keys$/)[0])).toEqual({ name: "deploy-ed25519", generate: true });
    expect(document.body.textContent).toContain("已生成 deploy-ed25519");
    expect(document.body.querySelector("[data-public-key]")?.textContent).toContain("ssh-ed25519 AAAAC3Nza deploy");
    expect(document.body.textContent).toContain("只显示这一次，关闭后无法再获取");
    expect(document.body.querySelector("[data-in-app-hint]")).toBeNull();
    expect(document.body.textContent).not.toContain("GENERATED");
    expect(w.emitted("created")?.[0]).toEqual([{ ...deployKey, used_by: [] }]);
    // Nothing of the private key is kept by vue-query.
    const cached = JSON.stringify([queryClient.getQueryCache().getAll().map((q) => q.state.data), queryClient.getMutationCache().getAll().map((m) => m.state.data)]);
    expect(cached).not.toContain("GENERATED");
    document.body.querySelector<HTMLButtonElement>("[data-download-key]")!.click();
    expect(names).toEqual(["deploy-ed25519"]);
    expect(saved).toHaveLength(1);
    expect(await readTextFile(saved[0])).toBe(`${pem}\n`);
    // Closed and opened again: the form is fresh and nothing can be downloaded.
    await w.setProps({ open: false });
    await flushPromises();
    await w.setProps({ open: true });
    await flushPromises();
    expect(document.body.querySelector("[data-download-key]")).toBeNull();
    expect(document.body.textContent).toContain("新增 SSH 密钥");
  });

  async function generate(pem: string) {
    api([["POST", /\/api\/ssh-keys$/, { ...deployKey, used_by: [], private_key: pem }, 201]]);
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    const w = mountWith(SshKeyDialog, { open: true });
    await flushPromises();
    [...document.body.querySelectorAll<HTMLButtonElement>("[role=tab]")].find((b) => b.textContent?.trim() === "生成新密钥")!.click();
    await flushPromises();
    await type("名称", "deploy-ed25519");
    await submit();
    return { w, writeText };
  }

  it("copies the generated private key once and offers nothing after close", async () => {
    const pem = "-----BEGIN OPENSSH PRIVATE KEY-----\nCOPIED\n-----END OPENSSH PRIVATE KEY-----";
    const { w, writeText } = await generate(pem);
    document.body.querySelector<HTMLButtonElement>("[data-copy-key]")!.click();
    await flushPromises();
    expect(writeText).toHaveBeenCalledWith(`${pem}\n`);
    await w.setProps({ open: false });
    await flushPromises();
    await w.setProps({ open: true });
    await flushPromises();
    expect(document.body.querySelector("[data-copy-key]")).toBeNull();
    expect(document.body.textContent).not.toContain("COPIED");
  });

  it("puts copying first in the mobile app, where a download can't be saved", async () => {
    vi.spyOn(navigator, "userAgent", "get").mockReturnValue("Mozilla/5.0 (iPhone) AgentTeamsApp/2.1.15");
    await generate("-----BEGIN OPENSSH PRIVATE KEY-----\nX\n-----END OPENSSH PRIVATE KEY-----");
    expect(document.body.querySelector("[data-in-app-hint]")?.textContent).toContain("App 里无法直接下载文件，请复制私钥后保存到安全的地方");
    expect(document.body.textContent).toContain("只显示这一次，关闭后无法再获取");
    expect(document.body.querySelector("[data-copy-key]")!.className).toContain("el-button--primary");
    expect(document.body.querySelector("[data-download-key]")!.className).not.toContain("el-button--primary");
  });
});

describe("Servers page: SSH keys tab", () => {
  it("lists keys without private keys and deletes one in use after naming its servers", async () => {
    const spy = api([
      ["GET", /\/api\/servers$/, [prod]],
      ["GET", /\/api\/ssh-keys$/, [deployKey, { ...deployKey, id: "sk_2", name: "ops-laptop", kind: "rsa", bits: 4096, generated: false, has_passphrase: true, used_by: [] }]],
      ["DELETE", /\/api\/ssh-keys\/sk_1$/, null, 204],
    ]);
    const w = mountWith(Servers);
    await router.push("/settings/servers?tab=keys");
    await flushPromises();
    expect(w.text()).toContain("SSH 密钥 2");
    const row = w.get('[data-ssh-key="deploy-ed25519"]').element.closest("tr")!;
    expect(row.textContent).toContain("ED25519");
    expect(row.textContent).toContain(deployKey.fingerprint);
    expect(row.textContent).toContain("prod、staging");
    expect(w.get('[data-ssh-key="ops-laptop"]').element.closest("tr")!.textContent).toContain("RSA 4096");
    expect(w.text()).toContain("没有服务器使用");
    expect(w.text()).not.toMatch(/PRIVATE KEY/);
    [...row.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "删除")!.click();
    await flushPromises();
    const dialog = [...document.body.querySelectorAll(".el-dialog")].find((d) => d.textContent?.includes("删除密钥 deploy-ed25519？"))!;
    expect(dialog.textContent).toContain("prod、staging 正在用这把密钥。删除后这些服务器将连不上，需要重新选择密钥。");
    [...dialog.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "删除")!.click();
    await flushPromises();
    expect(calls(spy, "DELETE", /ssh-keys\/sk_1$/)).toHaveLength(1);
    // The tab lives in the address.
    await w.findAll("[role=tab]").find((t) => t.text().startsWith("服务器"))!.trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query.tab).toBeUndefined();
    expect(w.text()).toContain("deploy@203.0.113.10");
  });

  it("shows a server's key, and a warning when its key was deleted", async () => {
    const keyed: ServerView = { ...prod, auth_kind: "private_key", ssh_key: { id: "sk_1", name: "deploy-ed25519", kind: "ed25519", fingerprint: deployKey.fingerprint } };
    const orphan: ServerView = { ...prod, id: "srv_2", name: "staging", auth_kind: "private_key", key_missing: true };
    api([["GET", /\/api\/servers$/, [keyed, orphan]], ["GET", /\/api\/ssh-keys$/, [deployKey]]]);
    const w = mountWith(Servers);
    await flushPromises();
    const card = w.get('[data-server="prod"]');
    expect(card.get("[data-server-key]").text()).toContain("deploy-ed25519");
    expect(card.get("[data-server-key]").text()).toContain(deployKey.fingerprint);
    expect(card.find("[data-key-missing]").exists()).toBe(false);
    const broken = w.get('[data-server="staging"]');
    expect(broken.get("[data-key-missing]").text()).toContain("密钥已删除，请编辑并选择另一把密钥");
    expect(broken.find("[data-server-key]").exists()).toBe(false);
  });
});

describe("ServerTestPanel", () => {
  it("shows the pinned fingerprint with the command to check it", () => {
    const w = mountWith(ServerTestPanel, { result: { ok: true, host_key_pinned: true, host_key_fp: "SHA256:first", host_key_type: "ssh-ed25519", latency_ms: 88 } });
    expect(w.text()).toContain("连接成功 · 88 ms");
    expect(w.text()).toContain("SHA256:first");
    expect(w.text()).toContain("ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub");
    expect(w.text()).not.toContain("重置主机密钥");
  });
  it("offers 重置主机密钥 on a mismatch", async () => {
    const w = mountWith(ServerTestPanel, {
      result: { ok: false, error: "host_key_mismatch", message: "不一样", host_key_fp: "SHA256:seen", expected_host_key_fp: "SHA256:old", host_key_type: "ssh-ed25519", host_key_pinned: false, latency_ms: 5 },
    });
    expect(w.text()).toContain("SHA256:old");
    expect(w.text()).toContain("SHA256:seen");
    await w.findAll("button").find((b) => b.text().includes("重置主机密钥"))!.trigger("click");
    await flushPromises();
    [...document.body.querySelectorAll<HTMLButtonElement>(".el-dialog button")].find((b) => b.textContent?.trim() === "重置")!.click();
    await flushPromises();
    expect(w.emitted("reset")).toHaveLength(1);
  });
});

describe("Servers page", () => {
  it("lists servers and tests one", async () => {
    const spy = api([
      ["GET", /\/api\/servers$/, [prod]],
      ["POST", /\/api\/servers\/srv_1\/test$/, { ok: false, error: "auth_failed", message: "认证失败：密码或私钥不对", host_key_fp: "SHA256:pinned", host_key_type: "ssh-ed25519", host_key_pinned: false, latency_ms: 30 }],
    ]);
    const w = mountWith(Servers);
    await flushPromises();
    expect(w.text()).toContain("deploy@203.0.113.10");
    expect(w.text()).toContain("SHA256:pinned");
    expect(w.text()).toContain("agent team");
    expect(w.text()).not.toMatch(/password|s3cret/);
    await w.findAll("button").find((b) => b.text() === "测试连接")!.trigger("click");
    await flushPromises();
    expect(calls(spy, "POST", /test$/)).toHaveLength(1);
    expect(w.get("[data-test-result]").text()).toContain("认证失败");
  });
});

describe("Servers page: role templates", () => {
  const roles = { roles: [
    { role: "coordinator", title: "统筹", tier: "coordinator", platform_only: true },
    { role: "dev", title: "开发", tier: "member", read_only: false },
    { role: "qa", title: "测试", tier: "member", read_only: false },
    { role: "review", title: "审查", tier: "member", read_only: true },
  ], warnings: [] };
  it("ticks any role template on a server card, the coordinator and reviewer too", async () => {
    const spy = api([["GET", /\/api\/servers$/, [prod]], ["GET", /\/api\/roles$/, roles], ["PUT", /\/api\/servers\/srv_1\/roles$/, { ...prod, roles: ["dev", "qa"] }]]);
    const w = mountWith(Servers);
    await flushPromises();
    const box = (role: string) => w.get(`[data-server='prod'] [data-server-roles] [data-role='${role}'] input`);
    for (const r of ["coordinator", "dev", "qa", "review"]) expect(box(r).attributes("disabled")).toBeUndefined();
    expect((box("dev").element as HTMLInputElement).checked).toBe(true);
    expect(w.find("[data-grant-note]").exists()).toBe(false);
    await box("qa").setValue(true);
    await flushPromises();
    expect(await bodyOf(calls(spy, "PUT", /roles$/)[0])).toEqual({ roles: ["dev", "qa"] });
  });
  it("shows a tick at once, keeps every box enabled and sends quick ticks in order", async () => {
    const puts: string[][] = [];
    const releases: (() => void)[] = [];
    let saved = prod;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const req = input as Request;
      const path = new URL(req.url).pathname;
      const json = (b: unknown) => new Response(JSON.stringify(b), { status: 200, headers: { "Content-Type": "application/json" } });
      if (req.method === "PUT") {
        const { roles: list } = await req.clone().json();
        puts.push(list);
        await new Promise<void>((r) => releases.push(r));
        saved = { ...saved, roles: list };
        return json(saved);
      }
      if (/\/api\/roles$/.test(path)) return json(roles);
      if (/\/api\/servers$/.test(path)) return json([saved]); // a refetch mid-burst would drop the later tick
      return json([]);
    });
    const w = mountWith(Servers);
    await flushPromises();
    const box = (role: string) => w.get(`[data-server='prod'] [data-server-roles] [data-role='${role}'] input`);
    const checked = (role: string) => (box(role).element as HTMLInputElement).checked;
    await box("qa").setValue(true);
    await flushPromises();
    expect(checked("qa")).toBe(true);
    for (const r of ["coordinator", "dev", "qa", "review"]) expect(box(r).attributes("disabled")).toBeUndefined();
    await box("review").setValue(true);
    await flushPromises();
    expect(checked("review")).toBe(true);
    expect(puts).toEqual([["dev", "qa"]]);
    releases.shift()!();
    await flushPromises();
    expect(checked("qa") && checked("review")).toBe(true);
    expect(puts).toEqual([["dev", "qa"], ["dev", "qa", "review"]]);
    releases.shift()!();
    await flushPromises();
    expect(checked("qa") && checked("review")).toBe(true);
  });
  it("rolls a failed tick back with an error", async () => {
    const spy = api([["GET", /\/api\/servers$/, [prod]], ["GET", /\/api\/roles$/, roles], ["PUT", /\/api\/servers\/srv_1\/roles$/, { message: "不行" }, 500]]);
    const w = mountWith(Servers);
    await flushPromises();
    const box = w.get("[data-server='prod'] [data-server-roles] [data-role='qa'] input");
    await box.setValue(true);
    expect((box.element as HTMLInputElement).checked).toBe(true);
    await flushPromises();
    expect(calls(spy, "PUT", /roles$/)).toHaveLength(1);
    expect((box.element as HTMLInputElement).checked).toBe(false);
    expect(document.body.querySelector(".el-message--error")).not.toBeNull();
  });
  it("notes a ticked coordinator and a ticked read-only role", async () => {
    api([["GET", /\/api\/servers$/, [{ ...prod, roles: ["coordinator", "dev", "review"] }]], ["GET", /\/api\/roles$/, roles]]);
    const w = mountWith(Servers);
    await flushPromises();
    expect(w.findAll("[data-grant-note]").map((n) => n.text())).toEqual([
      "统筹：只读或只用平台工具的岗位执行不了 ssh，要用服务器请先关掉。",
      "审查：只读或只用平台工具的岗位执行不了 ssh，要用服务器请先关掉。",
    ]);
  });
  it("asks before updating every project's servers from the role templates", async () => {
    const spy = api([["GET", /\/api\/servers$/, [prod]], ["GET", /\/api\/roles$/, roles], ["POST", /\/api\/servers\/apply-roles$/, { projects: 3 }]]);
    const w = mountWith(Servers);
    await flushPromises();
    await w.findAll("button").find((b) => b.text() === "更新所有项目的服务器权限")!.trigger("click");
    await flushPromises();
    expect(document.body.textContent).toContain("项目里单独改过的会被覆盖");
    expect(calls(spy, "POST", /apply-roles$/)).toHaveLength(0);
    [...document.body.querySelectorAll<HTMLButtonElement>(".el-dialog button")].find((b) => b.textContent?.trim() === "更新")!.click();
    await flushPromises();
    expect(calls(spy, "POST", /apply-roles$/)).toHaveLength(1);
    expect(document.body.textContent).toContain("已更新 3 个项目的服务器权限");
  });
});

describe("ServersSection", () => {
  const view: ProjectServersView = {
    servers: [{ server: prod, roles: ["dev"] }],
    available: [prod, { ...prod, id: "srv_2", name: "staging", projects: [] }],
    roles: [
      { role: "coordinator", title: "统筹", tier: "coordinator", grantable: true },
      { role: "lead", title: "组长", tier: "lead", grantable: true },
      { role: "dev", title: "开发", tier: "member", grantable: true },
      { role: "qa", title: "测试", tier: "member", grantable: true },
      { role: "review", title: "审查", tier: "member", grantable: true },
    ],
  };
  it("lets every role be ticked and saves ticks", async () => {
    const spy = api([["GET", /\/api\/projects\/p1\/servers$/, view], ["PUT", /\/api\/projects\/p1\/servers$/, view], ["GET", /server-audit$/, { items: [], next_cursor: null }], ["GET", /threads$/, []]]);
    const w = mountWith(ServersSection, { projectId: "p1" });
    await flushPromises();
    const box = (role: string) => w.get(`[data-project-server='prod'] [data-role='${role}'] input`);
    for (const r of ["coordinator", "lead", "dev", "qa", "review"]) expect(box(r).attributes("disabled")).toBeUndefined();
    expect((box("dev").element as HTMLInputElement).checked).toBe(true);
    expect(w.find("[data-project-server='staging'] [data-role]").exists()).toBe(false);
    await box("qa").setValue(true);
    await flushPromises();
    expect(await bodyOf(calls(spy, "PUT", /servers$/)[0])).toEqual({ servers: [{ server_id: "srv_1", roles: ["dev", "qa"] }] });
    await w.get("[data-project-server='staging'] .el-checkbox input").setValue(true);
    await flushPromises();
    expect(await bodyOf(calls(spy, "PUT", /servers$/)[1])).toEqual({ servers: [{ server_id: "srv_1", roles: ["dev"] }, { server_id: "srv_2", roles: [] }] });
  });

  it("notes a ticked lead by its role template: read-only, able to log in once that is off", async () => {
    const granted = { ...view, servers: [{ server: prod, roles: ["lead"] }] };
    const routes = (lead: Record<string, unknown>): Route[] => [
      ["GET", /\/api\/projects\/p1\/servers$/, granted], ["GET", /server-audit$/, { items: [], next_cursor: null }], ["GET", /threads$/, []],
      ["GET", /\/api\/roles$/, { roles: [{ role: "lead", title: "组长", tier: "lead", ...lead }], warnings: [] }],
    ];
    api(routes({ read_only: true }));
    let w = mountWith(ServersSection, { projectId: "p1" });
    await flushPromises();
    expect(w.get("[data-grant-note]").text()).toBe("组长：只读或只用平台工具的岗位执行不了 ssh，要用服务器请先关掉。");
    vi.restoreAllMocks();
    w.unmount();
    api(routes({ read_only: false }));
    w = mountWith(ServersSection, { projectId: "p1" });
    await flushPromises();
    expect(w.get("[data-grant-note]").text()).toBe("组长：打开后这个岗位能直接登录服务器执行命令。");
  });

  it("shows ticks at once, sends them in order and keeps the last answer, not a stale GET, dropping removed roles", async () => {
    // GET keeps answering the first state (as if the refetch were slow / stale); PUT echoes the body.
    const stale: ProjectServersView = { ...view, servers: [{ server: prod, roles: ["dev", "gone"] }] };
    const puts: unknown[] = [];
    const releases: (() => void)[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const req = input as Request;
      const path = new URL(req.url).pathname;
      const json = (b: unknown) => new Response(JSON.stringify(b), { status: 200, headers: { "Content-Type": "application/json" } });
      if (req.method === "PUT") {
        const body = await req.clone().json();
        puts.push(body);
        await new Promise<void>((r) => releases.push(r));
        const byId = new Map(view.available.map((s) => [s.id, s]));
        return json({ ...view, servers: body.servers.map((g: { server_id: string; roles: string[] }) => ({ server: byId.get(g.server_id), roles: g.roles })) });
      }
      if (/\/servers$/.test(path) && path.includes("/projects/")) return json(stale);
      if (/server-audit$/.test(path)) return json({ items: [], next_cursor: null });
      return json([]);
    });
    const w = mountWith(ServersSection, { projectId: "p1" });
    await flushPromises();
    const box = (role: string) => w.get(`[data-project-server='prod'] [data-role='${role}'] input`);
    const staging = () => w.get("[data-project-server='staging'] .el-checkbox input");
    await box("qa").setValue(true);
    await flushPromises();
    // The tick shows while the PUT is in flight and nothing is disabled.
    expect((box("qa").element as HTMLInputElement).checked).toBe(true);
    expect(box("dev").attributes("disabled")).toBeUndefined();
    expect(staging().attributes("disabled")).toBeUndefined();
    await staging().setValue(true);
    await flushPromises();
    expect((staging().element as HTMLInputElement).checked).toBe(true);
    expect(puts).toHaveLength(1); // the second save waits for the first
    releases.shift()!();
    await flushPromises();
    expect((staging().element as HTMLInputElement).checked).toBe(true); // the first answer does not undo the second tick
    releases.shift()!();
    await flushPromises();
    expect(puts).toEqual([
      { servers: [{ server_id: "srv_1", roles: ["dev", "qa"] }] },
      { servers: [{ server_id: "srv_1", roles: ["dev", "qa"] }, { server_id: "srv_2", roles: [] }] },
    ]);
    expect((box("qa").element as HTMLInputElement).checked).toBe(true);
    expect((staging().element as HTMLInputElement).checked).toBe(true);
  });
});
