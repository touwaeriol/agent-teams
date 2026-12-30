import { describe, expect, it } from "vitest";
import type { BrowserTab, BrowserView, ConversationBrowsers } from "@/api/views";
import { browserName, cardTab, describe as line, helpAnswer, lookOf, mainTab, located, removable, resolve, shortUrl, sizeOf, tabMark, tabOf, tabTitle, tabUser, typedUrl } from "./browsers";

const tab = (id: string, who: string, own: Partial<BrowserTab> = {}) => ({ id, who, role_title: "测试", title: "", url: "https://a.example/", doing: "", busy: false, asking: null, ...own }) as unknown as BrowserTab;
const browser = (id: string, kind: BrowserView["kind"], tabs: BrowserTab[] = [], own: Partial<BrowserView> = {}) => ({ id, kind, name: "", phase: "live", error: "", external: false, setup: { device: "desktop" }, tabs, ...own }) as unknown as BrowserView;
const list = (...browsers: BrowserView[]) => ({ default: "project", browsers }) as unknown as ConversationBrowsers;
const asking = { question_id: "q", what: "login", reason: "" };

describe("which tab", () => {
  const idle = tab("T1", "lead-1");
  const busy = tab("T2", "a2", { busy: true });
  const asks = tab("T3", "a3", { asking } as Partial<BrowserTab>);
  const own = browser("b2", "task", [tab("T4", "a2")]);
  const all = list(browser("b1", "project", [idle, busy, asks]), own);
  it("the one that waits for the user, else a busy one, else the first", () => {
    expect(mainTab(located(all))?.tab.id).toBe("T3");
    expect(mainTab(located(list(browser("b", "project", [idle, busy]))))?.tab.id).toBe("T2");
    expect(mainTab(located(list(browser("b", "project", [idle]))))?.tab.id).toBe("T1");
  });
  it("a tab's or a browser's key; an unknown one shows the main tab", () => {
    expect(resolve(all, "T1").tab?.id).toBe("T1");
    expect(resolve(all, "b2").tab?.id).toBe("T4");
    expect(resolve(all, "gone").tab?.id).toBe("T3");
    expect(resolve(list(browser("b", "task")), "b")).toMatchObject({ browser: { id: "b" }, tab: undefined });
    expect(resolve(null, "x")).toEqual({ browser: undefined, tab: undefined });
  });
  it("an employee's busy tab, else its newest; a card's closed tab gives way to its author's newest", () => {
    expect(tabOf(all, "a2")?.tab.id).toBe("T2");
    expect(cardTab(all, "T1", "a2")?.tab.id).toBe("T1");
    expect(cardTab(all, "gone", "a2")?.tab.id).toBe("T4");
    expect(cardTab(all, "gone", "a9")).toBeUndefined();
    expect(cardTab(list(browser("b", "project", [tab("mine", "")])), "gone", "")).toBeUndefined();
  });
});

describe("words", () => {
  it("numbers browsers of one kind and lets only a task's own be closed", () => {
    const [a, b, c] = [browser("a", "task"), browser("b", "task"), browser("c", "task", [], { name: "日语手机" })];
    expect([a, b, c].map((x) => browserName(x, [a, b, c]))).toEqual(["独立浏览器", "独立浏览器 2", "日语手机"]);
    expect((["project", "session", "task", "incognito"] as const).filter((k) => removable(browser("x", k)))).toEqual(["task", "incognito"]);
  });
  it("says who uses a tab", () => {
    const b = browser("b", "project");
    expect([tabUser(b, tab("1", "a3")), tabMark(b, tab("1", "a3"))]).toEqual(["测试 a3", "a3"]);
    expect(tabMark(b, tab("1", "lead-14", { role_title: "组长" }))).toBe("组长");
    expect(tabMark(b, tab("1", ""))).toBe("你");
    expect(tabUser(browser("s", "session"), tab("1", "dev-1"))).toBe("测试");
  });
  it("tells the state: the browser's own before the tab's", () => {
    const asks = tab("1", "a3", { asking, busy: true } as Partial<BrowserTab>);
    expect(lookOf(browser("b", "project"), asks).label).toBe("等你登录");
    expect(lookOf(browser("b", "project", [], { phase: "idle" }), asks).label).toBe("闲置已关闭");
    expect(lookOf(browser("b", "project"), tab("1", "a3")).label).toBe("空闲");
  });
  it("describes a browser of its own setup, never the proxy's address", () => {
    const b = browser("b", "task", [], { setup: { language: "ja-JP", timezone: "", device: "phone", width: 0, height: 0, proxy: "http://user:secret@h:1" } });
    expect(line(b)).toBe("日本語 · 手机 · 代理");
    expect(sizeOf(b)).toEqual({ w: 390, h: 844 });
  });
  it("shows an answered request in the interface's language, not the stored word", () => expect([helpAnswer("done"), helpAnswer("skipped")]).toEqual(["完成了", "跳过"]));
});

describe("addresses", () => {
  it.each([
    ["example.com/a", "https://example.com/a"],
    [" http://x.example ", "http://x.example/"],
    ["localhost:5173", "http://localhost:5173/"],
    ["studio-1.localhost:3000/x", "http://studio-1.localhost:3000/x"],
    ["localhost.example.com", "https://localhost.example.com/"],
    ["", ""],
    ["a b", ""],
  ])("typed %j opens %j", (text, url) => expect(typedUrl(text)).toBe(url));
  it("reads short, a machine of ours as localhost", () => {
    expect(shortUrl("https://a.example/")).toBe("a.example");
    expect(shortUrl("http://studio-1.localhost:3000/x")).toBe("localhost:3000/x");
    expect(tabTitle(tab("1", "", { url: "about:blank" }))).toBe("新标签页");
  });
});
