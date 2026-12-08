// @vitest-environment jsdom
// The role's agent list (#143): dragging the handle reorders (mouse here; touch long-presses, lib/dragSort),
// arrow keys on the handle move a row, and the lead's / coordinator's first enabled row is marked as the default.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { RoleAgent, RoleView } from "@/api/views";
import { newRole } from "@/lib/roles";
import AgentPlanList from "@/pages/settings/team/AgentPlanList.vue";

const agents: RoleAgent[] = [
  { id: "a1", runtime: "claude", model: "", node_ids: [], enabled: true },
  { id: "a2", runtime: "codex", model: "", node_ids: [], enabled: true },
  { id: "a3", runtime: "antigravity", model: "", node_ids: [], enabled: true },
];
const role = (tier: RoleView["tier"]): RoleView => ({ ...newRole([], "#111"), tier, role: tier, agents });

function mountList(tier: RoleView["tier"]) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify([{ id: "n1", name: "n1", online: true, isolation: "agent_user", clis: [] }]), { status: 200, headers: { "Content-Type": "application/json" } }));
  return mount(AgentPlanList, { props: { role: role(tier) }, global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], ElementPlus] as never[] }, attachTo: document.body });
}
/** jsdom has no PointerEvent: a MouseEvent of the same name with the pointer fields. */
const pointer = (target: EventTarget, type: string, y: number) =>
  target.dispatchEvent(Object.assign(new MouseEvent(type, { bubbles: true, clientX: 0, clientY: y, button: 0 }), { pointerId: 1, pointerType: "mouse" }));
const ids = (list: RoleAgent[]) => list.map((a) => a.id);

describe("AgentPlanList", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = "";
  });

  it("drags a row by its handle to a new place", async () => {
    const w = mountList("member");
    await flushPromises();
    // jsdom lays everything out at 0: below every row's middle means the end.
    const rows = w.findAll("[data-agent-row]").map((r) => r.element as HTMLElement);
    rows.forEach((r, i) => (r.getBoundingClientRect = () => ({ top: i * 100, height: 100 }) as DOMRect));
    const handle = w.findAll("[data-agent-handle]")[0]!.element;
    pointer(handle, "pointerdown", 50);
    pointer(window, "pointermove", 60);
    pointer(window, "pointermove", 260);
    pointer(window, "pointerup", 260);
    await flushPromises();
    expect(ids(w.emitted("change")!.at(-1)![0] as RoleAgent[])).toEqual(["a2", "a3", "a1"]);
  });

  it("moves the default mark with the row's place while dragging", async () => {
    const w = mountList("lead");
    await flushPromises();
    const rows = w.findAll("[data-agent-row]").map((r) => r.element as HTMLElement);
    rows.forEach((r, i) => (r.getBoundingClientRect = () => ({ top: i * 100, height: 100 }) as DOMRect));
    pointer(w.findAll("[data-agent-handle]")[1]!.element, "pointerdown", 150);
    pointer(window, "pointermove", 140);
    pointer(window, "pointermove", 10);
    await flushPromises();
    const marks = () => w.findAll("[data-agent-row]").map((r) => [r.attributes("data-drag-id"), r.find("[data-agent-default]").exists()]);
    expect(marks().map(([, d]) => d)).toEqual([true, false, false]);
    expect(marks()[0]![0]).not.toBe(rows[0]!.getAttribute("data-drag-id"));
    pointer(window, "pointerup", 10);
  });

  it("moves a row with the arrow keys on its handle; no up/down buttons", async () => {
    const w = mountList("member");
    await flushPromises();
    await w.findAll("[data-agent-handle]")[1]!.trigger("keydown", { key: "ArrowUp" });
    expect(ids(w.emitted("change")!.at(-1)![0] as RoleAgent[])).toEqual(["a2", "a1", "a3"]);
    expect(w.find("button[aria-label=上移]").exists()).toBe(false);
  });

  it("marks the lead's first enabled row as the default and says so; other tiers keep the load note", async () => {
    const lead = mountList("lead");
    await flushPromises();
    expect(lead.get("[data-agent-order-note]").text()).toBe("排第一的启用方案是新讨论串/统筹的默认方案，不可用时才按负载换其他方案");
    expect(lead.findAll("[data-agent-row]").map((r) => r.find("[data-agent-default]").exists())).toEqual([true, false, false]);
    lead.unmount();
    const dev = mountList("member");
    await flushPromises();
    expect(dev.get("[data-agent-order-note]").text()).toBe("新会话按用量和会话数在各方案间分摊，顺序只用于显示");
    expect(dev.find("[data-agent-default]").exists()).toBe(false);
  });
});
