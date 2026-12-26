import { describe, expect, it } from "vitest";
import { coordinatorTitle, isLeadHandle, ownName, personAction, personName, speakerLabel } from "@/lib/people";

describe("personName", () => {
  it("calls a coordinator without a name of its own 统筹", () => {
    for (const name of ["leader", "coordinator", "", undefined, null]) {
      expect(personName(name)).toBe("统筹");
      expect(ownName(name)).toBe("");
    }
  });
  it("keeps the user's name for it and the other people's names", () => {
    for (const name of ["小统", "lead-1", "dev-2", "a7"]) expect(personName(name)).toBe(name);
  });
  it("puts the title before the name, once", () => {
    expect(coordinatorTitle("leader")).toBe("项目统筹");
    expect(coordinatorTitle("小统")).toBe("项目统筹 · 小统");
  });
  it("formats card speaker labels and Chinese action spacing consistently", () => {
    expect(isLeadHandle("lead")).toBe(true);
    expect(isLeadHandle("lead-13")).toBe(true);
    expect(isLeadHandle("leader")).toBe(false);
    expect(speakerLabel("coordinator")).toBe("统筹");
    expect(speakerLabel("lead-13")).toBe("组长");
    expect(speakerLabel("a2")).toBe("a2");
    expect(personAction(speakerLabel("coordinator"), "提问")).toBe("统筹提问");
    expect(personAction(speakerLabel("lead-13"), "提问")).toBe("组长提问");
    expect(personAction(speakerLabel("a2"), "请求权限")).toBe("a2 请求权限");
  });
});
