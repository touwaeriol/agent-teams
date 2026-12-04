// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { client, unwrap } from "@/api/client";
import { createFetchEventSource } from "@/lib/fetchSse";
import {
  apiOrigin,
  apiUrl,
  bearerToken,
  configureRuntimeForTests,
  initClientRuntime,
  isNativeClient,
  mediaTicket,
  mediaUrl,
} from "@/lib/runtimeOrigin";

describe("runtimeOrigin and native Bearer client", () => {
  afterEach(() => {
    configureRuntimeForTests();
    vi.restoreAllMocks();
  });

  it("stays in same-origin browser mode without agentTeamsHost", async () => {
    expect(await initClientRuntime({})).toBe(true);
    expect(isNativeClient()).toBe(false);
    expect(apiOrigin()).toBe("");
    expect(apiUrl("/api/me")).toBe("/api/me");
    expect(mediaUrl("/api/attachments/a1")).toBe("/api/attachments/a1");
  });

  it("opens the server picker when native shell has no saved server", async () => {
    const showConnect = vi.fn();
    const ready = await initClientRuntime({
      agentTeamsHost: {
        getState: async () => ({ server: null }),
        showConnect,
      },
    });
    expect(ready).toBe(false);
    expect(showConnect).toHaveBeenCalledOnce();
  });

  it("rewrites API calls to the remote server, stores login token/ticket, and clears on logout", async () => {
    const setAuth = vi.fn();
    await initClientRuntime({
      agentTeamsHost: {
        getState: async () => ({ server: "https://agent.example.com/" }),
        setAuth,
        showConnect: vi.fn(),
      },
    });
    expect(isNativeClient()).toBe(true);
    expect(apiOrigin()).toBe("https://agent.example.com");

    const seen: Request[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const req = input as Request;
      seen.push(req);
      const u = new URL(req.url);
      if (u.pathname === "/auth/login") {
        return new Response(JSON.stringify({ id: "u1", email: "a@b.c", role: "admin", active: true, must_change_password: false, created_at: "" }), {
          status: 200,
          headers: { "Content-Type": "application/json", "X-Session-Token": "tok_123", "X-Media-Ticket": "tkt_456" },
        });
      }
      if (u.pathname === "/api/me") {
        return new Response(JSON.stringify({ id: "u1", email: "a@b.c", role: "admin", active: true, must_change_password: false, created_at: "" }), {
          status: 200,
          headers: { "Content-Type": "application/json", "X-Media-Ticket": "tkt_789" },
        });
      }
      return new Response(null, { status: 204 });
    });

    await unwrap(client.POST("/auth/login", { body: { email: "a@b.c", password: "password123" } }));
    expect(seen[0]!.url).toBe("https://agent.example.com/auth/login");
    expect(seen[0]!.headers.get("X-Client-Auth")).toBe("bearer");
    expect(seen[0]!.credentials).toBe("omit");
    expect(bearerToken()).toBe("tok_123");
    expect(mediaTicket()).toBe("tkt_456");
    expect(setAuth).toHaveBeenCalledWith({ token: "tok_123", ticket: "tkt_456" });
    expect(mediaUrl("/api/attachments/img_1?download=1")).toBe("https://agent.example.com/api/attachments/img_1?download=1&ticket=tkt_789".replace("tkt_789", "tkt_456"));

    await unwrap(client.GET("/api/me"));
    expect(seen[1]!.url).toBe("https://agent.example.com/api/me");
    expect(seen[1]!.headers.get("Authorization")).toBe("Bearer tok_123");
    expect(mediaTicket()).toBe("tkt_789");

    await unwrap(client.POST("/auth/logout"));
    expect(bearerToken()).toBe("");
    expect(mediaTicket()).toBe("");
  });

  it("streams SSE over fetch with Authorization: Bearer", async () => {
    const encoder = new TextEncoder();
    const chunks = [
      ": keepalive\n",
      "id: 41\nevent: status\ndata: {\"ok\":",
      "true}\n\nid: 42\nevent: note\ndata: line1\ndata: line2\n\n",
    ];
    let gotHeaders: HeadersInit | undefined;
    const stream = new ReadableStream<Uint8Array>({
      start(ctrl) {
        for (const c of chunks) ctrl.enqueue(encoder.encode(c));
      },
    });
    const fetcher = vi.fn(async (_url: RequestInfo | URL, init?: RequestInit) => {
      gotHeaders = init?.headers;
      return new Response(stream, { status: 200, headers: { "Content-Type": "text/event-stream" } });
    }) as unknown as typeof fetch;

    const events: { type: string; data: string; id: string }[] = [];
    const es = createFetchEventSource("https://agent.example.com/api/events", { token: () => "tok_sse", fetcher });
    es.addEventListener("status", (e: Event) => {
      const m = e as MessageEvent;
      events.push({ type: "status", data: m.data, id: m.lastEventId });
    });
    es.addEventListener("note", (e: Event) => {
      const m = e as MessageEvent;
      events.push({ type: "note", data: m.data, id: m.lastEventId });
    });

    await vi.waitFor(() => expect(events).toHaveLength(2));
    es.close();
    expect((gotHeaders as Record<string, string>).Authorization).toBe("Bearer tok_sse");
    expect(events).toEqual([
      { type: "status", data: '{"ok":true}', id: "41" },
      { type: "note", data: "line1\nline2", id: "42" },
    ]);
    expect(es.readyState).toBe(2);
  });
});
