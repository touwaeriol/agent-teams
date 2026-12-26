import { describe, expect, it } from "vitest";
import { coordinatorTitle, ownName, personName } from "@/lib/people";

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
});
