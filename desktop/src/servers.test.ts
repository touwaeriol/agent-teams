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

describe("server list", () => {
  it("normalizeState keeps only bare origins, unique, at most MAX_SERVERS", () => {
    const many = Array.from({ length: 12 }, (_, i) => `https://s${i}.example`);
    const state = servers.normalizeState({ current: "https://s1.example", servers: ["https://s1.example", "https://s1.example", "javascript:alert(1)", "https://a.example/path", 7, ...many] });
    expect(state.current).toBe("https://s1.example");
    expect(state.servers).toHaveLength(servers.MAX_SERVERS);
    expect(state.servers.slice(0, 2)).toEqual(["https://s1.example", "https://s0.example"]);
  });
  it("normalizeState drops a current server that is not in the list, and garbage", () => {
    expect(servers.normalizeState({ current: "https://x.example", servers: [] })).toEqual({ current: null, servers: [] });
    expect(servers.normalizeState(null)).toEqual({ current: null, servers: [] });
    expect(servers.normalizeState("x")).toEqual({ current: null, servers: [] });
  });
  it("remember puts the server first and makes it current; forget removes it", () => {
    const start = { current: "https://a.example", servers: ["https://a.example", "https://b.example"] };
    const next = servers.remember(start, "https://b.example");
    expect(next).toEqual({ current: "https://b.example", servers: ["https://b.example", "https://a.example"] });
    expect(servers.forget(next, "https://b.example")).toEqual({ current: null, servers: ["https://a.example"] });
    expect(servers.forget(next, "https://a.example").current).toBe("https://b.example");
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
