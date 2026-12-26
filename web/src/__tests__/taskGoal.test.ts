// @vitest-environment jsdom
// The goal of a task, edited in place (TaskGoal in TaskFacts): only Enter and 保存 save, and an edit stays with its task.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import { watch } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import type { ThreadView } from "@/api/views";
import { canEditGoal, goalChange, goalDrafts, goalLength, oneLine } from "@/components/app/thread/goal";
import TaskFacts from "@/components/app/thread/TaskFacts.vue";
import { keys } from "@/api/queries";
import { toast } from "@/lib/toast";
import { thread } from "./fixtures";

describe("goal.ts", () => {
  it("is read-only for ended tasks and for servers that send no goal", () => {
    expect(canEditGoal(thread(1, { goal: "" }))).toBe(true);
    for (const status of ["queued", "waiting", "paused", "review"] as const) expect(canEditGoal(thread(1, { goal: "a", status }))).toBe(true);
    for (const status of ["done", "failed", "archived"] as const) expect(canEditGoal(thread(1, { goal: "a", status }))).toBe(false);
    expect(canEditGoal(thread(1, { goal: undefined }))).toBe(false);
  });

  it("puts pasted lines on one line and counts characters, not UTF-16 units", () => {
    expect(oneLine("一\r\n  二\n\n三 四")).toBe("一 二 三 四");
    expect(goalLength(" 目标🎯 ")).toBe(3);
  });

  it("sends only what changes the goal", () => {
    const own = { title: "标题", goal: "目标" };
    expect(goalChange(own, { from: "目标", text: " 新目标\n第二行 " })).toBe("新目标 第二行");
    expect(goalChange(own, { from: "目标", text: " 目标 " })).toBeNull();
    expect(goalChange(own, { from: "目标", text: "  " })).toBe("");
    // The goal changed elsewhere meanwhile: an untouched box does not put the old one back.
    expect(goalChange({ title: "标题", goal: "别处改的" }, { from: "目标", text: "目标" })).toBeNull();
    for (const goal of ["", "标题"]) {
      expect(goalChange({ title: "标题", goal }, { from: "标题", text: "标题" })).toBeNull();
      expect(goalChange({ title: "标题", goal }, { from: "标题", text: "" })).toBeNull();
    }
  });
});

describe("TaskGoal", () => {
  let unmount = () => {};
  afterEach(() => {
    unmount();
    goalDrafts.clear();
    vi.restoreAllMocks();
    document.body.innerHTML = "";
  });

  const task = (patch: Partial<ThreadView> = {}, no = 12) => thread(no, { title: "员工通信", goal: "网页直接点卡片", ...patch });

  async function open(t = task(), answer?: () => Response | Promise<Response>) {
    const patches: { url: string; body: unknown }[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const req = new Request(input instanceof Request ? input : new URL(String(input), "http://localhost"), init);
      if (req.method !== "PATCH") return Response.json({});
      const body = (await req.json()) as Partial<ThreadView>;
      patches.push({ url: new URL(req.url).pathname, body });
      return answer ? answer() : Response.json({ ...t, ...body });
    });
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const outerEsc = vi.fn();
    document.addEventListener("keydown", outerEsc);
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(TaskFacts, {
      props: { pid: "p1", thread: t },
      global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] },
      attachTo: document.body,
    });
    unmount = () => {
      w.unmount();
      document.removeEventListener("keydown", outerEsc);
    };
    await flushPromises();
    const box = () => w.get<HTMLTextAreaElement>("[data-goal-editor] textarea");
    const editing = () => w.find("[data-goal-editor]").exists();
    const edit = async (text?: string) => {
      await w.get("[data-goal-edit]").trigger("click");
      await flushPromises();
      if (text !== undefined) await box().setValue(text);
    };
    return { w, qc, patches, box, editing, edit, outerEsc };
  }

  it("opens on Enter with the goal selected, and Enter saves (not while composing)", async () => {
    const success = vi.spyOn(toast, "success");
    const { w, patches, box, editing } = await open();
    const view = w.get("[data-goal-edit]");
    expect(view.attributes()).toMatchObject({ role: "button", tabindex: "0", "aria-label": "修改目标：网页直接点卡片" });
    await view.trigger("keydown", { key: "Enter" });
    await flushPromises();
    expect(document.activeElement).toBe(box().element);
    expect(box().attributes("enterkeyhint")).toBe("done");
    expect([box().element.value, box().element.selectionStart, box().element.selectionEnd]).toEqual(["网页直接点卡片", 0, 7]);

    await box().setValue("新目标");
    await box().trigger("keydown", { key: "Enter", isComposing: true });
    await flushPromises();
    expect(patches).toEqual([]);
    await box().trigger("keydown", { key: "Enter" });
    await flushPromises();
    expect(patches).toEqual([{ url: "/api/threads/t12", body: { goal: "新目标" } }]);
    expect(success).toHaveBeenCalledWith("目标已更新，组长会看到");
    expect(editing()).toBe(false);
  });

  it("Esc and 取消 drop the edit, and Esc goes no further", async () => {
    const { w, patches, box, editing, edit, outerEsc } = await open();
    await edit("不要了");
    await box().trigger("keydown", { key: "Escape", isComposing: true });
    expect(editing()).toBe(true);
    await box().trigger("keydown", { key: "Escape" });
    await flushPromises();
    expect(editing()).toBe(false);
    expect(outerEsc).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(w.get("[data-goal-edit]").element);
    await edit("也不要");
    await w.get("[data-goal-cancel]").trigger("click");
    expect(editing()).toBe(false);
    expect(patches).toEqual([]);
  });

  it("keeps what is typed when the box loses focus and when the task is updated live", async () => {
    const { w, patches, box, edit } = await open();
    await edit("写到一半");
    await box().trigger("blur");
    await w.setProps({ thread: task({ goal: "别处改的", updated_at: "2026-12-26T00:00:00Z" }) });
    await flushPromises();
    expect(box().element.value).toBe("写到一半");
    expect(patches).toEqual([]);
  });

  it("keeps an edit with its own task", async () => {
    const { w, patches, box, editing, edit } = await open();
    await edit("给 12 的目标");
    await w.setProps({ thread: task({ goal: "另一个目标" }, 13) });
    expect(editing()).toBe(false);
    expect(w.get("[data-task-goal]").text()).toContain("另一个目标");
    await edit("给 13 的目标");
    await box().trigger("keydown", { key: "Enter" });
    await flushPromises();
    await w.setProps({ thread: task() });
    expect(box().element.value).toBe("给 12 的目标");
    await w.get("[data-goal-save]").trigger("click");
    await flushPromises();
    expect(patches).toEqual([
      { url: "/api/threads/t13", body: { goal: "给 13 的目标" } },
      { url: "/api/threads/t12", body: { goal: "给 12 的目标" } },
    ]);
  });

  it("locks the box while saving; a failure keeps the text and says why", async () => {
    const error = vi.spyOn(toast, "error");
    let answer = (_: Response) => {};
    const { w, patches, box, editing, edit } = await open(task(), () => new Promise<Response>((ok) => (answer = ok)));
    await edit("新目标");
    await w.get("[data-goal-save]").trigger("click");
    await flushPromises();
    expect(w.get("[data-goal-save]").attributes("disabled")).toBeDefined();
    expect(w.get("[data-goal-cancel]").attributes("disabled")).toBeDefined();
    expect(box().element.readOnly).toBe(true);
    await box().trigger("keydown", { key: "Enter" });
    await box().trigger("keydown", { key: "Escape" });
    answer(Response.json({ detail: "任务已结束" }, { status: 409 }));
    await flushPromises();
    expect(patches).toHaveLength(1);
    expect(error).toHaveBeenCalledWith("任务已结束");
    expect(editing() && box().element.value).toBe("新目标");
    expect(box().element.readOnly).toBe(false);
  });

  it.each([
    ["success", 200],
    ["failure", 409],
  ])("stays locked when the task is left and opened again during a save (%s)", async (_name, status) => {
    let answer = (_: Response) => {};
    const { w, patches, box, editing, edit } = await open(task(), () => new Promise<Response>((ok) => (answer = ok)));
    await edit("新目标");
    await box().trigger("keydown", { key: "Enter" });
    await w.setProps({ thread: task({}, 13) });
    expect(editing()).toBe(false);
    await w.setProps({ thread: task() });
    expect(box().element.readOnly).toBe(true);
    await box().trigger("keydown", { key: "Enter" });
    await box().trigger("keydown", { key: "Escape" });
    await flushPromises();
    expect(editing()).toBe(true);
    expect(patches).toHaveLength(1);
    answer(Response.json(status === 200 ? task({ goal: "新目标" }) : { detail: "不能改" }, { status }));
    await flushPromises();
    expect(editing()).toBe(status !== 200);
    if (status === 200) return;
    expect(box().element.value).toBe("新目标");
    expect(box().element.readOnly).toBe(false);
  });

  it("puts the saved goal in the cache before the box closes", async () => {
    const { qc, box, editing, edit } = await open();
    qc.setQueryData(keys.thread("t12"), task());
    qc.setQueryData(keys.threads("p1"), [task(), task({}, 13)]);
    const atClose: unknown[] = [];
    const stop = watch(
      () => goalDrafts.has("t12"),
      (on) => {
        if (!on) atClose.push(qc.getQueryData<ThreadView>(keys.thread("t12"))?.goal, qc.getQueryData<ThreadView[]>(keys.threads("p1"))?.map((t) => t.goal));
      },
      { flush: "sync" },
    );
    await edit("新目标");
    await box().trigger("keydown", { key: "Enter" });
    await flushPromises();
    stop();
    expect(atClose).toEqual(["新目标", ["新目标", "网页直接点卡片"]]);
    expect(editing()).toBe(false);
  });

  it("tells assistive technology the count, and that the goal is too long", async () => {
    const { w, box, edit } = await open();
    await edit("字".repeat(300));
    expect(w.get(`[id="${box().attributes("aria-describedby")}"]`).text()).toBe("300 / 300");
    expect(box().attributes("aria-invalid")).toBeUndefined();
    await box().setValue("字".repeat(301));
    expect(box().attributes("aria-invalid")).toBe("true");
  });

  it("closes without a request when nothing changed, clears back to the title, and refuses more than 300 characters", async () => {
    const { w, patches, box, editing, edit } = await open();
    await edit();
    await w.get("[data-goal-save]").trigger("click");
    expect(editing()).toBe(false);
    await edit("字".repeat(301));
    expect(w.get("[data-goal-save]").attributes("disabled")).toBeDefined();
    await box().trigger("keydown", { key: "Enter" });
    expect(editing()).toBe(true);
    expect(patches).toEqual([]);
    await box().setValue("");
    await box().trigger("keydown", { key: "Enter" });
    await flushPromises();
    expect(patches).toEqual([{ url: "/api/threads/t12", body: { goal: "" } }]);
    await w.setProps({ thread: task({ goal: "" }) });
    expect(w.get("[data-goal-edit]").text()).toBe("员工通信");
  });

  it("puts pasted lines on one line with the caret behind them", async () => {
    const { box, edit } = await open();
    await edit();
    const el = box().element;
    el.value = "前一\n二后";
    el.setSelectionRange(4, 4);
    await box().trigger("input");
    await flushPromises();
    expect([el.value, el.selectionStart]).toEqual(["前一 二后", 4]);
  });

  it("does not open when the click ends a text selection, nor on a read-only task", async () => {
    const { w, editing } = await open();
    const view = w.get("[data-goal-edit]");
    window.getSelection()!.selectAllChildren(view.element);
    await view.trigger("click");
    expect(editing()).toBe(false);
    // Pressing on what is selected already is a plain click.
    await view.trigger("mousedown");
    await view.trigger("click");
    expect(editing()).toBe(true);
    window.getSelection()!.removeAllRanges();
    goalDrafts.clear();
    for (const patch of [{ status: "done" }, { goal: undefined }] as const) {
      await w.setProps({ thread: task(patch) });
      expect(w.find("[data-goal-edit]").exists()).toBe(false);
      expect(w.get("[data-task-goal]").text()).toContain(patch.status ? "网页直接点卡片" : "员工通信");
    }
  });
});
