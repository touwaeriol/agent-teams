// @vitest-environment jsdom
// The lead's / coordinator's agent chip (#143, #151): a same-runtime pick goes out at once, a cross-runtime pick asks first
// (with 本轮结束后 / 立即 while the lead is mid-turn), 回到项目默认 resets a lead, the effort row, only agents with a node,
// and the chip shows the PUT's answer at once: the pick when no session runs, a handoff while the old record is read.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import ModelTag from "@/components/app/composer/ModelTag.vue";

const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { "Content-Type": "application/json" } });
const settle = async () => {
  await flushPromises();
  await new Promise((r) => setTimeout(r, 10));
  await flushPromises();
};

type View = Record<string, unknown>;
type Stub = { working?: boolean; pinned?: boolean; coordinator?: boolean; live?: boolean; how?: string; roles?: { role: string; tier: string }[]; pending?: "turn" | "transcript"; after?: View };
function stub(opts: Stub = {}) {
  const puts: unknown[] = [];
  const view = (over: View = {}) => ({
    scope: opts.coordinator ? "coordinator" : "thread", employee: "lead-1", runtime: "claude", model: "claude-opus-5-5", override: "", inherited: "claude-opus-5-5", session: "", live: opts.live ?? true, members: [],
    agent: { id: "a1", runtime: "claude", model: "claude-opus-5-5" }, pinned: false, effort: "",
    switch_pending: opts.pending ? { agent: "a2", runtime: "codex", model: "gpt-5.5", since: "2026-12-08T00:00:00Z", stage: opts.pending } : null,
    source: opts.coordinator ? "project" : opts.pinned ? "thread" : "auto",
    choices: [
      { id: "a1", runtime: "claude", model: "claude-opus-5-5", enabled: true, ready: true, reason: "" },
      { id: "a2", runtime: "codex", model: "gpt-5.5", enabled: false, ready: true, reason: "" },
      { id: "a3", runtime: "antigravity", model: "", enabled: true, ready: false, reason: "没有节点" },
    ],
    ...over,
  });
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const url = req.url;
    if (req.method === "PUT") {
      puts.push(await req.json());
      // The answer carries GET's view right after the change (`after`, else the view as it was).
      return json({ applied: [], skipped: [], switch: { from_runtime: "claude", to_runtime: "codex", how: opts.how ?? "after_turn" }, state: view(opts.after) });
    }
    // After a PUT the refetch hangs: what the chip shows then is the PUT's state.
    if (url.endsWith("/model") && puts.length) return new Promise<Response>(() => {});
    if (url.endsWith("/model")) return json(view());
    if (url.includes("/session-options")) {
      const rt = new URL(url).searchParams.get("runtime");
      return json({ runtime: rt, default_mode: "default", model: "", modes: [], efforts: [], models: rt === "claude" ? [{ id: "claude-opus-5-5", efforts: [], supports_auto: true }, { id: "claude-sonnet-5-5", efforts: [], supports_auto: true }] : [] });
    }
    if (url.includes("/api/roles")) return json({ roles: opts.roles ?? [{ role: "lead", tier: "lead", agents: [] }], runtimes: [], warnings: [] });
    if (url.includes("/coordinator")) return json({ employee: { id: "e0", name: "coordinator", tier: "coordinator", status: { state: "idle" } } });
    if (url.includes("/api/threads/c1")) return json({ id: "c1", members: [{ id: "e1", name: "lead-1", tier: "lead", status: { state: opts.working ? "running" : "idle" } }] });
    return json({});
  });
  return puts;
}

function mountTag(scope: "lead" | "coordinator" = "lead") {
  return mount(ModelTag, {
    props: { assist: { pid: "p1", cid: "c1", scope } },
    global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], ElementPlus] as never[] },
    attachTo: document.body,
  });
}
const $ = (sel: string) => document.body.querySelector<HTMLElement>(sel);

describe("the lead's model chip", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = "";
  });

  it("says handing off while the old record is read, and waiting for the turn only while a turn runs", async () => {
    stub({ pending: "transcript" });
    const w = mountTag();
    await settle();
    const chip = w.get("[data-testid=composer-model]");
    expect(chip.attributes("data-state")).toBe("handing_off");
    expect(chip.text()).toBe("正在交接到 Codex…");
    await chip.trigger("click");
    await settle();
    expect($("[data-testid=switch-pending]")!.textContent).toContain("正在交接到 gpt-5.5 · Codex，读取旧会话的记录…");
    expect($("[data-testid=switch-pending]")!.textContent).not.toContain("立即切换");
    w.unmount();
    document.body.innerHTML = "";
    vi.restoreAllMocks();

    stub({ pending: "turn", working: true });
    const t = mountTag();
    await settle();
    expect(t.get("[data-testid=composer-model]").text()).toBe("本轮结束后切到 Codex");
    await t.get("[data-testid=composer-model]").trigger("click");
    await settle();
    expect($("[data-testid=switch-pending]")!.textContent).toContain("本轮结束后切换到 gpt-5.5 · Codex");
    expect($("[data-testid=switch-pending]")!.textContent).toContain("立即切换");
  });

  it("shows a handoff from the PUT's answer on, never the new agent before it takes", async () => {
    const pending = { agent: "a2", runtime: "codex", model: "gpt-5.5", since: "2026-12-08T00:00:00Z", stage: "transcript" };
    const puts = stub({ how: "handoff", after: { switch_pending: pending } });
    const w = mountTag();
    await settle();
    await w.get("[data-testid=composer-model]").trigger("click");
    await settle();
    $("[data-agent=a2]")!.click();
    await settle();
    $("[data-model='gpt-5.5']")!.click();
    await settle();
    $("[data-testid=switch-confirm]")!.closest("form")!.requestSubmit();
    await settle();
    expect(puts).toHaveLength(1);
    const chip = w.get("[data-testid=composer-model]");
    expect(chip.attributes("data-state")).toBe("handing_off");
    expect(chip.text()).toBe("正在交接到 Codex…");
  });

  it("switches a model of the same runtime at once", async () => {
    const puts = stub();
    const w = mountTag();
    await settle();
    await w.get("[data-testid=composer-model]").trigger("click");
    await settle();
    $("[data-model=claude-sonnet-5-5]")!.click();
    await settle();
    expect(puts).toEqual([{ scope: "lead", agent: "a1", model: "claude-sonnet-5-5", when: "after_turn" }]);
    expect($("[data-testid=switch-confirm]")).toBeNull();
  });

  it("asks before another runtime, offering after the turn or now while the lead works", async () => {
    const puts = stub({ working: true });
    const w = mountTag();
    await settle();
    await w.get("[data-testid=composer-model]").trigger("click");
    await settle();
    $("[data-agent=a2]")!.click();
    await settle();
    $("[data-model='gpt-5.5']")!.click();
    await settle();
    expect(puts).toEqual([]);
    expect($("[data-testid=switch-confirm]")!.textContent).toContain("gpt-5.5 · Codex");
    const radios = document.body.querySelectorAll<HTMLInputElement>("input[name=switch-when]");
    expect([...radios].map((r) => r.value)).toEqual(["after_turn", "now"]);
    expect(radios[0]!.checked).toBe(true);
    radios[1]!.click();
    $("[data-testid=switch-confirm]")!.closest("form")!.requestSubmit();
    await settle();
    expect(puts).toEqual([{ scope: "lead", agent: "a2", model: "gpt-5.5", when: "now" }]);
  });

  it("cancels a cross-runtime pick with the dialog's 取消 button", async () => {
    const puts = stub();
    const w = mountTag();
    await settle();
    await w.get("[data-testid=composer-model]").trigger("click");
    await settle();
    $("[data-agent=a2]")!.click();
    await settle();
    $("[data-model='gpt-5.5']")!.click();
    await settle();
    const cancel = $("[data-form-cancel]")!;
    expect(cancel.textContent).toContain("取消");
    cancel.click();
    await settle();
    expect(($("[data-testid=switch-confirm]")!.closest(".el-overlay") as HTMLElement).style.display).toBe("none");
    expect(puts).toEqual([]);
  });

  it("asks no timing while the lead is idle (the server default), and resets a pick", async () => {
    const puts = stub({ pinned: true });
    const w = mountTag();
    await settle();
    expect(w.get("[data-testid=composer-model]").attributes("data-state")).toBe("pinned");
    await w.get("[data-testid=composer-model]").trigger("click");
    await settle();
    $("[data-agent=a2]")!.click();
    await settle();
    $("[data-model='gpt-5.5']")!.click();
    await settle();
    expect(document.body.querySelectorAll("input[name=switch-when]").length).toBe(0);
    $("[data-testid=switch-confirm]")!.closest("form")!.requestSubmit();
    await settle();
    expect(puts).toEqual([{ scope: "lead", agent: "a2", model: "gpt-5.5", when: "after_turn" }]);
    await w.get("[data-testid=composer-model]").trigger("click");
    await settle();
    $("[data-testid=model-reset]")!.click();
    await settle();
    expect(puts.at(-1)).toEqual({ scope: "lead", model: "", reset: true, when: "after_turn" });
  });

  it("offers only agents a node can run, and sets the effort with the current agent", async () => {
    const puts = stub();
    const w = mountTag();
    await settle();
    await w.get("[data-testid=composer-model]").trigger("click");
    await settle();
    expect([...document.body.querySelectorAll("[data-agent]")].map((e) => e.getAttribute("data-agent"))).toEqual(["a1", "a2"]);
    expect($("[data-testid=model-reset]")).toBeNull();
    $("[data-effort=high]")!.click();
    await settle();
    expect(puts).toEqual([{ scope: "lead", agent: "a1", model: "", effort: "high", when: "after_turn" }]);
  });

  it("shows the new agent right away when no session runs (the coordinator keeps it in the project, no reset)", async () => {
    const after = { runtime: "codex", model: "gpt-5.5", override: "gpt-5.5", agent: { id: "a2", runtime: "codex", model: "gpt-5.5" }, pinned: true };
    const puts = stub({ coordinator: true, live: false, how: "next_open", roles: [{ role: "boss", tier: "coordinator" }], after });
    const w = mountTag("coordinator");
    await settle();
    await w.get("[data-testid=composer-model]").trigger("click");
    await settle();
    expect($("[data-testid=runtime-model-menu]")!.textContent).toContain("保存到项目设置");
    expect($("[data-testid=model-reset]")).toBeNull();
    $("[data-agent=a2]")!.click();
    await settle();
    $("[data-model='gpt-5.5']")!.click();
    await settle();
    expect($("[data-testid=switch-confirm]")!.closest("form")!.textContent).toContain("下一条消息就用 Codex");
    $("[data-testid=switch-confirm]")!.closest("form")!.requestSubmit();
    await settle();
    expect(puts).toEqual([{ scope: "lead", agent: "a2", model: "gpt-5.5", when: "after_turn" }]);
    expect(w.get("[data-testid=composer-model]").text()).toBe("gpt-5.5 · Codex");
  });

  it("lists no models without a lead role (never a member role's), only the typed id", async () => {
    stub({ roles: [{ role: "dev", tier: "member" }] });
    const w = mountTag();
    await settle();
    await w.get("[data-testid=composer-model]").trigger("click");
    await settle();
    expect($("[data-model]")).toBeNull();
    expect((fetch as unknown as { mock: { calls: [Request][] } }).mock.calls.some(([r]) => r.url.includes("/session-options"))).toBe(false);
    expect($("[data-testid=runtime-model-menu] form")).not.toBeNull();
  });
});
