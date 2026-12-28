// Remote servers (任务 #38): form rules, test connection results, grants and the access log.
import { describe, expect, it } from "vitest";
import type { ServerView } from "@/api/views";
import {
  auditResult, auditWho, createBody, credentialRequired, emptyServerForm, endpoint, fingerprintCommand, patchBody,
  jumpOptions, knownRolesOnly, isProjectServersKey, serverForm, serverFormProblem, serverRoleOptions, testView, toggleRole, toggleServer, viaName, withGrants,
} from "@/lib/servers";
import { newRole, roleProblems } from "@/lib/roles";
import { grantNotes, serverNote } from "@/lib/roleRisk";
import { keys } from "@/api/queries";

const saved: ServerView = {
  id: "srv_1", name: "prod", host: "203.0.113.10", port: 22, username: "deploy", auth_kind: "password", has_passphrase: false,
  key_fingerprint: "", host_key_fp: "SHA256:abc", host_key_confirmed_at: null, cred_updated_at: "", created_at: "", updated_at: "", projects: [], roles: [], key_missing: false, via_server_id: null,
};

describe("server form", () => {
  it("needs a credential for a new server and after host, port, user or kind change", () => {
    expect(credentialRequired(null, emptyServerForm())).toBe(true);
    const f = serverForm(saved);
    expect(credentialRequired(saved, f)).toBe(false);
    expect(credentialRequired(saved, { ...f, name: "prod2" })).toBe(false);
    expect(credentialRequired(saved, { ...f, host: " 203.0.113.10 " })).toBe(false);
    for (const change of [{ host: "h2" }, { port: 2222 }, { username: "root" }, { kind: "private_key" as const }]) {
      expect(credentialRequired(saved, { ...f, ...change })).toBe(true);
    }
  });
  it("reports the first problem", () => {
    const ok = { ...emptyServerForm(), name: "prod", host: "h", username: "u", password: "pw" };
    expect(serverFormProblem(null, ok)).toBe("");
    expect(serverFormProblem(null, { ...ok, name: "Prod" })).toContain("小写字母");
    expect(serverFormProblem(null, { ...ok, host: "-oProxyCommand=x" })).toBe("主机格式不对");
    expect(serverFormProblem(null, { ...ok, port: 70000 })).toContain("1–65535");
    expect(serverFormProblem(null, { ...ok, password: "" })).toBe("请填写密码");
    expect(serverFormProblem(null, { ...ok, kind: "private_key", password: "" })).toBe("请选择一把 SSH 密钥");
    expect(serverFormProblem(null, { ...ok, kind: "private_key", keyId: "sk_1" })).toBe("");
    // Editing: blank credential keeps the saved one, unless a bound field changed.
    const f = serverForm(saved);
    expect(serverFormProblem(saved, f)).toBe("");
    expect(serverFormProblem(saved, { ...f, port: 2200 })).toContain("重新填写凭证");
    expect(serverFormProblem(saved, { ...f, port: 2200, password: "new" })).toBe("");
  });
  it("builds create and patch bodies without sending what did not change", () => {
    const f = { ...emptyServerForm(), name: " prod ", host: "h ", username: "u", kind: "private_key" as const, keyId: "sk_1" };
    expect(createBody(f)).toEqual({ name: "prod", host: "h", port: 22, username: "u", auth: { kind: "private_key", key_id: "sk_1" } });
    expect(createBody({ ...f, kind: "password", password: "pw" }).auth).toEqual({ kind: "password", password: "pw" });
    const e = serverForm(saved);
    expect(patchBody(saved, e)).toEqual({});
    expect(patchBody(saved, { ...e, name: "prod2" })).toEqual({ name: "prod2" });
    expect(patchBody(saved, { ...e, password: "new" })).toEqual({ auth: { kind: "password", password: "new" } });
    expect(patchBody(saved, { ...e, host: "h2", password: "x" })).toEqual({ host: "h2", auth: { kind: "password", password: "x" } });
    expect(endpoint(saved)).toBe("deploy@203.0.113.10");
    expect(endpoint({ ...saved, port: 2222 })).toBe("deploy@203.0.113.10:2222");
  });
});

describe("jump servers", () => {
  const jump: ServerView = { ...saved, id: "srv_jump", name: "ec2pool" };
  const inner: ServerView = { ...saved, id: "srv_inner", name: "inner", host: "10.60.1.7", via_server_id: "srv_jump" };
  const all = [saved, jump, inner];
  it("offers only servers that connect directly, never the server itself, and none to a used jump server", () => {
    expect(jumpOptions(all, null)).toEqual({ options: [saved, jump], usedBy: [] });
    expect(jumpOptions(all, saved).options.map((s) => s.name)).toEqual(["ec2pool"]);
    expect(jumpOptions(all, inner).options.map((s) => s.name)).toEqual(["prod", "ec2pool"]);
    expect(jumpOptions(all, jump)).toEqual({ options: [], usedBy: ["inner"] });
    expect(viaName(inner, all)).toBe("ec2pool");
    expect(viaName(jump, all)).toBe("");
  });
  it("sends the way in when it changed, and treats it as a change of address", () => {
    const f = serverForm(inner);
    expect(f.viaId).toBe("srv_jump");
    expect(patchBody(inner, f)).toEqual({});
    expect(credentialRequired(inner, { ...f, viaId: "" })).toBe(true);
    expect(serverFormProblem(inner, { ...f, viaId: "" })).toContain("重新填写凭证");
    expect(patchBody(inner, { ...f, viaId: "", password: "pw" })).toEqual({ via_server_id: "", auth: { kind: "password", password: "pw" } });
    const keyed: ServerView = { ...inner, auth_kind: "private_key", ssh_key: { id: "sk_1", name: "k", kind: "ed25519", fingerprint: "SHA256:k" } };
    expect(patchBody(keyed, { ...serverForm(keyed), viaId: "srv_1" })).toEqual({ via_server_id: "srv_1" });
    const n = { ...emptyServerForm(), name: "n", host: "10.0.0.1", username: "u", password: "pw" };
    expect(createBody(n)).not.toHaveProperty("via_server_id");
    expect(createBody({ ...n, viaId: "srv_jump" }).via_server_id).toBe("srv_jump");
  });
  it("says a test failed at the jump server, and shows forwards and the way in in the log", () => {
    expect(testView({ ok: false, error: "jump_failed", message: "登录跳板 ec2pool 失败", host_key_pinned: false, latency_ms: 1 })).toMatchObject({
      tone: "warn", title: "跳板连不上，还没有连到目标服务器", detail: "登录跳板 ec2pool 失败", canReset: false,
    });
    const row = { kind: "forward", exit_code: null, duration_ms: 1500, reason: "" };
    expect(auditResult(row)).toEqual({ text: "1.5 s", tone: "muted" });
    expect(auditResult({ ...row, reason: "Connection refused" })).toEqual({ text: "Connection refused", tone: "warn" });
    expect(auditResult({ kind: "connect", exit_code: null, duration_ms: null, reason: "", detail: { jump: "ec2pool" } }).text).toBe("经由 ec2pool");
  });
});

describe("test connection", () => {
  it("shows the pinned host key on the first success", () => {
    const v = testView({ ok: true, host_key_pinned: true, host_key_fp: "SHA256:new", host_key_type: "ssh-ed25519", latency_ms: 120 });
    expect(v).toMatchObject({ tone: "ok", canReset: false, hostKey: { fingerprint: "SHA256:new", pinnedNow: true } });
    expect(v.title).toContain("120 ms");
    expect(v.detail).toContain("核对");
  });
  it("offers reset on a mismatch and shows both fingerprints", () => {
    const v = testView({ ok: false, error: "host_key_mismatch", message: "m", host_key_fp: "SHA256:seen", expected_host_key_fp: "SHA256:old", host_key_type: "ssh-ed25519", host_key_pinned: false, latency_ms: 1 });
    expect(v).toMatchObject({ tone: "danger", canReset: true, expected: "SHA256:old", hostKey: { fingerprint: "SHA256:seen" } });
    expect(testView({ ok: false, error: "auth_failed", host_key_pinned: true, latency_ms: 1 })).toMatchObject({ tone: "warn", canReset: false, title: "认证失败" });
    expect(testView({ ok: false, error: "host_key_invalid", host_key_pinned: false, latency_ms: 1 }).canReset).toBe(true);
  });
  it("names the host key file to check", () => {
    expect(fingerprintCommand("ssh-ed25519")).toBe("ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub");
    expect(fingerprintCommand("rsa-sha2-512")).toContain("ssh_host_rsa_key");
  });
});

describe("grants", () => {
  it("toggles servers and roles", () => {
    let g = toggleServer([], "a", true);
    g = toggleRole(g, "a", "qa", true);
    g = toggleRole(g, "a", "dev", true);
    expect(g).toEqual([{ server_id: "a", roles: ["dev", "qa"] }]);
    expect(toggleRole(g, "a", "qa", false)).toEqual([{ server_id: "a", roles: ["dev"] }]);
    expect(toggleServer(g, "a", false)).toEqual([]);
  });
  it("drops only roles that no longer exist from the PUT body", () => {
    const roles = [{ role: "dev" }, { role: "lead" }];
    expect(knownRolesOnly([{ server_id: "a", roles: ["dev", "lead", "gone"] }, { server_id: "b", roles: [] }], roles)).toEqual([
      { server_id: "a", roles: ["dev", "lead"] },
      { server_id: "b", roles: [] },
    ]);
  });
});

describe("servers with an SSH key", () => {
  const key = { id: "sk_1", name: "deploy", kind: "ed25519" as const, fingerprint: "SHA256:k1" };
  const keyed: ServerView = { ...saved, auth_kind: "private_key", ssh_key: key };
  it("keeps its key when the address changes, and sends another key only when one is picked", () => {
    const f = serverForm(keyed);
    expect(f.keyId).toBe("sk_1");
    for (const change of [{ host: "h2" }, { port: 2222 }, { username: "root" }]) {
      expect(credentialRequired(keyed, { ...f, ...change })).toBe(false);
      expect(serverFormProblem(keyed, { ...f, ...change })).toBe("");
    }
    expect(patchBody(keyed, { ...f, host: "h2" })).toEqual({ host: "h2" });
    expect(patchBody(keyed, { ...f, keyId: "sk_2" })).toEqual({ auth: { kind: "private_key", key_id: "sk_2" } });
    // Switching to a password needs one; back to the key, nothing changes.
    expect(serverFormProblem(keyed, { ...f, kind: "password", keyId: "" })).toContain("重新填写凭证");
    expect(patchBody(keyed, { ...f, kind: "password", password: "pw" })).toEqual({ auth: { kind: "password", password: "pw" } });
  });
  it("must pick a key when its key was deleted, or when an unmoved inline key server changes address", () => {
    const missing: ServerView = { ...saved, auth_kind: "private_key", key_missing: true };
    expect(serverForm(missing).keyId).toBe("");
    expect(serverFormProblem(missing, serverForm(missing))).toBe("请选择一把 SSH 密钥");
    expect(patchBody(missing, { ...serverForm(missing), keyId: "sk_2" })).toEqual({ auth: { kind: "private_key", key_id: "sk_2" } });
    const inline: ServerView = { ...saved, auth_kind: "private_key", key_fingerprint: "SHA256:old" };
    expect(serverFormProblem(inline, serverForm(inline))).toBe("");
    expect(serverFormProblem(inline, { ...serverForm(inline), port: 2222 })).toBe("请选择一把 SSH 密钥");
  });
});

describe("access log", () => {
  it("formats results and who", () => {
    expect(auditResult({ kind: "exec", exit_code: 0, duration_ms: 12400, reason: "" })).toEqual({ text: "退出码 0 · 12.4 s", tone: "ok" });
    expect(auditResult({ kind: "exec", exit_code: 7, duration_ms: 300, reason: "" })).toEqual({ text: "退出码 7 · 300 ms", tone: "warn" });
    expect(auditResult({ kind: "denied", exit_code: null, duration_ms: null, reason: "岗位没有授权" }).tone).toBe("danger");
    expect(auditResult({ kind: "test", exit_code: 1, duration_ms: null, reason: "auth_failed" }).text).toBe("失败（auth_failed）");
    expect(auditResult({ kind: "exec", exit_code: null, duration_ms: null, reason: "", detail: { state: "running" } })).toEqual({ text: "进行中 / 未结束", tone: "muted" });
    expect(auditResult({ kind: "shell", exit_code: null, duration_ms: 1500, reason: "", detail: { signal: "TERM" } })).toEqual({ text: "被信号 TERM 中断 · 1.5 s", tone: "warn" });
    expect(auditResult({ kind: "exec", exit_code: 0, duration_ms: 10, reason: "", detail: { state: "running" } }).text).toBe("退出码 0 · 10 ms");
    expect(auditWho({ employee: "user", role: "" })).toBe("你");
    expect(auditWho({ employee: "dev-1", role: "dev" })).toBe("dev-1（dev）");
  });
});

describe("role template servers", () => {
  const coord = { ...newRole([], "#000"), tier: "coordinator" as const, role: "coordinator", title: "统筹", platform_only: true };
  const lead = { ...newRole([], "#000"), tier: "lead" as const, role: "lead", title: "组长", read_only: true };
  const dev = { ...newRole([], "#000"), role: "dev", title: "开发" };
  const review = { ...dev, role: "review", title: "审查", read_only: true };
  const flagged = { ...dev, role: "ro", title: "只读", read_only: true };

  it("lets every role have servers", () => {
    const servers = ["prod"];
    expect(roleProblems([{ ...coord, servers }, { ...lead, servers }, { ...dev, servers }, { ...review, servers }, { ...flagged, servers }])).toEqual([]);
  });
  it("notes a built-in role that can reach servers and a role that cannot run ssh", () => {
    expect(serverNote(dev)).toBe("");
    expect(serverNote(review)).toContain("执行不了 ssh");
    expect(serverNote(coord)).toContain("执行不了 ssh"); // its default template
    expect(serverNote(lead)).toContain("执行不了 ssh"); // its default template
    expect(serverNote({ ...coord, platform_only: false })).toContain("能直接登录服务器");
    expect(serverNote({ ...lead, read_only: false })).toContain("能直接登录服务器");
    expect(serverNote({ ...dev, platform_only: true })).toContain("执行不了 ssh");
    expect(grantNotes([coord, { ...lead, read_only: false }, dev, review], ["lead", "dev", "review"])).toEqual([
      "组长：打开后这个岗位能直接登录服务器执行命令。",
      "审查：只读或只用平台工具的岗位执行不了 ssh，要用服务器请先关掉。",
    ]);
  });
  it("shows every template on a server card, all of them tickable", () => {
    expect(serverRoleOptions([coord, lead, dev, review], ["dev"])).toEqual([
      { role: "coordinator", title: "统筹", tier: "coordinator", on: false },
      { role: "lead", title: "组长", tier: "lead", on: false },
      { role: "dev", title: "开发", tier: "member", on: true },
      { role: "review", title: "审查", tier: "member", on: false },
    ]);
  });
  it("matches every project's servers query and nothing else", () => {
    expect(isProjectServersKey(keys.projectServers("p1"))).toBe(true);
    expect(isProjectServersKey(keys.servers)).toBe(false);
    expect(isProjectServersKey(["p", "p1", "threads"])).toBe(false);
  });
});

describe("withGrants", () => {
  it("shows the grants on the view, skipping servers no longer available", () => {
    const view = { servers: [], available: [saved, { ...saved, id: "srv_2" }], roles: [] };
    expect(withGrants(view, [{ server_id: "srv_2", roles: ["dev"] }, { server_id: "gone", roles: [] }]).servers).toEqual([{ server: { ...saved, id: "srv_2" }, roles: ["dev"] }]);
  });
});
