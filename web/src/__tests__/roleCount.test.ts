// The per-role headcount limit (platform max_role_count, GET /api/roles max_count): 0 = no limit.
import { describe, expect, it } from "vitest";
import { countOutOfRange, DEFAULT_MAX_COUNT, newRole, roleProblems } from "@/lib/roles";
import type { RoleView } from "@/api/views";

const base = newRole([], "#000");
const coord = { ...base, tier: "coordinator" as const, role: "leader", title: "" };
const lead = { ...base, tier: "lead" as const, role: "lead", title: "" };
const dev = (count: number): RoleView => ({ ...base, role: "dev", title: "开发", count });

describe("role headcount limit", () => {
  it("defaults to 8", () => {
    expect(DEFAULT_MAX_COUNT).toBe(8);
    expect(roleProblems([coord, lead, dev(8)])).toEqual([]);
    expect(roleProblems([coord, lead, dev(9)])).toContain("开发 的数量要在 1–8 之间");
  });

  it("follows the platform limit", () => {
    expect(roleProblems([coord, lead, dev(10)], 12)).toEqual([]);
    expect(roleProblems([coord, lead, dev(13)], 12)).toContain("开发 的数量要在 1–12 之间");
  });

  it("has no upper bound at 0 but still needs one member", () => {
    expect(roleProblems([coord, lead, dev(50)], 0)).toEqual([]);
    expect(roleProblems([coord, lead, dev(0)], 0)).toContain("开发 的数量至少为 1");
    expect(countOutOfRange(0, 0)).toBe(true);
    expect(countOutOfRange(500, 0)).toBe(false);
  });
});
