// @vitest-environment jsdom
// Session and thread titles (#83 C2): renaming in place (InlineTitle), the session title's
// generating / failed / typed marks, the ⋯ menu, and the rows' hover text.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, ref } from "vue";
import type { ProjectView } from "@/api/views";
import SessionMenu from "@/components/app/session/SessionMenu.vue";
import SessionTitle from "@/components/app/session/SessionTitle.vue";
import InlineTitle from "@/components/common/InlineTitle.vue";
import { sessionTip, threadTip, titleSourceLabel } from "@/lib/titles";
import { resizeWindow, thread } from "./fixtures";

const session = (patch: Partial<ProjectView> = {}) =>
  ({
    id: "s1", kind: "session", name: "修复登录后的跳转", archived: false, waiting: 0, session_status: "finished", title_source: "generated",
    created_at: "2026-11-14T10:00:00", updated_at: "2026-11-14T11:30:00", ...patch,
  }) as ProjectView;

describe("InlineTitle", () => {
  const field = (value = "旧标题") => mount(InlineTitle, { props: { value, label: "重命名" }, attachTo: document.body });
  afterEach(() => (document.body.innerHTML = ""));

  it("saves a changed title on Enter, trimmed, then closes", async () => {
    const w = field();
    await w.get("input").setValue("  新标题 ");
    await w.get("input").trigger("keydown", { key: "Enter" });
    expect(w.emitted("save")).toEqual([["新标题"]]);
    expect(w.emitted("done")).toHaveLength(1);
  });

  it("saves on blur, once", async () => {
    const w = field();
    await w.get("input").setValue("新标题");
    await w.get("input").trigger("blur");
    await w.get("input").trigger("keydown", { key: "Enter" });
    expect(w.emitted("save")).toEqual([["新标题"]]);
    expect(w.emitted("done")).toHaveLength(1);
  });

  it("cancels on Esc and saves nothing when empty or unchanged", async () => {
    const esc = field();
    await esc.get("input").setValue("新标题");
    await esc.get("input").trigger("keydown", { key: "Escape" });
    expect(esc.emitted("save")).toBeUndefined();
    expect(esc.emitted("done")).toHaveLength(1);
    for (const v of ["   ", "旧标题"]) {
      const w = field();
      await w.get("input").setValue(v);
      await w.get("input").trigger("keydown", { key: "Enter" });
      expect(w.emitted("save")).toBeUndefined();
      expect(w.emitted("done")).toHaveLength(1);
    }
  });

  it("does not save while an input method is composing", async () => {
    const w = field();
    await w.get("input").setValue("新");
    await w.get("input").trigger("keydown", { key: "Enter", isComposing: true });
    expect(w.emitted("done")).toBeUndefined();
  });
});

describe("SessionTitle", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    document.body.innerHTML = "";
  });
  function show(p: ProjectView, phone = false) {
    if (phone) vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("max-width"), addEventListener() {}, removeEventListener() {} }));
    resizeWindow(phone ? 390 : 1440);
    return mount(SessionTitle, { props: { project: p }, global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }]] as never[] } });
  }

  it("fades a title taken from a reply in", async () => {
    const w = show(session({ name: "帮我看看登录", title_source: "truncated" }));
    await w.setProps({ project: session({ name: "修复登录后的跳转" }) });
    expect(w.get("[data-session-title]").classes()).toContain("at-title-in");
    expect(w.find("[data-title-pending]").exists()).toBe(false);
  });

  it("does not flash on switching to another session whose title came from a reply", async () => {
    for (const title_source of ["truncated", "manual"] as const) {
      const w = show(session({ name: "帮我看看登录", title_source }));
      await w.setProps({ project: session({ id: "s2", name: "补齐 Codex 回归用例" }) });
      expect(w.get("[data-session-title]").classes()).not.toContain("at-title-in");
    }
  });

  it("does not flash a title the user typed", async () => {
    const w = show(session({ name: "帮我看看登录", title_source: "truncated" }));
    await w.setProps({ project: session({ name: "我起的名字", title_source: "manual" }) });
    expect(w.get("[data-session-title]").classes()).not.toContain("at-title-in");
  });

  it("marks a typed title with a pencil", () => {
    expect(show(session({ title_source: "manual" })).get("[data-title-manual]").attributes("aria-label")).toBe("手工命名：不会被回复里的标题覆盖");
    expect(show(session()).find("[data-title-manual]").exists()).toBe(false);
  });

  it("renames on double-click (desktop): PATCH with the new name; a taken name shows the server's 409", async () => {
    const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json({ title: "已经有叫「部署」的项目了", status: 409 }, { status: 409 }));
    const w = show(session());
    await w.get("[data-session-title]").trigger("dblclick");
    expect(w.emitted("update:editing")).toEqual([[true]]);
    await w.setProps({ editing: true });
    await w.get("input").setValue("部署");
    await w.get("input").trigger("keydown", { key: "Enter" });
    await flushPromises();
    const req = fetch.mock.calls[0][0] as Request;
    expect(req.method).toBe("PATCH");
    expect(new URL(req.url).pathname).toBe("/api/projects/s1");
    expect(await req.json()).toEqual({ name: "部署" });
    expect(document.body.textContent).toContain("已经有叫「部署」的项目了");
  });

  it("does not rename on double-click on phones (the ⋯ menu does)", async () => {
    const w = show(session(), true);
    await w.get("[data-session-title]").trigger("dblclick");
    expect(w.emitted("update:editing")).toBeUndefined();
  });
});

describe("row hover text", () => {
  it("names the title's source, status and times of a session", () => {
    const tip = sessionTip(session()).split("\n");
    expect(tip[0]).toBe("修复登录后的跳转");
    expect(tip).toContain("标题来源：取自回复标题");
    expect(tip).toContain("状态：已完成");
    expect(tip).toContain("创建：2026年11月14日 10:00");
    expect(tip).toContain("最后更新：2026年11月14日 11:30");
  });

  it("names the other sources, and 等你处理 while cards wait", () => {
    const tip = sessionTip(session({ title_source: "truncated", waiting: 2 }));
    expect(tip).toContain("标题来源：首条消息截断");
    expect(tip).toContain("状态：等你处理");
    expect(titleSourceLabel("manual")).toBe("手工命名");
    expect(titleSourceLabel("fallback")).toBe("兜底");
  });

  it("dates a thread row by its last activity", () => {
    const tip = threadTip(thread(12, { title: "员工通信与审批", created_at: "2026-11-14T09:00:00" }), "进行中", "2026-11-15T08:05:00", "dev-2 在做网页卡片").split("\n");
    expect(tip).toEqual(["#12 员工通信与审批", "标题来源：开讨论串时写入", "状态：进行中", "创建：2026年11月14日 9:00", "最后更新：2026年11月15日 8:05", "dev-2 在做网页卡片"]);
  });
});

describe("SessionMenu", () => {
  const items = () => [...document.body.querySelectorAll(".el-dropdown-menu__item")] as HTMLElement[];
  const item = (text: string) => items().find((e) => e.textContent?.includes(text));
  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = "";
  });

  /** The session header: title and ⋯ menu sharing `editing`, as on SessionPage. */
  function header(p: ProjectView) {
    const qc = new QueryClient();
    const Host = defineComponent(() => {
      const editing = ref(false);
      return () => [
        h(SessionTitle, { project: p, editing: editing.value, "onUpdate:editing": (v: boolean) => (editing.value = v) }),
        h(SessionMenu, { onRename: () => (editing.value = true) }),
      ];
    });
    return mount(Host, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }]] as never[] }, attachTo: document.body });
  }
  async function open(w: ReturnType<typeof header>) {
    await w.get("[data-session-menu]").trigger("click");
    await vi.waitFor(() => expect(items().length).toBeGreaterThan(0));
  }

  it("offers only 重命名", async () => {
    await open(header(session()));
    expect(items().map((e) => e.textContent?.trim())).toEqual(["重命名"]);
  });

  it("⋯ → 重命名 edits in place, and the field stays open after the menu closes", async () => {
    const w = header(session());
    await open(w);
    item("重命名")!.click();
    await vi.waitFor(() => expect(w.find("input").exists()).toBe(true));
    await new Promise((r) => setTimeout(r, 400));
    await flushPromises();
    expect(w.find("input").exists()).toBe(true);
    expect(document.activeElement).toBe(w.get("input").element);
  });
});
