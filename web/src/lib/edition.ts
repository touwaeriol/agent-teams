// The app edition the mobile shell was built as (mobile/editions.json → www/build-info.js sets
// window.AgentTeamsBuild.edition), so one web/dist serves every edition. The site, the desktop client
// and the global app are "global"; the China edition ("cn") connects to self-hosted servers only and
// never names or links our hosted service.
export type Edition = "global" | "cn";

interface BuildWindow {
  AgentTeamsBuild?: { edition?: unknown };
}

/** This window's edition: "cn" only when the shell says so. */
export function edition(win: BuildWindow | undefined = globalThis as BuildWindow): Edition {
  return win?.AgentTeamsBuild?.edition === "cn" ? "cn" : "global";
}

/** Whether this build may point at our hosted service (its privacy policy, its server). */
export const namesHostedService = (e: Edition = edition()): boolean => e === "global";
