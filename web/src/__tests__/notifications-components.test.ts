// @vitest-environment jsdom
// 设置 → 通知 (load, switches saved at once, test, removing a device), 管理 → 推送通知 (APNs form, write-only key),
// and the shell's NotificationRuntime (stream frames → banner → 去处理, clicked notifications, the permission prompt).
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Component } from "vue";
import { createMemoryHistory, createRouter, type Router } from "vue-router";
import type { MyNotificationsView, PushAdminView, PushDeviceView } from "@/api/views";
import NotificationRuntime from "@/components/app/notifications/NotificationRuntime.vue";
import { banners, emitNotification, PROMPT_DISMISSED } from "@/lib/notifications";
import { permission } from "@/lib/pushDevice";
import { toast } from "@/lib/toast";
import PushSettings from "@/pages/admin/PushSettings.vue";
import Notifications from "@/pages/settings/Notifications.vue";

type Route = [method: string, path: RegExp, body: unknown];

function api(routes: Route[]) {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const path = new URL(req.url).pathname;
    const hit = routes.find(([m, re]) => m === req.method && re.test(path));
    const body = hit && typeof hit[2] === "function" ? await (hit[2] as (r: Request) => unknown)(req) : hit?.[2];
    return new Response(JSON.stringify(body ?? {}), { status: hit ? 200 : 404, headers: { "Content-Type": "application/json" } });
  });
}

const sent = async (spy: ReturnType<typeof api>, method: string, re: RegExp) => {
  const reqs = spy.mock.calls.map((c) => c[0] as Request).filter((r) => r.method === method && re.test(new URL(r.url).pathname));
  return Promise.all(reqs.map((r) => r.clone().text().then((t) => (t ? JSON.parse(t) : null))));
};

function mountWith(c: Component, path = "/") {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
  void router.push(path);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const w = mount(c, { global: { plugins: [[VueQueryPlugin, { queryClient }], router, ElementPlus] as never[] }, attachTo: document.body });
  return { w, router };
}

const MINE: MyNotificationsView = {
  settings: {
    enabled: true,
    types: { question: true, approval: true, acceptance: true, ai_request: false },
    dnd: { enabled: false, start: "23:00", end: "08:00", timezone: "Asia/Shanghai" },
    muted_projects: [],
  },
  push: { vapid_public_key: "", apns_configured: false },
  unread_total: 0,
};
const DEVICES: PushDeviceView[] = [
  { id: "d1", platform: "ios", device_name: "iOS App", current_session: false, last_active_at: "2026-12-06T00:00:00Z", created_at: "2026-12-01T00:00:00Z" },
  { id: "d2", platform: "web", device_name: "Chrome · macOS", current_session: true, last_active_at: "2026-12-06T00:00:00Z", created_at: "2026-12-01T00:00:00Z" },
];
const PROJECTS = [
  { id: "p1", kind: "project", name: "agent team", archived: false, waiting: 1, repos: [] },
  { id: "s1", kind: "session", name: "会话", archived: false, waiting: 0, repos: [] },
];

beforeEach(() => {
  document.cookie = "agent_teams_csrf=tok";
  localStorage.clear();
  banners.value = [];
  permission.value = "unsupported";
});
afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
  delete (window as { agentTeamsDesktop?: unknown }).agentTeamsDesktop;
  delete (window as { agentTeamsHost?: unknown }).agentTeamsHost;
});
enableAutoUnmount(afterEach);

describe("设置 → 通知", () => {
  const routes = (): Route[] => [
    ["GET", /\/api\/me\/notifications$/, MINE],
    ["PUT", /\/api\/me\/notifications$/, async (r: Request) => ({ ...MINE, settings: await r.clone().json() })],
    ["GET", /\/api\/me\/push-devices$/, { items: DEVICES }],
    ["DELETE", /\/api\/me\/push-devices\/d1$/, {}],
    ["POST", /\/api\/me\/notifications\/test$/, { sent: 2, sse: true }],
    ["GET", /\/api\/projects$/, PROJECTS],
  ];

  it("shows this browser, the switches, muted projects and devices", async () => {
    api(routes());
    const { w } = mountWith(Notifications);
    await flushPromises();
    expect(w.get("[data-device-status]").text()).toBe("这个浏览器不支持系统通知");
    expect(w.text()).toContain("服务器没有 Web 推送密钥");
    expect(w.findAll("[data-notify-type]").map((s) => s.attributes("data-notify-type"))).toEqual(["question", "approval", "acceptance", "ai_request"]);
    expect(w.findAll("[data-mute]").map((s) => s.attributes("data-mute"))).toEqual(["p1"]);
    expect(w.findAll("[data-push-device]").map((d) => d.text())).toEqual([expect.stringContaining("iOS App"), expect.stringContaining("当前设备")]);
  });

  it("saves a switch at once with the whole settings", async () => {
    const spy = api(routes());
    const { w } = mountWith(Notifications);
    await flushPromises();
    await w.get("[data-notify-type='ai_request']").trigger("click");
    await w.get("[data-mute='p1']").trigger("click");
    await flushPromises();
    const puts = await sent(spy, "PUT", /\/api\/me\/notifications$/);
    expect(puts[0].types.ai_request).toBe(true);
    expect(puts[1]).toMatchObject({ enabled: true, muted_projects: ["p1"], types: { ai_request: true } });
  });

  it("sends a test notification and removes a device", async () => {
    const ok = vi.spyOn(toast, "success").mockImplementation(() => undefined as never);
    const spy = api(routes());
    const { w } = mountWith(Notifications);
    await flushPromises();
    await w.get("[data-push-test]").trigger("click");
    await flushPromises();
    expect(ok).toHaveBeenCalledWith("已发送到 2 台设备");
    await w.findAll("[data-push-device]")[0].get("button").trigger("click");
    await flushPromises();
    expect(spy.mock.calls.some((c) => (c[0] as Request).method === "DELETE" && (c[0] as Request).url.endsWith("/api/me/push-devices/d1"))).toBe(true);
  });

  it("turns on iOS push from the app: asks the system, registers the token", async () => {
    vi.spyOn(toast, "success").mockImplementation(() => undefined as never);
    const requestPushPermission = vi.fn(async () => ({ permission: "granted" as const, token: "tok", apnsEnv: "sandbox" as const }));
    (window as { agentTeamsHost?: unknown }).agentTeamsHost = { pushStatus: async () => ({ supported: true, permission: "prompt" }), requestPushPermission };
    const spy = api([...routes(), ["POST", /\/api\/me\/push-devices$/, DEVICES[0]]]);
    const { w } = mountWith(Notifications);
    await flushPromises();
    expect(w.get("[data-device-status]").text()).toBe("未开启");
    expect(w.text()).toContain("管理员尚未配置服务端 APNs 密钥");
    await w.get("[data-push-enable]").trigger("click");
    await flushPromises();
    expect(await sent(spy, "POST", /\/api\/me\/push-devices$/)).toEqual([{ platform: "ios", apns_token: "tok", apns_env: "sandbox", device_name: "iOS App" }]);
    expect(w.get("[data-device-status]").text()).toBe("已开启 iOS 推送");
  });
});

describe("管理 → 推送通知", () => {
  const VIEW: PushAdminView = {
    apns_enabled: false, team_id: "", key_id: "", bundle_id: "", default_env: "production",
    key_set: true, usable: false, vapid_public_key: "BPub", updated_at: "",
  };

  it("saves the APNs fields; the key only goes when filled in", async () => {
    const spy = api([
      ["GET", /\/api\/admin\/push$/, VIEW],
      ["PUT", /\/api\/admin\/push$/, VIEW],
    ]);
    const { w } = mountWith(PushSettings);
    await flushPromises();
    expect(w.text()).toContain("私钥已加密保存");
    expect(w.get("[data-testid='push-vapid']").text()).toContain("已就绪");
    expect((w.get("[data-testid='push-p8']").element as HTMLTextAreaElement).value).toBe("");
    await w.get("input[placeholder='ABCDE12345']").setValue("ABCDE12345");
    await w.get("[data-testid='push-save']").trigger("click");
    await flushPromises();
    await w.get("[data-testid='push-p8']").setValue("-----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY-----");
    await w.get("[data-testid='push-save']").trigger("click");
    await flushPromises();
    const puts = await sent(spy, "PUT", /\/api\/admin\/push$/);
    expect(puts[0]).toEqual({ apns_enabled: false, team_id: "ABCDE12345", key_id: "", bundle_id: "", default_env: "production" });
    expect(puts[1].private_key_p8).toContain("BEGIN PRIVATE KEY");
  });
});

describe("NotificationRuntime", () => {
  it("draws a banner for a stream frame the browser cannot show; 去处理 opens its page", async () => {
    api([["GET", /\/api\/projects$/, []]]);
    const { w, router } = mountWith(NotificationRuntime);
    await flushPromises();
    emitNotification({ op: "send", id: "n1", tag: "q-1", kind: "question", title: "需要你决定", body: "选 A", url: "/projects/p1/threads/3?card=q1" });
    await flushPromises();
    expect(w.get("[data-notification-banner]").text()).toContain("需要你决定");
    await w.get("[data-banner-open]").trigger("click");
    await flushPromises();
    expect((router as Router).currentRoute.value.fullPath).toBe("/projects/p1/threads/3?card=q1");
    expect(w.find("[data-notification-banner]").exists()).toBe(false);
  });

  it("follows a clicked desktop notification, only to an address on this site", async () => {
    let open: (url: string) => void = () => {};
    (window as { agentTeamsDesktop?: unknown }).agentTeamsDesktop = { onNavigate: (cb: (u: string) => void) => ((open = cb), () => {}) };
    api([["GET", /\/api\/projects$/, []]]);
    const { router } = mountWith(NotificationRuntime);
    await flushPromises();
    open("//evil.example/x");
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/");
    open("/projects/p1/threads/3?card=review");
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/projects/p1/threads/3?card=review");
  });

  it("offers notifications only once something waits, and 暂不 keeps it away", async () => {
    (window as { agentTeamsHost?: unknown }).agentTeamsHost = { pushStatus: async () => ({ supported: true, permission: "prompt" }) };
    api([["GET", /\/api\/projects$/, PROJECTS]]);
    const { w } = mountWith(NotificationRuntime);
    await flushPromises();
    expect(w.text()).toContain("开启系统通知，有需要你拍板的问题或审批时第一时间提醒你");
    await w.get("[data-prompt-later]").trigger("click");
    expect(w.find("[data-notification-prompt]").exists()).toBe(false);
    expect(localStorage.getItem(PROMPT_DISMISSED)).toBe("1");
  });

  it("stays quiet with nothing waiting", async () => {
    (window as { agentTeamsHost?: unknown }).agentTeamsHost = { pushStatus: async () => ({ supported: true, permission: "prompt" }) };
    api([["GET", /\/api\/projects$/, [{ ...PROJECTS[0], waiting: 0 }]]]);
    const { w } = mountWith(NotificationRuntime);
    await flushPromises();
    expect(w.find("[data-notification-prompt]").exists()).toBe(false);
  });
});
