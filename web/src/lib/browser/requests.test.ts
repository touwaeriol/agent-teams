import { describe, expect, it } from "vitest";
import type { WaitingItem } from "@/api/views";
import { addressOf, CLOSED, closed, helpRequests, leftOpen, opened, putAway, raised, readAddress, settled, type HelpRequest } from "./requests";

const item = (id: string, at: string, own: Partial<WaitingItem> = {}): WaitingItem => ({
  id: `q:${id}`, kind: "question", project_id: "p1", project_name: "P", thread_no: 14, thread_title: "落地页", conversation_id: "t14", question_id: id, title: "请登录", detail: "", url: "", at, asker: "a3",
  browser: { browser_id: "br", target_id: `T-${id}`, what: "login" }, ...own,
});
const [one, two] = helpRequests([item("q2", "2026-12-30T02:00:00Z"), item("q1", "2026-12-30T01:00:00Z")]) as [HelpRequest, HelpRequest];
const mine = { cid: "t12", pid: "p1", key: "T9" };

describe("requests for help", () => {
  it("are the waiting items that name a tab, oldest first", () => {
    expect([one.id, two.id]).toEqual(["q1", "q2"]);
    expect(one).toEqual({ id: "q1", cid: "t14", pid: "p1", browser: "br", tab: "T-q1", what: "login", asker: "a3", reason: "请登录", threadNo: 14, title: "落地页" });
    expect(helpRequests([item("q3", "x", { browser: undefined }), item("q4", "x", { question_id: null })])).toEqual([]);
    expect(helpRequests(undefined)).toEqual([]);
  });

  it("bring the window up at their tab, small, and it goes when they are done", () => {
    const v = raised(CLOSED, one);
    expect(v).toMatchObject({ on: true, cid: "t14", key: "T-q1", shape: "small", ask: { id: "q1", tab: "T-q1" }, turn: 1 });
    expect(settled(v)).toMatchObject({ on: false, ask: null });
    expect(raised(CLOSED, undefined)).toBe(CLOSED);
  });

  it("come one at a time: the next one after the first is done", () => {
    const v = raised(CLOSED, one);
    expect(raised(v, two)).toBe(v);
    expect(raised(settled(v), two)).toMatchObject({ on: true, key: "T-q2", turn: 2 });
  });

  it("never take the picture the user opened away", () => {
    for (const shape of ["small", "large"] as const) {
      const v = opened(CLOSED, mine, shape);
      expect(raised(v, one)).toBe(v);
    }
  });

  it("replace the icon and give it back", () => {
    const v = raised(putAway(opened(CLOSED, mine)), one);
    expect(v).toMatchObject({ shape: "small", key: "T-q1", before: mine });
    expect(settled(v)).toMatchObject({ on: true, shape: "icon", ...mine, ask: null, before: null });
  });

  it("keep the window theirs when the user goes to the same tab from the card, not when they open another", () => {
    const v = raised(CLOSED, one);
    expect(opened(v, { cid: "t14", pid: "p1", key: "T-q1" }, "large")).toMatchObject({ shape: "large", ask: { id: "q1" } });
    expect(opened(v, mine)).toMatchObject({ ...mine, ask: null });
  });
});

describe("what comes back after a reload", () => {
  it("is what the user left open, not what a request brought up", () => {
    expect(leftOpen(CLOSED)).toBeNull();
    expect(leftOpen(opened(CLOSED, mine, "large"))).toEqual({ pid: "p1", open: { cid: "t12", key: "T9", shape: "large" } });
    expect(leftOpen(raised(CLOSED, one))).toBeNull();
    expect(leftOpen(raised(putAway(opened(CLOSED, mine)), one))).toEqual({ pid: "p1", open: { cid: "t12", key: "T9", shape: "icon" } });
    expect(leftOpen(closed(opened(CLOSED, mine)))).toBeNull();
  });
});

it("puts a picture that takes the screen in the address", () => {
  expect(readAddress(addressOf({ pid: "p1", cid: "t14", key: "T~1" }))).toEqual({ pid: "p1", cid: "t14", key: "T~1" });
  expect(readAddress(addressOf({ pid: "p1", cid: "t14", key: "" }))).toEqual({ pid: "p1", cid: "t14", key: "" });
  for (const bad of [undefined, "", "x", "~x", "p1~t1", "~t1~x", "../p~t1~x", ["a~b~c"]]) expect(readAddress(bad)).toBeNull();
});
