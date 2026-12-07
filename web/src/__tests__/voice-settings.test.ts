// @vitest-environment jsdom
// 管理 → 平台设置 → 语音输入: the channel list (model names, masked keys, the current channel kept
// from deletion) and 设为当前 saving the route, asserted through the API client.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { VoiceAdmin } from "@/api/voice";
import VoiceSettings from "@/pages/admin/VoiceSettings.vue";

const admin: VoiceAdmin = {
  enabled: true,
  route: { channel_id: "c1", model: "volc.seedasr.sauc.duration" },
  usable: true,
  updated_at: "2026-12-07T00:00:00Z",
  types: [
    { type: "openai", name: "OpenAI", models: [{ id: "gpt-realtime-whisper", name: "gpt-realtime-whisper" }], default_model: "gpt-realtime-whisper", transports: ["relay", "webrtc"], options: ["base_url", "noise_reduction", "delay", "transport"] },
    { type: "doubao", name: "豆包", models: [{ id: "volc.seedasr.sauc.duration", name: "Seed-ASR 2.0 小时版" }], default_model: "volc.seedasr.sauc.duration", transports: ["relay"], options: [] },
  ],
  channels: [
    { id: "c1", name: "豆包-主", type: "doubao", models: ["volc.seedasr.sauc.duration"], key_set: true, key_last4: "ab12", base_url: "", noise_reduction: "near_field", delay: "", transport: "relay", usable: true },
    { id: "c2", name: "OpenAI", type: "openai", models: ["gpt-realtime-whisper"], key_set: true, key_last4: "cd34", base_url: "", noise_reduction: "near_field", delay: "", transport: "relay", usable: true },
  ],
};

function api() {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify(admin), { status: 200, headers: { "Content-Type": "application/json" } }));
}

function mountPage() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return mount(VoiceSettings, { global: { plugins: [[VueQueryPlugin, { queryClient }], ElementPlus] as never[] }, attachTo: document.body });
}

beforeEach(() => {
  document.cookie = "agent_teams_csrf=tok";
});
afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});
enableAutoUnmount(afterEach);

describe("voice settings", () => {
  it("lists channels with model names and masked keys; the current one cannot be deleted", async () => {
    api();
    const w = mountPage();
    await flushPromises();
    const current = w.find("[data-channel=豆包-主]");
    expect(current.text()).toContain("Seed-ASR 2.0 小时版");
    expect(current.text()).toContain("••••ab12");
    expect(current.text()).toContain("当前");
    expect(current.text()).not.toContain("设为当前");
    const del = current.findAll("button").find((b) => b.text() === "删除");
    expect(del?.attributes("disabled")).toBeDefined();
    expect(w.find("[data-channel=OpenAI]").findAll("button").find((b) => b.text() === "删除")?.attributes("disabled")).toBeUndefined();
  });

  it("设为当前 saves the route to that channel and its default model", async () => {
    const spy = api();
    const w = mountPage();
    await flushPromises();
    await w.find("[data-channel=OpenAI]").findAll("button").find((b) => b.text() === "设为当前")!.trigger("click");
    await flushPromises();
    const put = spy.mock.calls.map((c) => c[0] as Request).find((r) => r.method === "PUT");
    expect(new URL(put!.url).pathname).toBe("/api/admin/voice");
    expect(await put!.json()).toEqual({ enabled: true, route: { channel_id: "c2", model: "gpt-realtime-whisper" } });
  });
});
