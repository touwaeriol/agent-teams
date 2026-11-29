// The shapes the settings page and the site see about client updates. Pure: updateState.test.ts.

/** Sent to the site when an update has downloaded and installs on restart. */
export interface UpdateEvent {
  state: "ready";
  version: string;
}

export type CheckResult =
  | { state: "latest"; version: string }
  | { state: "available"; version: string; downloading?: boolean; downloaded?: boolean; url?: string }
  | { state: "error"; message: string };

/** What a manual check found: up to date, downloading (builds that install), or a link to the release. */
export function checkResult(current: string, latest: string | null, installs: boolean, releasesUrl: string): CheckResult {
  if (!latest || latest === current) return { state: "latest", version: current };
  return installs ? { state: "available", version: latest, downloading: true } : { state: "available", version: latest, url: releasesUrl };
}
