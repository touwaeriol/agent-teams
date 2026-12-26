import { describe, expect, it } from "vitest";
import { paneOf } from "./layout";
import { isTabRoot, navModeOf, parentOf, tabOf } from "./navigation";

describe("tabOf", () => {
  it.each([
    ["/projects", "projects"],
    ["/projects/p1/threads/3", "projects"],
    ["/sessions/s1", "projects"],
    ["/sessions/new", "projects"],
    ["/inbox", "inbox"],
    ["/me", "me"],
    ["/settings/appearance", "me"],
    ["/admin/users", "me"],
    ["/meetings", "projects"],
  ])("%s → %s", (path, tab) => expect(tabOf(path)).toBe(tab));
});

describe("parentOf", () => {
  it.each([
    ["/projects", null],
    ["/inbox", null],
    ["/me", null],
    ["/", null],
    ["/login", null],
    ["/projects/new", "/projects"],
    ["/projects/p1", "/projects"],
    ["/projects/p1/", "/projects"],
    ["/projects/p1/threads/12", "/projects/p1/overview"],
    ["/projects/p1/threads/12/tasks", "/projects/p1/overview"],
    ["/projects/p1/threads/12/full", "/projects/p1/overview"],
    ["/projects/p1/overview", "/projects"],
    ["/projects/p1/observer", "/projects/p1/overview"],
    ["/projects/p1/settings/members", "/projects/p1/overview"],
    ["/projects/p1/deliverables", "/projects/p1/overview"],
    ["/projects/p1/deliverables/d9", "/projects/p1/deliverables"],
    ["/sessions/new", "/projects"],
    ["/sessions/s1", "/projects"],
    ["/settings/team", "/me"],
    ["/admin/users", "/me"],
  ])("%s → %s", (path, parent) => expect(parentOf(path)).toBe(parent));

  it("tab roots have no parent", () => {
    for (const p of ["/projects", "/inbox", "/me"]) expect(isTabRoot(p) && parentOf(p) === null).toBe(true);
    expect(isTabRoot("/projects/p1")).toBe(false);
  });
});

describe("navModeOf (design §3 matrix)", () => {
  const seg = (x: number, y: number, width: number, height: number) => ({ x, y, width, height });
  it.each([
    ["iPhone portrait", { width: 393, height: 852 }, "ios", { bar: "tabs", list: false }],
    ["Pixel portrait", { width: 412, height: 915 }, "android", { bar: "tabs", list: false }],
    ["iPhone landscape (short): short tab bar", { width: 852, height: 393 }, "ios", { bar: "tabs", list: false }],
    ["Android phone landscape (short): rail", { width: 915, height: 412 }, "android", { bar: "rail", list: false }],
    ["low desktop window keeps the width rules", { width: 900, height: 420 }, "desktop", { bar: "rail", list: true }],
    ["phone landscape below 700, iOS", { width: 667, height: 375 }, "ios", { bar: "tabs", list: false }],
    ["phone landscape below 700, Android: rail", { width: 640, height: 360 }, "android", { bar: "rail", list: false }],
    ["fold outer screen", { width: 344, height: 882 }, "android", { bar: "tabs", list: false }],
    ["iPad portrait", { width: 820, height: 1180 }, "ios", { bar: "rail", list: true }],
    ["iPad landscape: desktop", { width: 1180, height: 820 }, "ios", { bar: "none", list: true }],
    ["desktop", { width: 1440, height: 900 }, "desktop", { bar: "none", list: true }],
    ["across a hinge (side by side)", { width: 1114, height: 720, segments: [seg(0, 0, 540, 720), seg(574, 0, 540, 720)] }, "android", { bar: "tabs", list: true }],
    ["across a hinge on iOS-like hosts too (no width rule)", { width: 860, height: 800, segments: [seg(0, 0, 420, 800), seg(440, 0, 420, 800)] }, "ios", { bar: "tabs", list: true }],
    ["table-top posture (stacked)", { width: 841, height: 701, segments: [seg(0, 0, 841, 340), seg(0, 361, 841, 340)] }, "android", { bar: "tabs", list: true }],
  ] as const)("%s", (_name, viewport, platform, mode) => {
    expect(navModeOf(paneOf(viewport), platform)).toEqual(mode);
  });
});
