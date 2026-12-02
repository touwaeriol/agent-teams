// @vitest-environment jsdom
// The meeting card (#93): a meeting the lead hosts shows the lead with the host mark among the attendees.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import type { MeetingView, MessageView } from "@/api/views";
import MeetingCard from "@/components/app/chatcards/MeetingCard.vue";

enableAutoUnmount(afterEach);
afterEach(() => vi.restoreAllMocks());

const meeting = (host: string): MeetingView =>
  ({
    id: "m3", thread_no: 12, topic: "会审", state: "open", solo: false, wait_for: [], refs: [], dropped: [], writer: "qa-1", host, lander: "", max_minutes: 30, max_turns: 4, gather_min: 10,
    participants: [{ spec: "t22", name: "rev-1", task_id: "t24", state: "present", said: 1 }, { spec: "t23", name: "qa-1", task_id: "t25", state: "present", said: 2 }],
    opened_at: null, deadline: null, last_said_at: null, result: {}, record_id: "", created_by: "lead-12", created_at: "", main_task_id: null, panel_branch: "", panel_state: "",
  }) as MeetingView;

function render(host: string) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response("[]", { status: 200, headers: { "Content-Type": "application/json" } }));
  const message = { id: "c1", role: "system", author: "platform", kind: "meeting", content: "", meta: { meeting_id: "m3", meeting: meeting(host) }, created_at: "" } as MessageView;
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return mount(MeetingCard, { props: { message, pid: "p1" }, global: { plugins: [[VueQueryPlugin, { queryClient }], router] as never[] } });
}

describe("MeetingCard", () => {
  it("shows the lead as host among the attendees when the lead hosts", () => {
    const w = render("lead");
    expect(w.find("[data-lead-host]").text()).toContain("组长");
    expect(w.find("[data-lead-host]").text()).toContain("主持");
  });

  it("marks a member host on the member, with no lead chip", () => {
    const w = render("rev-1");
    expect(w.find("[data-lead-host]").exists()).toBe(false);
    expect(w.text()).toContain("主持");
  });
});
