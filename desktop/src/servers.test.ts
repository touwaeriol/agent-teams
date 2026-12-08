// Tests for the shared server-address logic and page texts in clients/connect (used by every shell).
import { createRequire } from "node:module";
import { describe, expect, it } from "vitest";
import { servers } from "./servers";

const strings = createRequire(__filename)("../../clients/connect/strings.js") as {
  TEXTS: Record<string, Record<string, string>>;
  pick: (tag: string) => string;
};

describe("toOrigin", () => {
  it("adds https:// and drops the path", () => {
    expect(servers.toOrigin(" agent.example.com/projects?x=1 ")).toEqual({ origin: "https://agent.example.com", insecure: false });
    expect(servers.toOrigin("https://Agent.Example.com:8443/")).toEqual({ origin: "https://agent.example.com:8443", insecure: false });
  });
  it("flags plain http except to this machine", () => {
    expect(servers.toOrigin("http://10.0.0.5:3011")).toEqual({ origin: "http://10.0.0.5:3011", insecure: true });
    expect(servers.toOrigin("http://localhost:5173").insecure).toBe(false);
    expect(servers.toOrigin("http://127.0.0.1:3011").insecure).toBe(false);
    expect(servers.toOrigin("http://[::1]:3011").insecure).toBe(false);
  });
  it("rejects empty, other schemes, credentials and garbage", () => {
    expect(servers.toOrigin("  ").error).toBe("empty");
    expect(servers.toOrigin(undefined).error).toBe("empty");
    expect(servers.toOrigin("ftp://a.example").error).toBe("scheme");
    expect(servers.toOrigin("file:///etc/passwd").error).toBe("scheme");
    expect(servers.toOrigin("https://user:pw@a.example").error).toBe("invalid");
    expect(servers.toOrigin("http://exa mple").error).toBe("invalid");
    expect(servers.toOrigin(`a.example/${"x".repeat(3000)}`).error).toBe("invalid");
  });
});

describe("checkHealth", () => {
  it("accepts the Agent Teams /healthz answer", () => {
    expect(servers.checkHealth(200, '{"ok":true,"version":"be5e1352"}')).toEqual({ version: "be5e1352" });
  });
  it("rejects other answers", () => {
    expect(servers.checkHealth(404, "")).toEqual({ error: "notAgentTeams", status: 404 });
    expect(servers.checkHealth(200, "<html>")).toEqual({ error: "notAgentTeams", status: 200 });
    expect(servers.checkHealth(200, '{"ok":true}')).toEqual({ error: "notAgentTeams", status: 200 });
    expect(servers.checkHealth(200, "null")).toEqual({ error: "notAgentTeams", status: 200 });
  });
});

describe("saved server", () => {
  it("normalizeState keeps one bare origin", () => {
    expect(servers.normalizeState({ server: "https://a.example" })).toEqual({ server: "https://a.example" });
  });
  it("normalizeState drops paths, other schemes and garbage", () => {
    expect(servers.normalizeState({ server: "https://a.example/path" })).toEqual({ server: null });
    expect(servers.normalizeState({ server: "javascript:alert(1)" })).toEqual({ server: null });
    expect(servers.normalizeState({ server: 7 })).toEqual({ server: null });
    expect(servers.normalizeState(null)).toEqual({ server: null });
    expect(servers.normalizeState("x")).toEqual({ server: null });
  });
});

describe("edition", () => {
  it("offers the official server and its privacy policy in the global edition and shells without one", () => {
    for (const build of [undefined, {}, { edition: "global" }, { edition: "global", privacyPage: "privacy.html" }, { edition: "other" }]) {
      expect(servers.edition(build)).toEqual({
        official: servers.OFFICIAL,
        lead: "connectLead",
        privacy: { href: `${servers.OFFICIAL}/privacy.html`, target: "_blank" },
      });
    }
  });
  it("never names the hosted server in the China edition: self-hosted lead, bundled privacy policy in place", () => {
    const cn = servers.edition({ edition: "cn", privacyPage: "privacy-cn.html" });
    expect(cn).toEqual({ official: null, lead: "connectLeadSelfHosted", privacy: { href: "privacy-cn.html", target: "_self" } });
    expect(JSON.stringify(cn)).not.toContain("prophey");
    for (const texts of Object.values(strings.TEXTS)) expect(texts[cn.lead]).toBeTruthy();
  });
});

describe("page texts", () => {
  it("every language has every key, with the same placeholders", () => {
    const keys = Object.keys(strings.TEXTS["zh-CN"]!).sort();
    for (const [lang, texts] of Object.entries(strings.TEXTS)) {
      expect(Object.keys(texts).sort(), lang).toEqual(keys);
      for (const k of keys) expect(texts[k]!.match(/\{\w+\}/g) ?? [], `${lang}.${k}`).toEqual(strings.TEXTS["zh-CN"]![k]!.match(/\{\w+\}/g) ?? []);
    }
  });
  it("picks the language from the system tag", () => {
    expect(strings.pick("zh-TW")).toBe("zh-CN");
    expect(strings.pick("ko-KR")).toBe("ko");
    expect(strings.pick("ja")).toBe("ja");
    expect(strings.pick("de-DE")).toBe("en");
    expect(strings.pick("")).toBe("en");
  });
});
