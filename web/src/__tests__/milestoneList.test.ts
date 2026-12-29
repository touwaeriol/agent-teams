// @vitest-environment jsdom
// MilestoneList and its editor: draft, confirmed, an older project, and saving over a list changed meanwhile.
import { enableAutoUnmount, flushPromises } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { h } from "vue";
import { keys } from "@/api/queries";
import type { MilestoneList as List, ThreadView } from "@/api/views";
import MilestoneList from "@/components/app/milestones/MilestoneList.vue";
import { SELECTION_BOTTOM, SELECTION_TOP } from "@/components/app/milestones/milestones";
import { projectUiKey } from "@/stores/projectUi";
import { milestone, milestones, project, resizeWindow, thread } from "./fixtures";
import { mountPage, serve, writes } from "./mountPage";

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});
enableAutoUnmount(afterEach); // before the document is emptied: another window size renders what is still mounted

const [a, b] = [milestone("a", { title: "能记账", status: "doing", tasks_total: 1 }), milestone("b", { title: "能同步" })];

async function open(list: List, threads: ThreadView[] = [], props: Record<string, unknown> = {}) {
  const events: unknown[][] = [];
  const rows = () => h(MilestoneList, { pid: "p1", threads, onOpen: (no: number) => events.push(["open", no]), onEdit: () => events.push(["edit"]), ...props });
  const Host = { render: () => h("div", [h("div", { id: SELECTION_TOP }), rows(), h("div", { id: SELECTION_BOTTOM })]) };
  const page = await mountPage(Host, "/projects/p1/overview", "/projects/:pid/overview", (qc) => {
    qc.setQueryData(keys.milestones("p1"), list);
    qc.setQueryData(keys.project("p1"), project("p1"));
    qc.setQueryData(keys.coordinator("p1"), { conversation_id: "c1", employee: null });
  });
  return { ...page, events };
}

describe("confirmed milestones", () => {
  it("opens the one under way, the others on a click, and a task on its row", async () => {
    serve({});
    const { w, events } = await open(milestones([a, b]), [thread(3, { milestone_id: "a" }), thread(4, { milestone_id: "b" }), thread(5)]);
    expect(w.findAll("[data-task-row]").map((r) => r.attributes("data-task-row"))).toEqual(["3"]);
    await w.get("[data-milestone-id=b] button").trigger("click");
    await w.get("[data-task-row='4']").trigger("click");
    expect(events).toEqual([["open", 4]]);
    expect(w.get("[data-milestone-id=none]").text()).toContain("没归到里程碑的任务");
  });

  it("asks for all tasks of an open or filtered milestone when the home left older ones out", async () => {
    serve({ "GET /api/projects/p1/threads": [thread(3, { milestone_id: "a" }), thread(1, { milestone_id: "a", status: "done" })] });
    const spy = vi.mocked(globalThis.fetch);
    const { w } = await open(milestones([{ ...a, tasks_total: 2 }]), [thread(3, { milestone_id: "a" })]);
    await vi.waitFor(() => expect(w.findAll("[data-task-row]")).toHaveLength(2));
    expect(spy.mock.calls.some(([req]) => String(req instanceof Request ? req.url : req).includes("/api/projects/p1/threads?milestone_id=a"))).toBe(true);
  });

  it("indents a milestone's tasks under its title, less in the compact list, and not the tasks by state", async () => {
    serve({});
    const inside = [thread(3, { milestone_id: "a" })];
    const wide = await open(milestones([a]), inside);
    expect(wide.w.get("[data-milestone-tasks]").classes()).toEqual(expect.arrayContaining(["pl-[26px]", "single:pl-4"]));
    expect(wide.w.get("[data-milestone-tasks]").find("[data-task-row='3']").exists()).toBe(true);
    const compact = await open(milestones([a]), inside, { compact: true });
    expect(compact.w.get("[data-milestone-tasks]").classes()).toContain("pl-4");
    const byState = await open(milestones(), inside);
    expect(byState.w.find("[data-task-row='3']").exists()).toBe(true);
    expect(byState.w.find("[data-milestone-tasks]").exists()).toBe(false);
  });

  it("marks a milestone done", async () => {
    const calls = serve({ "PATCH /api/projects/p1/milestones/a": milestones([{ ...a, status: "done" }]) });
    const { w } = await open(milestones([a]));
    await w.get("[data-milestone-status]").trigger("click");
    await flushPromises();
    expect(writes(calls)).toEqual([{ method: "PATCH", path: "/api/projects/p1/milestones/a", body: { status: "done" } }]);
  });

  it("the compact list asks its page to edit", async () => {
    serve({});
    const { w, events } = await open(milestones([a]), [], { compact: true });
    await w.get("[data-milestone-edit]").trigger("click");
    expect(events).toEqual([["edit"]]);
    expect(w.find("[data-milestone-editor]").exists()).toBe(false);
  });
});

describe("on a phone", () => {
  beforeEach(() => resizeWindow(390));
  afterEach(() => {
    resizeWindow(1440);
    localStorage.clear();
  });
  const done = milestone("c", { title: "能登录", status: "done", done_when: "能登录就行", tasks_total: 2, tasks_done: 2 });
  const doing = { ...a, done_when: "第一行\n第二行" };
  const items = [done, b, doing];
  const inside = [
    thread(1, { milestone_id: "c", status: "done", summary: "登录做好了" }),
    thread(2, { milestone_id: "a", status: "done", summary: "记账做好了", pr_number: 7 }),
    thread(3, { milestone_id: "a" }),
  ];
  type Wrapper = Awaited<ReturnType<typeof open>>["w"];
  const visible = (w: Wrapper) => w.findAll("[data-milestone-id]").filter((m) => m.isVisible()).map((m) => m.attributes("data-milestone-id"));
  const FOLD = "[data-done-milestones-fold]";

  it("starts with the milestone under way, open, and folds the completed ones until asked, which it remembers", async () => {
    serve({ "GET /api/me": { id: "u1" } });
    const { w } = await open(milestones(items), inside);
    expect(visible(w)).toEqual(["a", "b"]);
    expect(w.get("[data-milestone-id=a] button").attributes("aria-expanded")).toBe("true");
    expect(w.get(FOLD).text()).toBe("已完成 1 个里程碑2/2");
    expect(w.get(FOLD).attributes("aria-expanded")).toBe("false");
    await w.get(FOLD).trigger("click");
    expect(visible(w)).toEqual(["a", "b", "c"]);
    expect(JSON.parse(localStorage.getItem(projectUiKey("u1", "p1"))!).milestones.home.unfolded).toEqual({ ":done": true });
    await w.get(FOLD).trigger("click");
    expect(visible(w)).toEqual(["a", "b"]);
  });

  it("shows every milestone in its order under another filter, and on a wide window", async () => {
    serve({});
    const { w } = await open(milestones(items), inside);
    await w.findAll("[data-task-filters] button").find((x) => x.text().startsWith("已完成"))!.trigger("click");
    expect(w.find(FOLD).exists()).toBe(false);
    expect(visible(w)).toEqual(["c", "b", "a"]);
    resizeWindow(1440);
    const wide = await open(milestones(items), inside);
    expect(wide.w.find(FOLD).exists()).toBe(false);
    expect(visible(wide.w)).toEqual(["c", "b", "a"]);
    expect(wide.w.get("[data-milestone-id=c]").text()).toContain("2/2 个任务");
  });

  it("the narrow panel of a wide window folds them too", async () => {
    resizeWindow(1440);
    serve({});
    const { w } = await open(milestones(items), inside, { compact: true });
    expect(visible(w)).toEqual(["a", "b"]);
  });

  it("picks the tasks of the folded milestones with 全选, also those the page left out", async () => {
    serve({ "GET /api/projects/p1/threads": [inside[0], thread(9, { milestone_id: "c", status: "done" })] });
    const { w } = await open(milestones(items), inside, { selectable: true });
    const row = w.get("[data-task-row='3']").element as HTMLElement;
    row.focus();
    row.dispatchEvent(new KeyboardEvent("keydown", { key: "a", ctrlKey: true, bubbles: true, cancelable: true }));
    await flushPromises();
    expect(w.get(FOLD).attributes("aria-expanded")).toBe("false");
    await w.get(FOLD).trigger("click");
    await w.get("[data-milestone-id=c] button").trigger("click");
    expect(w.findAll("[data-milestone-id=c] [data-picked]").map((t) => t.attributes("data-task")).sort()).toEqual(["1", "9"]);
  });

  it("in the phone's sheet, outside [data-single], the filters are one small line to the sheet's edges; the side panel's wrap", async () => {
    serve({});
    const filters = async (compact: boolean) => {
      const { w } = await open(milestones(items), inside, { compact });
      return { row: w.get("[data-task-filters]").classes(), chip: w.get("[data-task-filters] button").classes() };
    };
    const sheet = await filters(true);
    expect(sheet.row).toEqual(expect.arrayContaining(["flex-nowrap", "overflow-x-auto", "-mx-3.5", "px-3.5"]));
    expect(sheet.chip).toContain("h-6");
    expect((await filters(false)).row).toEqual(expect.arrayContaining(["flex-nowrap", "-mx-4", "px-4"]));
    resizeWindow(1440);
    const side = await filters(true);
    expect(side.row).toContain("flex-wrap");
    expect(side.row.filter((c) => c.startsWith("-mx"))).toEqual([]);
    expect(side.chip).toContain("h-[26px]");
  });

  it("gives no count for completed milestones without tasks", async () => {
    serve({});
    const { w } = await open(milestones([milestone("e", { status: "done" }), doing]), inside);
    expect(w.get(FOLD).text()).toBe("已完成 1 个里程碑");
  });

  it("the arrow keys pass over the tasks of the folded milestones", async () => {
    serve({});
    const { w } = await open(milestones(items), inside);
    /** The tasks the focus comes by, going down past the end and back up. */
    const walk = async () => {
      (w.get("[data-task-row='3']").element as HTMLElement).focus();
      const seen = new Set<string | undefined>();
      for (const key of [...Array(4).fill("ArrowDown"), ...Array(4).fill("ArrowUp")]) {
        document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }));
        await flushPromises();
        seen.add((document.activeElement as HTMLElement).dataset.taskRow);
      }
      return [...seen].sort();
    };
    await w.get(FOLD).trigger("click");
    await w.get("[data-milestone-id=c] button").trigger("click");
    expect(await walk()).toEqual(["1", "2", "3"]);
    await w.get(FOLD).trigger("click");
    expect(await walk()).toEqual(["2", "3"]);
  });

  it("查看 after a batch opens the fold and the milestone of a task it skipped, and picks it", async () => {
    serve({ "POST /api/projects/p1/threads/batch": { done: [{ id: "t2", no: 2 }], skipped: [{ id: "t1", no: 1, code: "failed", reason: "" }] } });
    const { w } = await open(milestones(items), inside, { selectable: true });
    await w.get(FOLD).trigger("click");
    const c = () => w.get("[data-milestone-id=c] button");
    await c().trigger("click");
    for (const no of [1, 2]) await w.get(`[data-task-row='${no}']`).trigger("click", { ctrlKey: true });
    await c().trigger("click");
    await w.get(FOLD).trigger("click");
    document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "e", bubbles: true, cancelable: true }));
    const look = () => [...document.querySelectorAll<HTMLElement>("button")].find((x) => x.textContent?.trim() === "查看");
    await vi.waitFor(() => expect(look()).toBeTruthy());
    expect(w.get(FOLD).attributes("aria-expanded")).toBe("false");
    look()!.click();
    await flushPromises();
    expect(w.get(FOLD).attributes("aria-expanded")).toBe("true");
    expect(c().attributes("aria-expanded")).toBe("true");
    expect(w.findAll("[data-picked]").map((t) => t.attributes("data-task"))).toEqual(["1"]);
  });

  it("an open milestone's summary opens in full on a click; a closed one's belongs to the row", async () => {
    serve({});
    const { w } = await open(milestones(items), inside);
    const summary = () => w.get("[data-milestone-id=a] [data-milestone-summary]");
    const toggle = () => w.get("[data-milestone-id=a] button");
    expect(summary().classes()).toContain("line-clamp-2");
    expect(summary().attributes("title")).toContain("第二行");
    await summary().trigger("click");
    expect(summary().classes()).toContain("whitespace-pre-line");
    expect(summary().attributes("title")).toBeUndefined();
    expect(toggle().attributes("aria-expanded")).toBe("true");
    await toggle().trigger("click");
    expect(summary().classes()).toContain("line-clamp-1");
    await summary().trigger("click");
    expect(toggle().attributes("aria-expanded")).toBe("true");
    expect(summary().classes()).toContain("line-clamp-2");
  });

  it("a completed milestone has its summary only while open", async () => {
    serve({});
    const { w } = await open(milestones(items), inside);
    await w.get(FOLD).trigger("click");
    expect(w.get("[data-milestone-id=c]").text()).not.toContain("能登录就行");
    await w.get("[data-milestone-id=c] button").trigger("click");
    expect(w.get("[data-milestone-id=c]").text()).toContain("能登录就行");
  });

  it("a finished task is one line, its PR an icon; an open one keeps the line under it", async () => {
    serve({});
    const { w } = await open(milestones(items), inside);
    const finished = w.get("[data-task-row='2']");
    expect(finished.text()).not.toContain("记账做好了");
    expect(finished.get("[data-task-pr]").attributes("title")).toBe("PR #7");
    expect(w.get("[data-task-row='3']").element.children).toHaveLength(2);
    resizeWindow(1440);
    const wide = await open(milestones(items), inside);
    expect(wide.w.get("[data-task-row='2']").text()).toContain("记账做好了");
  });
});

describe("a project without milestones", () => {
  it("lists its tasks by state and asks the coordinator to sort them, going on to its chat", async () => {
    const calls = serve({ "POST /api/conversations/c1/messages": {} });
    const { w, router } = await open(milestones(), [thread(1), thread(2, { status: "review" })]);
    expect(w.findAll("h3").map((x) => x.text())).toEqual(["等你处理 · 1", "进行中 · 1"]);
    await w.get("[data-milestone-ask]").trigger("click");
    await flushPromises();
    expect(String((writes(calls)[0].body as { content: string }).content)).toContain("请整理这个项目的里程碑");
    expect(router.currentRoute.value.path).toBe("/projects/p1");
  });
});

describe("the draft", () => {
  const saveButton = "[data-milestone-save]";
  it("is confirmed with the user's changes, over the version it was read from", async () => {
    const calls = serve({ "PUT /api/projects/p1/milestones": milestones([a, b], "ready", "r2") });
    const { w } = await open(milestones([a, b], "draft"));
    expect(w.get(saveButton).text()).toBe("按这个开始");
    await w.findAll<HTMLInputElement>("[data-ms-title]")[0].setValue("能记一笔");
    await w.findAll("button[aria-label=下移]")[0].trigger("click");
    await w.get(saveButton).trigger("click");
    await flushPromises();
    expect(writes(calls)[0].body).toEqual({ rev: "r1", items: [{ id: "b", title: "能同步", done_when: "" }, { id: "a", title: "能记一笔", done_when: "" }] });
    expect(w.find("[data-milestone-list=ready]").exists()).toBe(true);
  });

  it("does not save rows without a name", async () => {
    const calls = serve({});
    const { w } = await open(milestones([a], "draft"));
    await w.get("[data-ms-title]").setValue("");
    await w.get("textarea[aria-label=完成标准]").setValue("能用");
    await w.get(saveButton).trigger("click");
    expect(writes(calls)).toEqual([]);
  });

  it("changed by the coordinator meanwhile: takes it silently when untouched, else asks before dropping my edit", async () => {
    serve({});
    const { w, qc } = await open(milestones([a], "draft"));
    const title = () => w.get<HTMLInputElement>("[data-ms-title]").element.value;
    qc.setQueryData(keys.milestones("p1"), milestones([{ ...a, title: "二稿" }], "draft", "r2"));
    await flushPromises();
    expect(title()).toBe("二稿");

    await w.get("[data-ms-title]").setValue("我的");
    qc.setQueryData(keys.milestones("p1"), milestones([{ ...a, title: "三稿" }], "draft", "r3"));
    await flushPromises();
    expect(title()).toBe("我的");
    expect(w.get(saveButton).attributes("disabled")).toBeDefined();
    await w.get("[data-milestone-stale] button").trigger("click");
    expect(title()).toBe("三稿");
    expect(w.get(saveButton).attributes("disabled")).toBeUndefined();
  });
});
