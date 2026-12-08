import { describe, expect, it } from "vitest";
import { edition, namesHostedService } from "@/lib/edition";

describe("edition", () => {
  it("is global unless the shell's build info says cn", () => {
    expect(edition(undefined)).toBe("global");
    expect(edition({})).toBe("global");
    expect(edition({ AgentTeamsBuild: { edition: "global" } })).toBe("global");
    expect(edition({ AgentTeamsBuild: { edition: "other" } })).toBe("global");
    expect(edition({ AgentTeamsBuild: { edition: "cn" } })).toBe("cn");
  });
  it("lets only the global edition name the hosted service", () => {
    expect(namesHostedService("global")).toBe(true);
    expect(namesHostedService("cn")).toBe(false);
  });
});
