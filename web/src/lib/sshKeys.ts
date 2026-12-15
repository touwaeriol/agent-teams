// SSH keys (讨论串 #163): the key list servers pick from, as plain functions (tested in sshKeys.test.ts).
// A key's private half is sealed on the server and never read back; only a newly generated key's
// private key comes once in the create answer, which splitCreated keeps out of the query caches.
import { $t } from "@/i18n";
import { ApiError } from "@/api/client";
import type { ServerView, SshKeyCreated, SshKeyView } from "@/api/views";

export type KeyMode = "upload" | "generate";

export const KEY_MODES: { id: KeyMode; label: string }[] = [
  { id: "upload", label: $t("上传私钥") },
  { id: "generate", label: $t("生成新密钥") },
];

/** The two tabs of the 服务器 page, kept in the address (?tab=keys). */
export type ServersTab = "servers" | "keys";

export const serversTab = (q: unknown): ServersTab => (q === "keys" ? "keys" : "servers");

export const KEY_NAME_MAX = 80;

/** ED25519, RSA 4096, ECDSA 256. */
export const keyType = (k: Pick<SshKeyView, "kind"> & { bits?: number }): string => (k.kind === "ed25519" || !k.bits ? k.kind.toUpperCase() : `${k.kind.toUpperCase()} ${k.bits}`);

/** The end of a fingerprint for a picker row (SHA256:…f9Aq); the full one shows on hover. */
export const fingerprintTail = (fp: string, n = 8): string => (fp.length <= n + 8 ? fp : `SHA256:…${fp.slice(-n)}`);

/** Who uses the key: server names, or a note that none does. */
export const usedByText = (k: Pick<SshKeyView, "used_by">): string => (k.used_by.length ? k.used_by.map((s) => s.name).join("、") : $t("没有服务器使用"));

/** The 删除 confirmation: the servers that lose their key, or that nobody uses it. */
export function deleteKeyText(k: Pick<SshKeyView, "used_by">): string {
  if (!k.used_by.length) return $t("没有服务器在用它。删除后私钥从平台上彻底清除、无法恢复；服务器上 authorized_keys 里的公钥请自己去删。");
  return $t("{servers} 正在用这把密钥。删除后这些服务器将连不上，需要重新选择密钥。", { servers: usedByText(k) });
}

export interface KeyForm {
  mode: KeyMode;
  name: string;
  privateKey: string;
  passphrase: string;
}

export const emptyKeyForm = (): KeyForm => ({ mode: "upload", name: "", privateKey: "", passphrase: "" });

/** The first problem of the 新增密钥 form, or "" when it can be submitted. */
export function keyFormProblem(f: KeyForm): string {
  const name = f.name.trim();
  if (!name) return $t("请填写名称");
  if ([...name].length > KEY_NAME_MAX) return $t("名称最多 {n} 个字", { n: KEY_NAME_MAX });
  if (f.mode === "upload" && !f.privateKey.trim()) return $t("请粘贴私钥或选择文件");
  return "";
}

/** POST /api/ssh-keys body. */
export function keyBody(f: KeyForm) {
  const name = f.name.trim();
  if (f.mode === "generate") return { name, generate: true };
  return { name, private_key: f.privateKey, ...(f.passphrase ? { passphrase: f.passphrase } : {}) };
}

/** The create answer split in two: the key (fine to cache and show) and the private key (generate only, once). */
export function splitCreated(r: SshKeyCreated): { key: SshKeyView; privateKey: string } {
  const { private_key: privateKey = "", ...key } = r;
  return { key, privateKey };
}

/** 409 key_exists: the key already in the list with the same fingerprint. */
export function existingKey(e: unknown): { id: string; name: string } | null {
  if (!(e instanceof ApiError) || e.code !== "key_exists" || !e.params.id) return null;
  return { id: e.params.id, name: e.params.name ?? "" };
}

/** 409 key_name_taken: shown under the name field. */
export const nameTaken = (e: unknown): boolean => e instanceof ApiError && e.code === "key_name_taken";

/** The line to add on the target, as the login user. */
export const authorizedKeysCommand = (publicKey: string): string =>
  `mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo '${publicKey}' >> ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys`;

/** Reads a picked file as text in the browser (the file itself is never uploaded). */
export function readTextFile(file: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result ?? ""));
    reader.onerror = () => reject(reader.error);
    reader.readAsText(file);
  });
}

/** A private key as saved or copied: OpenSSH refuses a key file without its final newline. */
export const keyFileText = (text: string): string => (text.endsWith("\n") ? text : `${text}\n`);

/** Saves text as a file in the browser (never sent anywhere): the one download of a generated private key. */
export function saveTextFile(name: string, text: string, doc: Document = document): void {
  const url = URL.createObjectURL(new Blob([keyFileText(text)], { type: "application/x-pem-file" }));
  const a = doc.createElement("a");
  a.href = url;
  a.download = name;
  a.rel = "noopener";
  doc.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}

/** A file name for the downloaded private key: the key's name, without path separators. */
export const keyFileName = (name: string): string => name.trim().replace(/[\\/:*?"<>|\s]+/g, "_") || "id_ed25519";

/** The server card's SSH 密钥 line: the key it logs in with, or why it has none. */
export function serverKeyLine(s: Pick<ServerView, "auth_kind" | "ssh_key" | "key_missing" | "key_fingerprint">): { name: string; type: string; fingerprint: string } | null {
  if (s.auth_kind !== "private_key" || s.key_missing) return null;
  if (s.ssh_key) return { name: s.ssh_key.name, type: keyType(s.ssh_key), fingerprint: s.ssh_key.fingerprint };
  return s.key_fingerprint ? { name: "", type: "", fingerprint: s.key_fingerprint } : null;
}
