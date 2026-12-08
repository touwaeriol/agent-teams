// @vitest-environment jsdom
// The lead's model chip (#143): a same-runtime pick goes out at once, a cross-runtime pick asks first
// (with 本轮结束后 / 立即 while the lead is mid-turn), 恢复默认 resets.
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

function stub(opts: { working?: boolean; pinned?: boolean; roles?: { role: string; tier: string }[] } = {}) {
  const puts: unknown[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const url = req.url;
    if (req.method === "PUT") {
      puts.push(await req.json());
      return json({ applied: [], skipped: [], switch: { from_runtime: "claude", to_runtime: "codex", how: "after_turn" } });
    }
    if (url.endsWith("/model"))
      return json({
        scope: "thread", employee: "lead-1", runtime: "claude", model: "claude-opus-5-5", override: "", inherited: "claude-opus-5-5", session: "", live: true, members: [],
        agent: { id: "a1", runtime: "claude", model: "claude-opus-5-5" }, pinned: Boolean(opts.pinned), switch_pending: null,
        choices: [
          { id: "a1", runtime: "claude", model: "claude-opus-5-5", enabled: true, ready: true, reason: "" },
          { id: "a2", runtime: "codex", model: "gpt-5.5", enabled: false, ready: true, reason: "" },
        ],
      });
    if (url.includes("/session-options")) {
      const rt = new URL(url).searchParams.get("runtime");
      return json({ runtime: rt, default_mode: "default", model: "", modes: [], efforts: [], models: rt === "claude" ? [{ id: "claude-opus-5-5", efforts: [], supports_auto: true }, { id: "claude-sonnet-5-5", efforts: [], supports_auto: true }] : [] });
    }
    if (url.includes("/api/roles")) return json({ roles: opts.roles ?? [{ role: "lead", tier: "lead", agents: [] }], runtimes: [], warnings: [] });
    if (url.includes("/api/threads/c1")) return json({ id: "c1", members: [{ id: "e1", name: "lead-1", tier: "lead", status: { state: opts.working ? "running" : "idle" } }] });
    return json({});
  });
  return puts;
}

function mountTag() {
  return mount(ModelTag, {
    props: { assist: { pid: "p1", cid: "c1", scope: "lead" } },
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
