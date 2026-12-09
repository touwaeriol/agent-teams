import { describe, expect, it } from "vitest";
import type { RoleView } from "@/api/views";
import { fromPreset, isReadOnly, newRole, roleProblems, tierScope } from "@/lib/roles";

// The reviewer and helper presets (roles.Presets) are sub-agent definitions launched on demand.
describe("reviewer and helper presets", () => {
  const base = (): RoleView[] => [
    { ...newRole([], "#111"), id: "r0", tier: "coordinator", role: "coordinator", sort: 0 },
    { ...newRole([], "#222"), id: "r1", tier: "lead", role: "lead", sort: 1 },
  ];
  // As GET /api/roles/presets returns them (mock/fixtures.mjs rolePresets).
  const presets: Partial<RoleView>[] = [
    { role: "reviewer", title: "审查员", read_only: false }, // writable since #153
    { role: "auditor", title: "审计", read_only: true },
    { role: "helper", title: "助手", read_only: false },
  ];
  const preset = (key: string): RoleView => ({ ...newRole([], "#333"), ...presets.find((r) => r.role === key)! });

  it("keeps read_only when added and shows 按需启动", () => {
    const reviewer = fromPreset(base(), preset("reviewer"));
    expect(isReadOnly(reviewer)).toBe(false);
    expect(isReadOnly(fromPreset(base(), preset("auditor")))).toBe(true);
    expect(tierScope(reviewer)).toBe("按需启动");
    const helper = fromPreset(base(), preset("helper"));
    expect(isReadOnly(helper)).toBe(false);
    expect(tierScope(helper)).toBe("按需启动");
    expect(roleProblems([...base(), reviewer, { ...helper, sort: 3 }])).toEqual([]);
  });

  it("a second reviewer preset gets its own key", () => {
    const list = [...base(), fromPreset(base(), preset("reviewer"))];
    expect(fromPreset(list, preset("reviewer")).role).toBe("reviewer-2");
  });
});
