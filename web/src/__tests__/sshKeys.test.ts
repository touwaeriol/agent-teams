// @vitest-environment jsdom
// SSH keys (任务 #163): the add form, the create answer split, 409 errors, labels and the one download.
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, toApiError } from "@/api/client";
import type { ServerView, SshKeyCreated, SshKeyView } from "@/api/views";
import { testView } from "@/lib/servers";
import {
  authorizedKeysCommand, deleteKeyText, emptyKeyForm, existingKey, fingerprintTail, keyBody, keyFileName, keyFileText, keyFormProblem, keyType, nameTaken, readTextFile, saveTextFile,
  serverKeyLine, serversTab, splitCreated, usedByText,
} from "@/lib/sshKeys";

const deployKey: SshKeyView = {
  id: "sk_1", name: "deploy-ed25519", kind: "ed25519", bits: 256, fingerprint: "SHA256:mD2cJ6v0pB+u8Q1t3wK0yZr5XhLwq9nEf9Aq", public_key: "ssh-ed25519 AAAAC3Nza deploy",
  has_passphrase: false, generated: true, used_by: [{ id: "srv_1", name: "prod" }, { id: "srv_2", name: "staging" }], created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z",
};

afterEach(() => vi.restoreAllMocks());

describe("SSH key form", () => {
  it("needs a name, and a private key when uploading", () => {
    expect(keyFormProblem(emptyKeyForm())).toBe("请填写名称");
    expect(keyFormProblem({ ...emptyKeyForm(), name: "x".repeat(81) })).toContain("80");
    expect(keyFormProblem({ ...emptyKeyForm(), name: "laptop" })).toBe("请粘贴私钥或选择文件");
    expect(keyFormProblem({ ...emptyKeyForm(), name: "laptop", privateKey: "KEY" })).toBe("");
    expect(keyFormProblem({ ...emptyKeyForm(), name: "gen", mode: "generate" })).toBe("");
  });
  it("builds the upload and generate bodies", () => {
    expect(keyBody({ mode: "upload", name: " laptop ", privateKey: "KEY", passphrase: "" })).toEqual({ name: "laptop", private_key: "KEY" });
    expect(keyBody({ mode: "upload", name: "laptop", privateKey: "KEY", passphrase: "pp" })).toEqual({ name: "laptop", private_key: "KEY", passphrase: "pp" });
    expect(keyBody({ mode: "generate", name: "gen", privateKey: "left over", passphrase: "x" })).toEqual({ name: "gen", generate: true });
  });
  it("splits the private key off the create answer", () => {
    const created: SshKeyCreated = { ...deployKey, private_key: "-----BEGIN OPENSSH PRIVATE KEY-----" };
    const { key, privateKey } = splitCreated(created);
    expect(privateKey).toBe("-----BEGIN OPENSSH PRIVATE KEY-----");
    expect(key).toEqual(deployKey);
    expect("private_key" in key).toBe(false);
    expect(splitCreated(deployKey).privateKey).toBe("");
  });
  it("reads 409 key_exists and key_name_taken", () => {
    const exists = toApiError(409, { code: "key_exists", detail: "这把密钥已经在列表里了：laptop", message: { key: "这把密钥已经在列表里了：{name}", params: { id: "sk_9", name: "laptop" } } });
    expect(existingKey(exists)).toEqual({ id: "sk_9", name: "laptop" });
    expect(existingKey(new ApiError(409, "x", "key_name_taken"))).toBeNull();
    expect(existingKey(new Error("x"))).toBeNull();
    expect(nameTaken(new ApiError(409, "x", "key_name_taken"))).toBe(true);
    expect(nameTaken(exists)).toBe(false);
  });
});

describe("SSH key labels", () => {
  it("shows type, fingerprint tail, users and the delete warning", () => {
    expect(keyType(deployKey)).toBe("ED25519");
    expect(keyType({ kind: "rsa", bits: 4096 })).toBe("RSA 4096");
    expect(fingerprintTail(deployKey.fingerprint)).toBe("SHA256:…q9nEf9Aq");
    expect(fingerprintTail("SHA256:short")).toBe("SHA256:short");
    expect(usedByText(deployKey)).toBe("prod、staging");
    expect(usedByText({ used_by: [] })).toBe("没有服务器使用");
    expect(deleteKeyText(deployKey)).toBe("prod、staging 正在用这把密钥。删除后这些服务器将连不上，需要重新选择密钥。");
    expect(deleteKeyText({ used_by: [] })).toContain("没有服务器在用它");
    expect(authorizedKeysCommand("ssh-ed25519 AAA x")).toContain("echo 'ssh-ed25519 AAA x' >> ~/.ssh/authorized_keys");
    expect(serversTab("keys")).toBe("keys");
    expect(serversTab(undefined)).toBe("servers");
    expect(serversTab(["keys"])).toBe("servers");
  });
  it("gives a server card its key line", () => {
    const base = { auth_kind: "private_key" as const, key_missing: false, via_server_id: null, key_fingerprint: "" };
    expect(serverKeyLine({ ...base, ssh_key: { id: "sk_1", name: "deploy", kind: "ed25519", fingerprint: "SHA256:k" } })).toEqual({ name: "deploy", type: "ED25519", fingerprint: "SHA256:k" });
    expect(serverKeyLine({ ...base, key_missing: true })).toBeNull();
    expect(serverKeyLine({ ...base, key_fingerprint: "SHA256:old" })).toEqual({ name: "", type: "", fingerprint: "SHA256:old" });
    expect(serverKeyLine({ ...base, auth_kind: "password" } as Pick<ServerView, "auth_kind" | "ssh_key" | "key_missing" | "key_fingerprint">)).toBeNull();
  });
  it("explains a test connection whose key was deleted", () => {
    const v = testView({ ok: false, error: "ssh_key_deleted", message: "x", host_key_pinned: false, latency_ms: 0 });
    expect(v.title).toBe("SSH 密钥已删除：请编辑这台服务器，选择另一把密钥");
  });
});

describe("saving the private key", () => {
  it("downloads it as a local file named after the key", async () => {
    const blobs: Blob[] = [];
    URL.createObjectURL = vi.fn((b: Blob) => (blobs.push(b), "blob:x")) as typeof URL.createObjectURL;
    URL.revokeObjectURL = vi.fn();
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      expect(this.download).toBe("deploy-ed25519");
      expect(this.href).toBe("blob:x");
    });
    saveTextFile(keyFileName("deploy-ed25519"), "PEM");
    expect(click).toHaveBeenCalledTimes(1);
    expect(await readTextFile(blobs[0])).toBe("PEM\n");
    expect(URL.revokeObjectURL).toHaveBeenCalledWith("blob:x");
    expect(document.querySelector("a[download]")).toBeNull();
    expect(keyFileName("a/b c")).toBe("a_b_c");
    expect(keyFileText("PEM\n")).toBe("PEM\n");
  });
});
