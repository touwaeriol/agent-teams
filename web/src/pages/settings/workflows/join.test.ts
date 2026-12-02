import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import type { FlowEdge, FlowStep } from "@/api/views";
import { groupName, joinScenarios, type Join } from "./join";

// The server's shared cases (workflows.TestJoinScenarios / TestGroupName read the same file).
const cases = JSON.parse(readFileSync(resolve(__dirname, "../../../../../server/internal/workflows/testdata/join_scenarios.json"), "utf8")) as {
  joins: { name: string; flow: { steps: FlowStep[]; edges: FlowEdge[] }; joins: Join[] | null }[];
  group_names: { id: string; group: string }[];
};

describe("joinScenarios (shared with the server)", () => {
  it.each(cases.joins.map((c) => [c.name, c] as const))("%s", (_, c) => {
    expect(JSON.parse(JSON.stringify(joinScenarios(c.flow)))).toEqual(c.joins ?? []);
  });

  it("names Multi groups like the server", () => {
    for (const c of cases.group_names) expect(groupName(c.id)).toBe(c.group);
  });
});
