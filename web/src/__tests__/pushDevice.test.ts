// @vitest-environment jsdom
// iOS push device registration (lib/pushDevice.ts, NotificationRuntime.vue): carries bundle_id for
// the Global and China editions and omits it on older native shells that do not report one.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import NotificationRuntime from "@/components/app/notifications/NotificationRuntime.vue";
import type { ApnsEnv } from "@/lib/host";
import { enableThisDevice, permission, registerIos } from "@/lib/pushDevice";

function stubRegister() {
  const bodies: unknown[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const path = new URL(req.url).pathname;
    if (req.method === "POST" && path.endsWith("/api/me/push-devices")) {
      bodies.push(await req.clone().json());
      return new Response(
        JSON.stringify({
          id: "d1",
          platform: "ios",
          device_name: "iOS App",
          current_session: true,
          last_active_at: "2026-12-26T00:00:00Z",
          created_at: "2026-12-26T00:00:00Z",
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }
    return new Response(JSON.stringify({ unread_total: 0, items: [] }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  });
  return bodies;
}

beforeEach(() => {
  document.cookie = "agent_teams_csrf=tok";
  permission.value = "unsupported";
});

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
  delete (window as { agentTeamsHost?: unknown }).agentTeamsHost;
});

describe("iOS push bundle_id registration", () => {
  it("passes bundle_id from registerIos and enableThisDevice when reported, and omits it when absent", async () => {
    const bodies = stubRegister();
    await registerIos("aa".repeat(32), "production", "ai.prophey.agentteams.cn");
    await registerIos("bb".repeat(32), "sandbox");

    (window as { agentTeamsHost?: unknown }).agentTeamsHost = {
      pushStatus: async () => ({ supported: true, permission: "prompt" as const }),
      requestPushPermission: async () => ({
        permission: "granted" as const,
        token: "cc".repeat(32),
        apnsEnv: "production" as const,
        bundleId: "ai.prophey.agentteams",
      }),
    };
    await enableThisDevice("ios", "");

    expect(bodies).toEqual([
      { platform: "ios", apns_token: "aa".repeat(32), apns_env: "production", bundle_id: "ai.prophey.agentteams.cn", device_name: "iOS App" },
      { platform: "ios", apns_token: "bb".repeat(32), apns_env: "sandbox", device_name: "iOS App" },
      { platform: "ios", apns_token: "cc".repeat(32), apns_env: "production", bundle_id: "ai.prophey.agentteams", device_name: "iOS App" },
    ]);
  });

  it("forwards bundleId from NotificationRuntime onPushToken refresh", async () => {
    const bodies = stubRegister();
    let emitToken: (info: { token: string; apnsEnv: ApnsEnv; bundleId?: string }) => void = () => {};
    (window as { agentTeamsHost?: unknown }).agentTeamsHost = {
      pushStatus: async () => ({ supported: true, permission: "granted" as const }),
      onPushToken: (cb: typeof emitToken) => ((emitToken = cb), () => {}),
    };
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(NotificationRuntime, {
      global: { plugins: [[VueQueryPlugin, { queryClient }], router, ElementPlus] as never[] },
      attachTo: document.body,
    });
    await flushPromises();

    emitToken({ token: "dd".repeat(32), apnsEnv: "production", bundleId: "ai.prophey.agentteams.cn" });
    await flushPromises();
    expect(bodies).toEqual([
      { platform: "ios", apns_token: "dd".repeat(32), apns_env: "production", bundle_id: "ai.prophey.agentteams.cn", device_name: "iOS App" },
    ]);
    w.unmount();
  });
});
