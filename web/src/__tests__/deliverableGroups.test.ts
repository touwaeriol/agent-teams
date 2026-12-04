import { describe, expect, it } from "vitest";
import { GROUP_PREVIEW, groupByKind, previewOf } from "@/lib/deliverableGroups";

const d = (id: string, kind: string) => ({ id, kind });

describe("groupByKind", () => {
  it("groups by kind in the known kinds' order, unknown kinds last, items in order", () => {
    const groups = groupByKind([d("1", "doc"), d("2", "weird"), d("3", "design"), d("4", "doc"), d("5", "dashboard")]);
    expect(groups.map((g) => g.kind)).toEqual(["design", "doc", "dashboard", "weird"]);
    expect(groups[1].items.map((x) => x.id)).toEqual(["1", "4"]);
  });
  it("is empty for no items", () => expect(groupByKind([])).toEqual([]));
});

describe("previewOf", () => {
  const items = Array.from({ length: 8 }, (_, i) => i);
  it("shows the first five and counts the rest", () => expect(previewOf(items, false)).toEqual({ shown: [0, 1, 2, 3, 4], hidden: 3 }));
  it("shows everything when expanded or short", () => {
    expect(previewOf(items, true)).toEqual({ shown: items, hidden: 0 });
    expect(previewOf(items.slice(0, GROUP_PREVIEW), false).hidden).toBe(0);
  });
});
