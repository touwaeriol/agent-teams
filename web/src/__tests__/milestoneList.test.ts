// @vitest-environment jsdom
// MilestoneList and its editor: draft, confirmed, an older project, and saving over a list changed meanwhile.
import { flushPromises } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { h } from "vue";
import { keys } from "@/api/queries";
import type { MilestoneList as List, ThreadView } from "@/api/views";
import MilestoneList from "@/components/app/milestones/MilestoneList.vue";
import { milestone, milestones, project, thread } from "./fixtures";
import { mountPage, serve, writes } from "./mountPage";

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

const [a, b] = [milestone("a", { title: "能记账", status: "doing", tasks_total: 1 }), milestone("b", { title: "能同步" })];

async function open(list: List, threads: ThreadView[] = [], props: Record<string, unknown> = {}) {
  const events: unknown[][] = [];
  const Host = { render: () => h(MilestoneList, { pid: "p1", threads, onOpen: (no: number) => events.push(["open", no]), onEdit: () => events.push(["edit"]), ...props }) };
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

  describe("under a filter", () => {
    type Page = Awaited<ReturnType<typeof open>>["w"];
    const choose = (w: Page, label: string) => w.findAll("[data-task-filters] button").find((x) => x.text().startsWith(label))!.trigger("click");
    const groups = (w: Page) => w.findAll("[data-milestone-id]").map((x) => x.attributes("data-milestone-id"));
    const NOTHING = "没有符合当前筛选的任务。";

    it("lists only the milestones with such tasks, or says there are none", async () => {
      serve({});
      const { w } = await open(milestones([a, b]), [thread(3, { milestone_id: "a" }), thread(4, { milestone_id: "b", status: "review" }), thread(5, { status: "review" })]);
      expect(groups(w)).toEqual(["a", "b", "none"]);
      await choose(w, "进行中");
      expect(groups(w)).toEqual(["a"]);
      await choose(w, "等你验收");
      expect(groups(w)).toEqual(["b", "none"]);
      await choose(w, "等你决定");
      expect(groups(w)).toEqual([]);
      expect(w.text()).toContain(NOTHING);
      await choose(w, "全部");
      expect(groups(w)).toEqual(["a", "b", "none"]);
    });

    it("已完成 keeps and fetches a milestone whose finished tasks the home left out", async () => {
      serve({ "GET /api/projects/p1/threads": [thread(1, { milestone_id: "b", status: "done" })] });
      const { w } = await open({ ...milestones([a, { ...b, tasks_total: 1, tasks_done: 1 }]), done: 1 }, [thread(3, { milestone_id: "a" })]);
      await choose(w, "已完成");
      expect(groups(w)).toEqual(["b"]);
      await vi.waitFor(() => expect(w.findAll("[data-task-row]").map((r) => r.attributes("data-task-row"))).toEqual(["1"]));
    });

    it("已归档 says there are none only once they were asked for", async () => {
      let answer!: (list: ThreadView[]) => void;
      serve({ "GET /api/projects/p1/threads": () => new Promise<ThreadView[]>((r) => (answer = r)) });
      const { w } = await open({ ...milestones([a, b]), archived: 1 }, [thread(3, { milestone_id: "a" })]);
      await choose(w, "已归档");
      await flushPromises();
      expect(groups(w)).toEqual([]);
      expect(w.text()).not.toContain(NOTHING);
      answer([thread(9, { milestone_id: "b", status: "archived" })]);
      await vi.waitFor(() => expect(groups(w)).toEqual(["b"]));
    });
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
