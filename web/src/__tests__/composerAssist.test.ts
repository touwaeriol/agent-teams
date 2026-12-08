// @vitest-environment jsdom
// Composer assist: "/" and "@" triggers, platform commands, popup rows, picks, references kept
// in the text, file kinds, /status and /context panels, and the popup driving the real Composer.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import ElementPlus from "element-plus";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import Composer from "@/components/app/Composer.vue";
import { applyPick, commandOf, findTrigger, mentionItems, moveIndex, platformCommands, refsInText, slashItems } from "@/components/app/composer/assist";
import { contextRows, statusSummary } from "@/components/app/composer/panels";
import { attachKind, pickImages } from "@/lib/images";
import { thread } from "./fixtures";

describe("assist logic", () => {
  it("finds / only at the start and @ after a space", () => {
    expect(findTrigger("/des", 4)).toEqual({ kind: "slash", start: 0, end: 4, query: "des" });
    expect(findTrigger("/design x", 9)).toBeNull();
    expect(findTrigger("看 /x", 4)).toBeNull();
    expect(findTrigger("看 @src/a", 8)).toEqual({ kind: "mention", start: 2, end: 8, query: "src/a" });
    expect(findTrigger("a@b", 3)).toBeNull();
    expect(findTrigger("@", 1)).toEqual({ kind: "mention", start: 0, end: 1, query: "" });
  });

  it("lists platform commands per scope, then skills, filtered as typed", () => {
    const skills = [{ name: "design", description: "做原型", argument_hint: "", source: "skill" as const }, { name: "review:check", description: "", argument_hint: "", source: "plugin" as const }];
    const all = slashItems("", "lead", skills);
    expect(all.filter((i) => i.group === "命令").map((i) => i.label)).toEqual(["/effort", "/status", "/context", "/skills", "/usage", "/memory", "/config"]);
    expect(all.filter((i) => i.group === "技能").map((i) => i.insert)).toEqual(["/design ", "/review:check "]);
    expect(slashItems("", "coordinator", []).some((i) => i.label === "/effort")).toBe(false);
    expect(slashItems("des", "lead", skills).map((i) => i.label)).toEqual(["/design"]);
    expect(slashItems("chk", "lead", skills).map((i) => i.label)).toEqual(["/review:check"]);
    expect(commandOf(" /status ", "lead")).toBe("status");
    expect(commandOf("/effort", "coordinator")).toBeNull();
    expect(commandOf("/design 做", "lead")).toBeNull();
  });

  it("has no /model: the coordinator's and the leads' models are set in the role or the project", () => {
    expect(platformCommands("coordinator").map((c) => c.name)).not.toContain("model");
    expect(platformCommands("lead").map((c) => c.name)).not.toContain("model");
    expect(slashItems("model", "coordinator", []).some((i) => i.label === "/model")).toBe(false);
    expect(commandOf("/model", "coordinator")).toBeNull();
    expect(commandOf("/model", "lead")).toBeNull();
  });

  it("puts exact and prefix name matches first across groups, then custom commands and skills", () => {
    const skills = [{ name: "design", description: "做原型", argument_hint: "", source: "skill" as const }, { name: "review:deploy", description: "", argument_hint: "", source: "plugin" as const }];
    const custom = [{ name: "plan", description: "先出计划", mode: "prompt" as const, prompt: "x", source: "role" as const }, { name: "compact", mode: "passthrough" as const, source: "platform" as const }];
    const de = slashItems("de", "lead", skills, { custom });
    expect(de.map((i) => [i.group, i.label])).toEqual([
      ["最佳匹配", "/design"],
      ["最佳匹配", "/review:deploy"],
    ]);
    const exact = slashItems("plan", "lead", skills, { custom });
    expect(exact[0]).toMatchObject({ group: "最佳匹配", label: "/plan", insert: "/plan " });
    const all = slashItems("", "lead", skills, { hidden: ["usage", "memory"], custom });
    expect([...new Set(all.map((i) => i.group))]).toEqual(["命令", "自定义", "技能"]);
    expect(all.some((i) => i.label === "/usage")).toBe(false);
    expect(all.find((i) => i.label === "/compact")!.detail).toBe("透传给 Claude Code");
    expect(all.find((i) => i.label === "/plan")!.detail).toBe("先出计划");
    expect(commandOf("/usage", "lead", ["usage"])).toBeNull();
  });

  it("groups @ candidates and keeps only references whose token is still in the text", () => {
    const items = mentionItems([
      { kind: "memory", label: "deploy.md", detail: "部署", name: "deploy.md" },
      { kind: "thread", label: "#3 登录", detail: "进行中", no: 3 },
      { kind: "file", label: "src/app.go", detail: "o/r@main", repo: "o/r", path: "src/app.go" },
    ]);
    expect(items.map((i) => [i.group, i.insert])).toEqual([["文件", "@src/app.go "], ["讨论串", "@#3 "], ["记忆", "@deploy.md "]]);
    const t = findTrigger("看 @ap", 5)!;
    expect(applyPick("看 @ap 吧", t, "@src/app.go ")).toEqual({ text: "看 @src/app.go  吧", caret: 14 });
    const refs = items.map((i) => i.ref!);
    expect(refsInText("看 @src/app.go 和 @#3", [...refs, refs[0]!])).toEqual([
      { kind: "file", repo: "o/r", path: "src/app.go" },
      { kind: "thread", no: 3 },
    ]);
    expect(moveIndex(0, -1, 3)).toBe(2);
    expect(moveIndex(2, 1, 3)).toBe(0);
  });

  it("accepts any file up to 200 MB, 20 per message, and tells images, PDFs and text apart", () => {
    expect(attachKind({ type: "image/png", name: "a.png" })).toBe("image");
    expect(attachKind({ type: "", name: "spec.PDF" })).toBe("pdf");
    expect(attachKind({ type: "", name: "main.go" })).toBe("text");
    expect(attachKind({ type: "", name: "Makefile" })).toBe("text");
    expect(attachKind({ type: "", name: "a.exe" })).toBe("file");
    const { ok, problems } = pickImages([{ type: "", name: "big.zip", size: (200 << 20) + 1 }, { type: "", name: "ok.zip", size: 200 << 20 }, { type: "", name: "x.md", size: 2 << 20 }], 0);
    expect(ok.map((f) => f.name)).toEqual(["ok.zip", "x.md"]);
    expect(problems).toEqual(["big.zip 超过 200 MB"]);
    const many = pickImages(Array.from({ length: 3 }, (_, i) => ({ type: "", name: `${i}.bin`, size: 1 })), 18);
    expect(many.ok).toHaveLength(2);
    expect(many.problems).toEqual(["一条消息最多 20 个附件"]);
  });

  it("summarises /status and /context", () => {
    const busy = thread(2, { status: "running", members: [{ ...thread(2).members[0]!, name: "dev-1", status: { state: "typing", bubble: "写表单" } }] } as never);
    // dev-1 is a shared member: thread #4 lists it too, busy elsewhere; it is counted once, at #2.
    const other = thread(4, { status: "running", members: [{ ...thread(4).members[0]!, name: "dev-1", busy_elsewhere: true, thread_no: 2, status: { state: "typing" } }] } as never);
    const s = statusSummary({ threads: [busy, other, thread(3, { status: "done" })], waiting: { questions: [{} as never], reviews: [] }, nodes: [{ online: true } as never, { online: false } as never] });
    expect(s).toEqual({ busy: [{ name: "dev-1", where: "#2", doing: "写表单" }], activeThreads: 2, cards: 1, reviews: 0, nodesOnline: 1, nodesTotal: 2 });
    const rows = contextRows({
      employee: "lead-1", runtime: "claude", instructions_chars: 12, memory_index_chars: 0, memory_files: 2, messages: 4, message_chars: 300,
      session: { state: "active", model: "claude-opus-5-5", turns: 2, cost_usd: 1, total: { input: 10, output: 200, cache_read: 3000, cache_write: 100 }, last_turn: { input: 5, output: 100, cache_read: 1500, cache_write: 50 } },
    });
    expect(Object.fromEntries(rows)).toMatchObject({ 项目指令: "12 字", "MEMORY.md": "没有", 会话: "claude-opus-5-5 · 2 轮" });
    expect(rows.find(([k]) => k === "上一轮")![1]).toContain("缓存读");
  });
});

const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { "Content-Type": "application/json" } });

function stubApi() {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = (input as Request).url;
    if (url.includes("/commands"))
      return json({
        employee: "lead-1", tier: "lead", runtime: "claude", from: "session", commands: [{ name: "design", description: "做原型", argument_hint: "", source: "skill" }],
        hidden: ["memory"], custom: [{ name: "plan", description: "先出计划", mode: "prompt", prompt: "x", source: "role" }],
      });
    if (url.endsWith("/model"))
      return json({
        scope: "thread", employee: "lead-1", runtime: "claude", model: "claude-opus-5-5", override: "", inherited: "claude-opus-5-5", session: "claude-opus-5-5", live: true,
        members: [{ name: "lead-1", tier: "lead", runtime: "claude", model: "claude-opus-5-5", override: "" }, { name: "codex-1", tier: "member", runtime: "codex", model: "gpt-x", override: "" }],
        agent: { id: "a1", runtime: "claude", model: "claude-opus-5-5" }, pinned: false, switch_pending: null, choices: [], effort: "", source: "auto",
      });
    if (url.includes("/references")) return json({ items: [{ kind: "file", label: "src/app.go", detail: "o/r@main", repo: "o/r", path: "src/app.go" }], files_note: "" });
    if (url.includes("/context")) return json({ employee: "lead-1", runtime: "claude", instructions_chars: 3, memory_index_chars: 10, memory_files: 0, messages: 1, message_chars: 5, session: null });
    return json({});
  });
}

function mountComposer(onSend: ReturnType<typeof vi.fn>, variant: "inline" | "large" = "inline", scope: "lead" | "coordinator" = "lead") {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
  const w = mount(Composer, {
    props: { label: "发给组长", placeholder: "x", onSend: onSend as never, variant, hint: "提示", assist: { pid: "p1", cid: "c1", scope } },
    global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], router, ElementPlus] as never[] },
    attachTo: document.body,
  });
  return { w, router };
}

const settle = async (ms = 0) => {
  await flushPromises();
  if (ms) await new Promise((r) => setTimeout(r, ms));
  await flushPromises();
};

describe("Composer with assist", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = "";
  });

  it("picks a skill from the / popup with the keyboard and sends it as typed", async () => {
    stubApi();
    const onSend = vi.fn().mockResolvedValue(undefined);
    const { w } = mountComposer(onSend);
    const input = w.get("input");
    await input.setValue("/des");
    await settle();
    expect(document.body.textContent).toContain("最佳匹配");
    expect(w.findAll("[role=option]").map((o) => o.text())).toEqual([expect.stringContaining("/design")]);
    await input.trigger("keydown", { key: "Enter" });
    await settle();
    expect((input.element as HTMLInputElement).value).toBe("/design ");
    expect(w.find("[data-testid=assist-popup]").exists()).toBe(false);
    await input.setValue("/design 登录页");
    await input.trigger("keydown", { key: "Enter" });
    await settle();
    expect(onSend).toHaveBeenCalledWith("/design 登录页", [], [], []);
  });

  it("lists /design first for /de, shows custom commands and leaves hidden platform commands out", async () => {
    stubApi();
    const { w } = mountComposer(vi.fn());
    const input = w.get("input");
    await input.setValue("/de");
    await settle();
    const options = w.findAll("[role=option]").map((o) => o.text());
    expect(options[0]).toContain("/design");
    expect(options.some((o) => o.includes("/model"))).toBe(false);
    await input.setValue("/");
    await settle();
    const all = w.findAll("[role=option]").map((o) => o.text());
    expect(all.some((o) => o.includes("/plan") && o.includes("先出计划"))).toBe(true);
    expect(all.some((o) => o.includes("/memory"))).toBe(false);
  });

  it("sends a typed /model as a plain message: no command, no panel", async () => {
    const spy = stubApi();
    const onSend = vi.fn().mockResolvedValue(undefined);
    const { w } = mountComposer(onSend);
    const input = w.get("input");
    await input.setValue("/model");
    await input.trigger("keydown", { key: "Escape" });
    await input.trigger("keydown", { key: "Enter" });
    await settle(10);
    expect(onSend).toHaveBeenCalledWith("/model", [], [], []);
    expect(w.find("[data-testid=command-panel]").exists()).toBe(false);
    expect(spy.mock.calls.some((c) => (c[0] as Request).method === "PUT")).toBe(false);
  });

  it("shows the employee's model as a chip beside the hint that opens the switch menu, only once it is known", async () => {
    stubApi();
    const { w } = mountComposer(vi.fn(), "large");
    expect(w.find("[data-testid=composer-model]").exists()).toBe(false);
    await settle(10);
    const tag = w.get("[data-testid=composer-model]");
    expect(tag.text()).toBe("Opus 5.5 · Claude Code");
    expect(tag.element.tagName).toBe("BUTTON");
    expect(tag.attributes("data-state")).toBe("default");
    expect(tag.attributes("title")).toBe("当前模型：claude-opus-5-5。项目默认：按负载自动分配，点击切换");
    expect(tag.attributes("title")).not.toContain("/model");
    await tag.trigger("click");
    await settle(10);
    expect(document.body.querySelector("[data-testid=runtime-model-menu]")).not.toBeNull();
  });

  it("shows a typed model id as is (the server works out project → role → built-in default)", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) =>
      (input as Request).url.endsWith("/model")
        ? json({ scope: "coordinator", employee: "coordinator", runtime: "claude", model: "claude-role-typed", override: "", inherited: "claude-role-typed", session: "", live: false, members: [], agent: { id: "a1", runtime: "claude", model: "" }, pinned: false, switch_pending: null, choices: [], effort: "high", source: "project" })
        : json({}),
    );
    const { w } = mountComposer(vi.fn(), "large", "coordinator");
    await settle(10);
    expect(w.get("[data-testid=composer-model]").text()).toBe("claude-role-typed · Claude Code · 高");
  });

  it("has no /model in the coordinator's / menu", async () => {
    stubApi();
    const { w } = mountComposer(vi.fn(), "large", "coordinator");
    const input = w.get("textarea");
    await input.setValue("/");
    await settle();
    const all = w.findAll("[role=option]").map((o) => o.text());
    expect(all.length).toBeGreaterThan(0);
    expect(all.some((o) => o.includes("/model"))).toBe(false);
  });

  it("keeps the hint on one truncated line and never squeezes the model tag", async () => {
    stubApi();
    const { w } = mountComposer(vi.fn(), "large");
    await settle(10);
    const hint = w.get("[data-testid=composer-hint]");
    expect(hint.classes()).toEqual(expect.arrayContaining(["truncate", "min-w-0"]));
    expect(hint.element.parentElement!.classList).toContain("min-w-0");
    const tag = w.get("[data-testid=composer-model]").classes();
    expect(tag).toEqual(expect.arrayContaining(["shrink-0", "whitespace-nowrap"]));
    expect(tag).not.toContain("truncate");
  });

  it("shows no model tag when the conversation's model is not known", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async () => json({}));
    const { w } = mountComposer(vi.fn(), "large");
    await settle(10);
    expect(w.find("[data-testid=composer-model]").exists()).toBe(false);
  });

  it("runs a platform command instead of sending it, and opens settings ones", async () => {
    stubApi();
    const onSend = vi.fn();
    const { w, router } = mountComposer(onSend);
    const input = w.get("input");
    await input.setValue("/context");
    await input.trigger("keydown", { key: "Escape" });
    await input.trigger("keydown", { key: "Enter" });
    await settle();
    expect(onSend).not.toHaveBeenCalled();
    expect(w.get("[data-testid=command-panel]").text()).toContain("MEMORY.md");
    await input.setValue("/usa");
    await settle();
    await input.trigger("keydown", { key: "Enter" });
    await settle();
    expect(router.currentRoute.value.path).toBe("/projects/p1/settings/usage");
    expect((input.element as HTMLInputElement).value).toBe("");
  });

  it("adds an @ file reference that goes with the message", async () => {
    stubApi();
    const onSend = vi.fn().mockResolvedValue(undefined);
    const { w } = mountComposer(onSend);
    const input = w.get("input");
    await input.setValue("看 @app");
    await settle(200);
    expect(document.body.textContent).toContain("文件");
    await input.trigger("keydown", { key: "Tab" });
    await settle();
    expect((input.element as HTMLInputElement).value).toBe("看 @src/app.go ");
    expect(w.text()).toContain("src/app.go");
    await input.trigger("keydown", { key: "Enter" });
    await settle();
    expect(onSend).toHaveBeenCalledWith("看 @src/app.go", [], [{ kind: "file", repo: "o/r", path: "src/app.go" }], []);
  });
});
