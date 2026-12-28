// Remote servers (api.md §3.9.1, 任务 #38): the form rules of the 服务器 settings page, test
// connection results and the access log, as plain functions (tested in servers.test.ts).
// A 服务器 is a remote machine employees reach over SSH through the console; a 节点 is a machine
// that runs agents. The credential is write-only: the page never has it after saving.
import { $t, serverText } from "@/i18n";
import type { QueryKey } from "@tanstack/vue-query";
import type { GrantableRoleView, ProjectServersView, RoleView, ServerTestResult, ServerView, SshAuditView } from "@/api/views";
import { roleName } from "@/lib/roles";

export type AuthKind = "password" | "private_key";

export const AUTH_LABEL: Record<AuthKind, string> = { password: $t("密码"), private_key: $t("SSH 密钥") };

export const SERVER_NAME = /^[a-z0-9][a-z0-9-]{0,62}$/;

/** keyId: a key of the SSH key list (private_key); the private key itself is never in this form.
 * viaId: the jump server the console connects through, "" = directly. */
export interface ServerForm {
  name: string;
  host: string;
  port: number;
  username: string;
  viaId: string;
  kind: AuthKind;
  password: string;
  keyId: string;
}

export const emptyServerForm = (): ServerForm => ({ name: "", host: "", port: 22, username: "", viaId: "", kind: "password", password: "", keyId: "" });

/** The edit form of a saved server: the password empty ("已保存，留空不修改"), its SSH key picked. */
export const serverForm = (s: ServerView): ServerForm => ({ ...emptyServerForm(), name: s.name, host: s.host, port: s.port, username: s.username, viaId: s.via_server_id ?? "", kind: s.auth_kind, keyId: s.ssh_key?.id ?? "" });

const trimmed = (f: ServerForm) => ({ name: f.name.trim(), host: f.host.trim(), username: f.username.trim() });

const addressChanged = (saved: ServerView, f: ServerForm): boolean => {
  const t = trimmed(f);
  return t.host !== saved.host || Number(f.port) !== saved.port || t.username !== saved.username || f.viaId !== (saved.via_server_id ?? "");
};

/** The credential must be (re)entered: always for a new server and on a change of auth kind. A password
 * is sealed for host, port and user, so changing them (or the jump server: another way in may be another
 * machine) needs it again; a key of the list does not (only
 * a server whose key was deleted, or one not moved to the list yet, must pick one). */
export function credentialRequired(saved: ServerView | null, f: ServerForm): boolean {
  if (!saved || f.kind !== saved.auth_kind) return true;
  if (f.kind === "password") return addressChanged(saved, f);
  return saved.key_missing || (!saved.ssh_key && addressChanged(saved, f));
}

/** A password was typed, or a key picked. */
export const credentialFilled = (f: ServerForm): boolean => (f.kind === "password" ? f.password !== "" : f.keyId !== "");

/** The first problem of the form, or "" when it can be submitted. */
export function serverFormProblem(saved: ServerView | null, f: ServerForm): string {
  const t = trimmed(f);
  if (!SERVER_NAME.test(t.name)) return $t("名称只能用小写字母、数字和 -，以字母或数字开头（会话里用 ssh 名称 连接）");
  if (!t.host) return $t("请填写主机");
  if (/\s/.test(t.host) || t.host.startsWith("-")) return $t("主机格式不对");
  const port = Number(f.port);
  if (!Number.isInteger(port) || port < 1 || port > 65535) return $t("端口要在 1–65535 之间");
  if (!t.username) return $t("请填写用户名");
  if (!credentialRequired(saved, f) || credentialFilled(f)) return "";
  if (f.kind === "private_key") return $t("请选择一把 SSH 密钥");
  return saved ? $t("改了主机、端口、连接方式、用户或认证方式，要重新填写凭证") : $t("请填写密码");
}

type Auth = { kind: "password"; password: string } | { kind: "private_key"; key_id: string };

const auth = (f: ServerForm): Auth => (f.kind === "password" ? { kind: "password", password: f.password } : { kind: "private_key", key_id: f.keyId });

/** POST /api/servers body. */
export function createBody(f: ServerForm) {
  const t = trimmed(f);
  return { name: t.name, host: t.host, port: Number(f.port), username: t.username, ...(f.viaId && { via_server_id: f.viaId }), auth: auth(f) };
}

/** The form sends a credential: required, a new password typed, or another key picked. */
const credentialChanged = (saved: ServerView, f: ServerForm): boolean =>
  credentialRequired(saved, f) || (f.kind === "password" ? f.password !== "" : f.keyId !== "" && f.keyId !== saved.ssh_key?.id);

/** PATCH /api/servers/{id} body: only what changed, and the credential when it changed or is required. */
export function patchBody(saved: ServerView, f: ServerForm) {
  const t = trimmed(f);
  const out: { name?: string; host?: string; port?: number; username?: string; via_server_id?: string; auth?: Auth } = {};
  if (t.name !== saved.name) out.name = t.name;
  if (t.host !== saved.host) out.host = t.host;
  if (Number(f.port) !== saved.port) out.port = Number(f.port);
  if (t.username !== saved.username) out.username = t.username;
  if (f.viaId !== (saved.via_server_id ?? "")) out.via_server_id = f.viaId;
  if (credentialChanged(saved, f)) out.auth = auth(f);
  return out;
}

export const endpoint = (s: Pick<ServerView, "host" | "port" | "username">): string => `${s.username}@${s.host}${s.port === 22 ? "" : `:${s.port}`}`;

// ---- jump servers -----------------------------------------------------------------------

/** The servers `saved` (null = a new one) may connect through, by the server's rules (store checkJump):
 * not itself, and none that needs a jump server too. None at all while others connect through it (usedBy). */
export function jumpOptions(all: ServerView[], saved: ServerView | null): { options: ServerView[]; usedBy: string[] } {
  const usedBy = saved ? all.filter((s) => s.via_server_id === saved.id).map((s) => s.name) : [];
  return { options: usedBy.length ? [] : all.filter((s) => s.id !== saved?.id && !s.via_server_id), usedBy };
}

/** The name of the server s is reached through, "" when directly. */
export const viaName = (s: ServerView, all: ServerView[]): string => (s.via_server_id ? (all.find((x) => x.id === s.via_server_id)?.name ?? s.via_server_id) : "");

// ---- test connection --------------------------------------------------------------------

export type Tone = "ok" | "warn" | "danger";

export interface TestView {
  tone: Tone;
  title: string;
  detail: string;
  /** A host key to show prominently (type + fingerprint) and have the user check. */
  hostKey?: { type: string; fingerprint: string; pinnedNow: boolean };
  /** host_key_mismatch: the fingerprint that was pinned before. */
  expected?: string;
  /** Offer “重置主机密钥”. */
  canReset: boolean;
}

const ERROR_TITLE: Record<string, string> = {
  host_key_mismatch: $t("主机密钥不一致，已拒绝连接"),
  host_key_invalid: $t("已固定的主机密钥校验不通过"),
  auth_failed: $t("认证失败"),
  address_blocked: $t("地址不允许"),
  resolve_failed: $t("主机名解析不到"),
  connect_failed: $t("连不上"),
  timeout: $t("连接超时"),
  handshake_failed: $t("SSH 握手失败"),
  credential_unreadable: $t("保存的凭证解不开"),
  jump_failed: $t("跳板连不上，还没有连到目标服务器"),
  ssh_key_deleted: $t("SSH 密钥已删除：请编辑这台服务器，选择另一把密钥"),
};

/** How a test connection result is shown. */
export function testView(r: ServerTestResult): TestView {
  const hostKey = r.host_key_fp ? { type: r.host_key_type ?? "", fingerprint: r.host_key_fp, pinnedNow: r.host_key_pinned } : undefined;
  if (r.ok) {
    return {
      tone: "ok",
      title: $t("连接成功 · {latency_ms} ms", { latency_ms: r.latency_ms }),
      detail: r.host_key_pinned ? $t("第一次连接：已把下面的主机密钥固定下来，以后指纹不一致会拒绝连接。请到服务器上核对指纹。") : $t("主机密钥与已固定的一致，凭证登录成功。"),
      hostKey,
      canReset: false,
    };
  }
  const error = r.error ?? "";
  const mismatch = error === "host_key_mismatch";
  return {
    tone: mismatch || error === "host_key_invalid" ? "danger" : "warn",
    title: ERROR_TITLE[error] ?? $t("测试失败"),
    detail: serverText(r.text, r.message ?? ""),
    hostKey,
    expected: mismatch ? r.expected_host_key_fp : undefined,
    canReset: mismatch || error === "host_key_invalid",
  };
}

/** The command that prints the host key fingerprint on the server, for the user to compare. */
export function fingerprintCommand(type: string): string {
  const file = { "ssh-ed25519": "ed25519", "ecdsa-sha2-nistp256": "ecdsa", "ssh-rsa": "rsa", "rsa-sha2-512": "rsa", "rsa-sha2-256": "rsa" }[type] ?? "ed25519";
  return `ssh-keygen -lf /etc/ssh/ssh_host_${file}_key.pub`;
}

// ---- project grants ---------------------------------------------------------------------

export interface Grant {
  server_id: string;
  roles: string[];
}

/** The PUT body after ticking a server on or off. */
export function toggleServer(list: Grant[], serverId: string, on: boolean): Grant[] {
  const rest = list.filter((g) => g.server_id !== serverId);
  return on ? [...rest, { server_id: serverId, roles: list.find((g) => g.server_id === serverId)?.roles ?? [] }] : rest;
}

/** The PUT body after ticking a role of a server on or off. */
export function toggleRole(list: Grant[], serverId: string, role: string, on: boolean): Grant[] {
  return list.map((g) => {
    if (g.server_id !== serverId) return g;
    const roles = g.roles.filter((r) => r !== role);
    return { ...g, roles: on ? [...roles, role].sort() : roles };
  });
}

/** The PUT body without roles that no longer exist (removed since they were granted), so one stale
 * grant does not make every save fail with 422 role_not_grantable. */
export function knownRolesOnly(list: Grant[], roles: Pick<GrantableRoleView, "role">[]): Grant[] {
  const ok = new Set(roles.map((r) => r.role));
  return list.map((g) => ({ ...g, roles: g.roles.filter((r) => ok.has(r)) }));
}

/** The project's server view with these grants (an unsaved tick shown at once): available servers only, in grant order. */
export function withGrants(view: ProjectServersView, list: Grant[]): ProjectServersView {
  const byId = new Map(view.available.map((s) => [s.id, s]));
  return { ...view, servers: list.flatMap((g) => (byId.has(g.server_id) ? [{ server: byId.get(g.server_id)!, roles: g.roles }] : [])) };
}

// ---- access log -------------------------------------------------------------------------

export const AUDIT_KINDS: { value: string; label: string }[] = [
  { value: "exec", label: $t("执行命令") },
  { value: "shell", label: $t("交互 shell") },
  { value: "subsystem", label: $t("文件传输") },
  { value: "forward", label: $t("端口转发") },
  { value: "connect", label: $t("连接") },
  { value: "disconnect", label: $t("断开") },
  { value: "denied", label: $t("被拒绝") },
  { value: "auth_fail", label: $t("认证失败") },
  { value: "host_key_mismatch", label: $t("主机密钥不符") },
  { value: "test", label: $t("测试连接") },
];

export const auditKindLabel = (kind: string): string => AUDIT_KINDS.find((k) => k.value === kind)?.label ?? kind;

/** The result column of an access log row. An exec / shell / sftp / forward row is written when it starts
 * (detail.state = "running") and completed when it ends; still running with no exit code means the
 * command is running now, or the console restarted before it could complete the row. */
export function auditResult(
  a: Pick<SshAuditView, "kind" | "exit_code" | "duration_ms" | "reason"> & { detail?: SshAuditView["detail"] },
): { text: string; tone: Tone | "muted" } {
  if (a.detail?.state === "running" && a.exit_code == null) return { text: $t("进行中 / 未结束"), tone: "muted" };
  const signal = typeof a.detail?.signal === "string" && a.detail.signal ? a.detail.signal : "";
  const took = a.duration_ms != null ? ` · ${a.duration_ms < 1000 ? `${a.duration_ms} ms` : `${(a.duration_ms / 1000).toFixed(1)} s`}` : "";
  if (["denied", "auth_fail", "host_key_mismatch"].includes(a.kind)) return { text: a.reason || auditKindLabel(a.kind), tone: "danger" };
  if (a.kind === "forward" && a.reason) return { text: a.reason, tone: "warn" };
  if (a.kind === "connect" && typeof a.detail?.jump === "string") return { text: $t("经由 {name}", { name: a.detail.jump }), tone: "muted" };
  if (a.kind === "test") return a.exit_code === 0 ? { text: $t("成功{took}", { took }), tone: "ok" } : { text: $t("失败{n}{took}", { n: a.reason ? `（${a.reason}）` : "", took }), tone: "warn" };
  if (a.exit_code == null) {
    if (signal) return { text: $t("被信号 {signal} 中断{took}", { signal, took }), tone: "warn" };
    return { text: took ? took.slice(3) : "—", tone: "muted" };
  }
  return { text: $t("退出码 {exit_code}{took}", { exit_code: a.exit_code, took }), tone: a.exit_code === 0 ? "ok" : "warn" };
}

/** Who did it: the employee (and role), or 你 for the user's own test connections. */
export const auditWho = (a: Pick<SshAuditView, "employee" | "role">): string => (a.employee === "user" ? $t("你") : a.role ? `${a.employee}（${a.role}）` : a.employee || "—");

/** A role template as a tick box on a server card (能访问的岗位): every role can be ticked. */
export type ServerRoleOption = Pick<RoleView, "role" | "tier"> & { title: string; on: boolean };

export function serverRoleOptions(roles: RoleView[], ticked: string[]): ServerRoleOption[] {
  return roles.map((r) => ({ role: r.role, title: roleName(r), tier: r.tier, on: ticked.includes(r.role) }));
}

/** The query of one project's servers (keys.projectServers): refreshed for every project after 更新所有项目的服务器权限. */
export const isProjectServersKey = (key: QueryKey): boolean => key.length === 3 && key[0] === "p" && key[2] === "servers";
