// @vitest-environment jsdom
// 设置 → 通知 (load, switches saved at once, test, removing a device), 管理 → 推送通知 (APNs form, write-only key),
// the shell's NotificationRuntime (stream frames → in-app cards, clicked notifications), the cards themselves and the inbox's 开启系统通知.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Component } from "vue";
import { createMemoryHistory, createRouter, type Router } from "vue-router";
import type { MyNotificationsView, PushAdminView, PushDeviceView } from "@/api/views";
import EnableNotificationsButton from "@/components/app/notifications/EnableNotificationsButton.vue";
import NotificationRuntime from "@/components/app/notifications/NotificationRuntime.vue";
import NotificationToasts from "@/components/app/notifications/NotificationToasts.vue";
import { createToastStack, DURATION, inAppToasts } from "@/lib/inAppToasts";
import { emitNotification } from "@/lib/notifications";
import { toast } from "@/lib/toast";
import { permission } from "@/lib/pushDevice";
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
    types: { question: true, approval: true, acceptance: true, ai_request: false, milestone_done: true, observer_drift: true },
    digest: { enabled: true, time: "09:00" },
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
    expect(w.findAll("[data-notify-type]").map((s) => s.attributes("data-notify-type"))).toEqual(["question", "approval", "acceptance", "ai_request", "milestone_done", "observer_drift"]);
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

  it("saves the digest and the new kinds; a server from before them has no such rows", async () => {
    const spy = api(routes());
    const { w } = mountWith(Notifications);
    await flushPromises();
    await w.get("[data-notify-type='milestone_done']").trigger("click");
    w.findAllComponents({ name: "ElSelect" }).find((c) => c.props("ariaLabel") === "发送时间")!.vm.$emit("change", "07:30");
    await flushPromises();
    await w.get("[data-digest-enabled]").trigger("click");
    await flushPromises();
    const puts = await sent(spy, "PUT", /\/api\/me\/notifications$/);
    expect(puts.at(-1)).toMatchObject({ types: { milestone_done: false, observer_drift: true }, digest: { enabled: false, time: "07:30" } });
    w.unmount();

    const { digest: _, ...old } = MINE.settings;
    api([["GET", /\/api\/me\/notifications$/, { ...MINE, settings: { ...old, types: { question: true, approval: true, acceptance: true, ai_request: true } } }]]);
    const before = mountWith(Notifications).w;
    await flushPromises();
    expect(before.findAll("[data-notify-type]")).toHaveLength(4);
    expect(before.find("[data-digest-card]").exists()).toBe(false);
  });

  it("puts a refused switch back and tells why", async () => {
    const error = vi.spyOn(toast, "error").mockImplementation(() => undefined as never);
    api([...routes().filter(([m]) => m !== "PUT")]); // PUT → 404
    const { w } = mountWith(Notifications);
    await flushPromises();
    await w.get("[data-notify-enabled]").trigger("click");
    await flushPromises();
    expect(error).toHaveBeenCalled();
    expect(w.get("[data-notify-enabled]").attributes("aria-checked") ?? w.get("[data-notify-enabled] [role=switch]").attributes("aria-checked")).toBe("true");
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
  it("shows a frame as an in-app card in front (one per conversation, counted); a click opens its page and closes it", async () => {
    vi.spyOn(document, "hasFocus").mockReturnValue(true);
    api([["GET", /\/api\/projects$/, []]]);
    const { w, router } = mountWith(NotificationRuntime);
    await flushPromises();
    const frame = { op: "send", id: "n1", tag: "q-1", kind: "question", title: "agent team · #3 讨论", body: "lead-3 提问：选 A", url: "/projects/p1/threads/3?card=q1" } as const;
    emitNotification(frame);
    emitNotification({ ...frame, id: "n2", body: "lead-3 提问：选 B" });
    await flushPromises();
    const cards = document.querySelectorAll<HTMLElement>("[data-toast]");
    expect(cards).toHaveLength(1);
    expect(cards[0].textContent).toContain("agent team · #3 讨论");
    expect(cards[0].textContent).toContain("选 B");
    expect(cards[0].querySelector("[data-toast-count]")?.textContent).toBe("2");
    expect(document.querySelector(".el-message")).toBeNull();
    cards[0].click();
    await flushPromises();
    expect((router as Router).currentRoute.value.fullPath).toBe("/projects/p1/threads/3?card=q1");
    expect(inAppToasts.shown.value).toEqual([]);
    w.unmount();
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
});

describe("收件箱 → 开启系统通知", () => {
  const ios = (requestPushPermission = vi.fn()) =>
    ((window as { agentTeamsHost?: unknown }).agentTeamsHost = { pushStatus: async () => ({ supported: true, permission: "prompt" }), requestPushPermission });

  it("shows only while the device can still ask", async () => {
    ios();
    permission.value = "prompt";
    const { w } = mountWith(EnableNotificationsButton);
    expect(w.find("[data-enable-notifications]").exists()).toBe(true);
    for (const p of ["granted", "denied", "unsupported"] as const) {
      permission.value = p;
      await flushPromises();
      expect(w.find("[data-enable-notifications]").exists()).toBe(false);
    }
  });

  it("is never offered in the desktop client", () => {
    (window as { agentTeamsDesktop?: unknown }).agentTeamsDesktop = {};
    permission.value = "prompt";
    const { w } = mountWith(EnableNotificationsButton);
    expect(w.find("[data-enable-notifications]").exists()).toBe(false);
  });

  it("asks the system and registers the device", async () => {
    const ok = vi.spyOn(toast, "success").mockImplementation(() => undefined as never);
    ios(vi.fn(async () => ({ permission: "granted" as const, token: "tok", apnsEnv: "sandbox" as const })));
    permission.value = "prompt";
    const spy = api([
      ["GET", /\/api\/me\/notifications$/, MINE],
      ["POST", /\/api\/me\/push-devices$/, DEVICES[0]],
    ]);
    const { w } = mountWith(EnableNotificationsButton);
    await w.get("[data-enable-notifications]").trigger("click");
    await flushPromises();
    expect(await sent(spy, "POST", /\/api\/me\/push-devices$/)).toEqual([{ platform: "ios", apns_token: "tok", apns_env: "sandbox", device_name: "iOS App" }]);
    expect(ok).toHaveBeenCalledWith("系统通知已开启");
    expect(w.find("[data-enable-notifications]").exists()).toBe(false);
  });
});

describe("NotificationToasts", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  const card = (tag: string) => ({ tag, title: `项目 · #${tag}`, body: "正文 ".repeat(80), url: `/projects/p1/threads/${tag}` });
  const mountStack = () => {
    const stack = createToastStack();
    const w = mount(NotificationToasts, { props: { stack }, attachTo: document.body });
    return { stack, w };
  };
  const touch = (y: number) => ({ touches: [{ clientY: y }] });

  it("shows three cards and 还有 N 条, closes them after DURATION unless pointed at", async () => {
    const { stack, w } = mountStack();
    ["1", "2", "3", "4"].forEach((t) => stack.show(card(t)));
    await flushPromises();
    expect(w.findAll("[data-toast]").map((c) => c.attributes("data-toast"))).toEqual(["4", "3", "2"]);
    expect(w.get("[data-toast-more]").text()).toBe("还有 1 条");
    await w.get("[data-toast='4']").trigger("mouseenter");
    vi.advanceTimersByTime(DURATION * 2);
    await flushPromises();
    expect(w.findAll("[data-toast]")).toHaveLength(3);
    await w.get("[data-toast='4']").trigger("mouseleave");
    vi.advanceTimersByTime(DURATION);
    await flushPromises();
    expect(w.find("[data-toast-more]").exists()).toBe(false);
  });

  it("closes with ×, without opening", async () => {
    const { stack, w } = mountStack();
    stack.show(card("1"));
    await flushPromises();
    await w.get("[data-toast-close]").trigger("click");
    expect(stack.shown.value).toEqual([]);
    expect(w.emitted("open")).toBeUndefined();
  });

  it("emits open with the card's url on click", async () => {
    const { stack, w } = mountStack();
    stack.show(card("5"));
    await flushPromises();
    await w.get("[data-toast='5']").trigger("click");
    expect(w.emitted("open")).toEqual([["/projects/p1/threads/5"]]);
  });

  it("goes when swiped up past the threshold, springs back otherwise", async () => {
    const { stack, w } = mountStack();
    stack.show(card("1"));
    await flushPromises();
    const el = w.get("[data-toast='1']");
    await el.trigger("touchstart", touch(100));
    await el.trigger("touchmove", touch(80));
    await el.trigger("touchend");
    expect(stack.shown.value).toHaveLength(1);
    await el.trigger("touchstart", touch(100));
    await el.trigger("touchmove", touch(30));
    await el.trigger("touchend");
    expect(stack.shown.value).toEqual([]);
  });
});

afterEach(() => inAppToasts.shown.value.forEach((t) => inAppToasts.close(t.tag)));
