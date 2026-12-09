// In-app cards (lib/inAppToasts.ts): auto close, hover pause, at most MAX shown with the rest waiting, one card per
// tag, click-to-open, and which platform notices become cards.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createToastStack, DURATION, MAX, showNotice } from "./inAppToasts";

const card = (tag: string, body = "正文") => ({ tag, title: `项目 · #${tag}`, body, url: `/projects/p1/threads/${tag}` });
const tags = (s: ReturnType<typeof createToastStack>) => s.shown.value.map((t) => t.tag);

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe("toast stack", () => {
  it("closes a card after DURATION", () => {
    const s = createToastStack();
    s.show(card("1"));
    vi.advanceTimersByTime(DURATION - 1);
    expect(tags(s)).toEqual(["1"]);
    vi.advanceTimersByTime(1);
    expect(tags(s)).toEqual([]);
  });

  it("pauses while pointed at and goes on with the time left", () => {
    const s = createToastStack();
    s.show(card("1"));
    vi.advanceTimersByTime(4000);
    s.pause();
    vi.advanceTimersByTime(60_000);
    expect(tags(s)).toEqual(["1"]);
    s.resume();
    vi.advanceTimersByTime(DURATION - 4000 - 1);
    expect(tags(s)).toEqual(["1"]);
    vi.advanceTimersByTime(1);
    expect(tags(s)).toEqual([]);
  });

  it("shows at most MAX, newest first; the rest wait with their time kept and count as hidden", () => {
    const s = createToastStack();
    ["1", "2", "3"].forEach((t) => s.show(card(t)));
    vi.advanceTimersByTime(1000);
    s.show(card("4"));
    s.show(card("5"));
    expect(MAX).toBe(3);
    expect(tags(s)).toEqual(["5", "4", "3"]);
    expect(s.hidden.value).toBe(2);
    // 3 has 5000 left; 2 and 1 wait (5000 left each) until room frees up.
    vi.advanceTimersByTime(5000);
    expect(tags(s)).toEqual(["5", "4", "2"]);
    expect(s.hidden.value).toBe(1);
    vi.advanceTimersByTime(1000);
    expect(tags(s)).toEqual(["2", "1"]);
    vi.advanceTimersByTime(5000);
    expect(tags(s)).toEqual([]);
    expect(s.hidden.value).toBe(0);
  });

  it("merges a card of the same tag: content updated, moved to the top, timer reset, counted", () => {
    const s = createToastStack();
    s.show(card("1", "第一问"));
    s.show(card("2"));
    vi.advanceTimersByTime(5000);
    s.show(card("1", "第二问"));
    expect(tags(s)).toEqual(["1", "2"]);
    expect(s.shown.value[0]).toMatchObject({ body: "第二问", count: 2 });
    vi.advanceTimersByTime(1000);
    expect(tags(s)).toEqual(["1"]);
    vi.advanceTimersByTime(DURATION - 1000);
    expect(tags(s)).toEqual([]);
  });

  it("opens a card: closes it and returns where to go", () => {
    const s = createToastStack();
    s.show(card("7"));
    expect(s.open("7")).toBe("/projects/p1/threads/7");
    expect(tags(s)).toEqual([]);
    expect(s.open("7")).toBeUndefined();
  });

  it("closes a card at once", () => {
    const s = createToastStack();
    s.show(card("1"));
    s.close("1");
    expect(tags(s)).toEqual([]);
    vi.advanceTimersByTime(DURATION);
    expect(tags(s)).toEqual([]);
  });
});

describe("platform notices", () => {
  it("drops questions and approvals (the notification frames carry them), shows the rest as cards", () => {
    const s = createToastStack();
    showNotice(s, { kind: "question", text: "lead-39：阶段 1 的 PR #13 已开到 develop……".repeat(5) });
    showNotice(s, { kind: "approval", text: "要不要执行 rm -rf？" });
    showNotice(s, undefined);
    expect(tags(s)).toEqual([]);
    showNotice(s, { kind: "node_takeover", text: "节点 n1 的令牌 10 分钟内被两个守护进程使用了 2 次" });
    expect(s.shown.value[0]).toMatchObject({ tag: "notice:node_takeover", title: "节点安全提醒", url: "/settings/nodes", tone: "bad" });
    showNotice(s, { text: "（平台）维护通知" });
    expect(s.shown.value[0]).toMatchObject({ title: "平台", body: "（平台）维护通知", url: "", tone: "info" });
  });
});
