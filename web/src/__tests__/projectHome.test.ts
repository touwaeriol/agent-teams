// @vitest-environment jsdom
// The project home: its one-line state, one visit's changes, and the page (what shows when, seen, edit by address).
import { flushPromises } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { keys } from "@/api/queries";
import Overview from "@/pages/Overview.vue";
import { continueVisit, endedCut, HOME_ENDED, homeLine, teamSummary, VISIT_MS } from "@/pages/overview/logic";
import { resetVisits } from "@/pages/overview/useVisit";
import { feedEntry, finding, home, milestone, milestones, project, resizeWindow, thread, waitingItem } from "./fixtures";
import { mountPage, seedHome, serve, writes } from "./mountPage";

const open = (h = home(), query = "") => mountPage(Overview, `/projects/p1/overview${query}`, "/projects/:pid/overview", (qc) => seedHome(qc, h));

beforeEach(() => {
  resizeWindow(1440);
  resetVisits();
});
afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("homeLine", () => {
  const done = milestone("a", { status: "done" });
  it("tells how far the milestones are", () => {
    expect(homeLine(milestones([done, milestone("b", { title: "能同步", status: "doing" })]), [], false)).toBe("2 个里程碑完成了 1 个，正在做「能同步」");
    expect(homeLine(milestones([done, milestone("b", { title: "能同步" })]), [], false)).toBe("2 个里程碑完成了 1 个，下一个是「能同步」");
    expect(homeLine(milestones([done]), [], false)).toBe("1 个里程碑全部完成");
    expect(homeLine(milestones([done], "draft"), [], false)).toBe("统筹拆好了 1 个里程碑，等你确认后开工");
  });
  it("does not say all is done while tasks go on; failed and archived ones have ended", () => {
    const list = milestones([done]);
    const ended = [thread(2, { status: "done" }), thread(3, { status: "failed" }), thread(4, { status: "archived" })];
    expect(homeLine(list, [thread(1), ...ended], false)).toBe("1 个里程碑全部完成，还有 1 个任务没结束");
    expect(homeLine(list, ended, false)).toBe("1 个里程碑全部完成");
  });
  it("counts the tasks of a project without milestones, the done ones only when none is left out", () => {
    expect(homeLine(milestones(), [], true)).toBe("统筹正在按你的目标拆里程碑，拆好后请你确认");
    expect(homeLine(milestones(), [], false)).toBe("还没有任务");
    expect(homeLine(milestones(), [thread(1), thread(2, { status: "done" })], false)).toBe("1 个任务还没结束，已完成 1 个");
    const many = Array.from({ length: HOME_ENDED }, (_, i) => thread(i + 2, { status: "done" }));
    expect(endedCut(many)).toBe(true);
    expect(homeLine(milestones(), [thread(1), ...many], false)).toBe("1 个任务还没结束");
  });
});

it("teamSummary names the lead and the members", () => {
  expect(teamSummary([{ tier: "lead", title: "组长", role: "lead" }, { tier: "member", title: "开发", role: "dev" }] as never)).toBe("组长 + 开发");
});

describe("continueVisit", () => {
  const [one, two] = [feedEntry(1), feedEntry(2)];
  const first = continueVisit(undefined, { seen_at: "2026-11-14T09:00:00Z", items: [one] }, 0);
  it("keeps what was new while the user is still around, adding what came meanwhile", () => {
    const next = continueVisit(first, { seen_at: one.created_at, items: [two] }, VISIT_MS);
    expect(next.items.map((e) => e.id)).toEqual([2, 1]);
    expect(next.seenAt).toBe("2026-11-14T09:00:00Z");
    expect(continueVisit(next, { seen_at: null, items: [two] }, VISIT_MS).items).toHaveLength(2);
  });
  it("starts over when the user comes back later", () => {
    expect(continueVisit(first, { seen_at: one.created_at, items: [] }, VISIT_MS + 1)).toEqual({ seenAt: one.created_at, items: [], at: VISIT_MS + 1 });
  });
});

describe("the page", () => {
  it("shows what waits, the milestones and the side boxes, and reports what was seen with the time as it came", async () => {
    const calls = serve({ "POST /api/projects/p1/seen": {} });
    const { w } = await open(home({
      waiting: [waitingItem("q1")],
      milestones: milestones([milestone("a", { title: "能记账", status: "doing" })]),
      threads: [thread(12, { milestone_id: "a", status: "waiting" })],
      changes: { seen_at: "2026-11-14T09:00:00Z", items: [feedEntry(2), feedEntry(1)] },
      findings: [finding("f1")],
    }));
    expect(w.get("[data-overview-status]").text()).toContain("有 1 件事等你");
    // The cards bring their own title and count: once on the page.
    expect(w.get("[data-waiting-cards]").text()).toContain("选哪个？");
    expect(w.findAll("h2").filter((x) => x.text().startsWith("等你处理"))).toHaveLength(1);
    expect(w.get("[data-task-row='12']").text()).toContain("等你回答：选哪个？");
    expect(w.find("[data-finding=f1]").exists()).toBe(true);
    expect(w.findAll("[data-change]").map((c) => c.attributes("data-change"))).toEqual(["2", "1"]);
    expect(writes(calls)).toEqual([{ method: "POST", path: "/api/projects/p1/seen", body: { at: "2026-11-14T10:00:02.123456Z" } }]);
  });

  it("keeps the changes on screen once the server counts them as seen, and does not report an empty list", async () => {
    const calls = serve({ "POST /api/projects/p1/seen": {} });
    const { w, qc } = await open(home({ changes: { seen_at: null, items: [feedEntry(1)] } }));
    qc.setQueryData(keys.home("p1"), home({ changes: { seen_at: feedEntry(1).created_at, items: [] } }));
    await flushPromises();
    expect(w.findAll("[data-change]")).toHaveLength(1);
    expect(writes(calls)).toHaveLength(1);
  });

  it("reports nothing as seen while the tab is in the background", async () => {
    vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    const calls = serve({ "POST /api/projects/p1/seen": {} });
    await open(home({ changes: { seen_at: null, items: [feedEntry(1)] } }));
    expect(writes(calls)).toEqual([]);
  });

  it("shows a draft once: where it is confirmed, not in 等你处理 too", async () => {
    serve({});
    const { w } = await open(home({ waiting: [waitingItem("m", { kind: "milestones" })], milestones: milestones([milestone("a")], "draft") }));
    expect(w.find("[data-milestone-editor=draft]").exists()).toBe(true);
    expect(w.find("[data-waiting-cards]").exists()).toBe(false);
    expect(w.get("[data-overview-status]").text()).toBe("统筹拆好了 1 个里程碑，等你确认后开工");
  });

  it("while the goal is being split, shows only that", async () => {
    serve({});
    const { w } = await open(home({ project: project("p1", { goal: "记账", created_at: new Date().toISOString() }) }));
    expect(w.find("[data-milestone-splitting]").exists()).toBe(true);
    expect(w.find("aside").exists()).toBe(false);
  });

  describe("?finding= (a push about a finding)", () => {
    const scrolled: (string | undefined)[] = [];
    const marked = (w: Awaited<ReturnType<typeof open>>["w"]) => w.findAll("[data-finding][aria-current]").map((f) => f.attributes("data-finding"));
    beforeEach(() => {
      scrolled.length = 0;
      HTMLElement.prototype.scrollIntoView = function (this: HTMLElement) {
        scrolled.push(this.dataset.finding);
      };
      serve({});
    });

    it("scrolls to it, marks it and leaves the address; opened again, scrolls again", async () => {
      const { w, router } = await open(home({ findings: [finding("f1"), finding("f2")] }), "?finding=f2");
      expect(scrolled).toEqual(["f2"]);
      expect(marked(w)).toEqual(["f2"]);
      expect(router.currentRoute.value.fullPath).toBe("/projects/p1/overview");
      await router.push("/projects/p1/overview?finding=f2");
      await flushPromises();
      expect(scrolled).toEqual(["f2", "f2"]);
    });

    it("coming from another page, scrolls after the shell put the new page at its top", async () => {
      const toTop = (to: { path: string }, from: { path: string }) => (to.path !== from.path && scrolled.push("top"), false as const);
      const { router } = await mountPage(Overview, "/inbox", "/projects/:pid/overview", (qc) => seedHome(qc, home({ findings: [finding("f2")] })), toTop);
      scrolled.length = 0;
      await router.push("/projects/p1/overview?finding=f2");
      await flushPromises();
      expect(scrolled).toEqual(["top", "f2"]);
    });

    it("finds one that only the fresh answer has", async () => {
      const { w, qc } = await open(home(), "?finding=f2");
      expect(scrolled).toEqual([]);
      qc.setQueryData(keys.home("p1"), home({ findings: [finding("f2")] }));
      await flushPromises();
      expect(scrolled).toEqual(["f2"]);
      expect(marked(w)).toEqual(["f2"]);
    });

    it("shows the home as usual when it is dealt with or unknown", async () => {
      const { w, router } = await open(home({ findings: [finding("f1")] }), "?finding=gone");
      expect(w.get("h1").text()).toBe("口袋记账");
      expect(scrolled).toEqual([]);
      expect(marked(w)).toEqual([]);
      expect(router.currentRoute.value.fullPath).toBe("/projects/p1/overview");
    });
  });

  it("?edit=1 opens the milestones for editing; closing takes it off the address", async () => {
    serve({});
    const { w, router } = await open(home({ milestones: milestones([milestone("a")]) }), "?edit=1");
    await w.get("[data-milestone-editor=edit] [data-milestone-actions]").findAll("button").find((b) => b.text() === "取消")!.trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/projects/p1/overview");
    expect(w.find("[data-milestone-list=ready]").exists()).toBe(true);
  });

  it("offers to try again when it cannot be read", async () => {
    let answers = 0;
    serve({ "GET /api/projects/p1/home": () => (answers++ ? home() : new Error("服务忙")) });
    const { w } = await mountPage(Overview, "/projects/p1/overview", "/projects/:pid/overview");
    await vi.waitFor(() => expect(w.text()).toContain("打不开项目首页"));
    await w.findAll("button").find((b) => b.text() === "重试")!.trigger("click");
    await vi.waitFor(() => expect(w.find("h1").text()).toBe("口袋记账"));
  });

  it("does not take a message before the coordinator's conversation is known; then sends it there and goes to its chat", async () => {
    const calls = serve({ "POST /api/conversations/c1/messages": {} });
    const { w, router, qc } = await open();
    const box = () => w.get("[data-overview-composer] textarea");
    await box().setValue("先做导出");
    await box().trigger("keydown", { key: "Enter" });
    expect(writes(calls)).toEqual([]);
    qc.setQueryData(keys.coordinator("p1"), { conversation_id: "c1", employee: null });
    await flushPromises();
    await box().setValue("先做导出");
    await box().trigger("keydown", { key: "Enter" });
    await flushPromises();
    expect(writes(calls)[0]).toMatchObject({ path: "/api/conversations/c1/messages", body: { content: "先做导出" } });
    expect(router.currentRoute.value.path).toBe("/projects/p1");
  });
});
