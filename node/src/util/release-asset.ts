import { createHash } from "node:crypto";
import { existsSync, mkdirSync, mkdtempSync, renameSync, rmSync } from "node:fs";
import { join } from "node:path";

/** Programs the daemon downloads on demand into <data>/tools/<name>-<version>/ (gh, agent-browser). */
export interface ReleaseAsset {
  name: string;
  sha256: string;
}

/** GETs a release file and checks it against its pinned sha256. */
export async function fetchAsset(get: typeof fetch, url: string, asset: ReleaseAsset): Promise<Buffer> {
  const data = await fetchBytes(get, url);
  if (createHash("sha256").update(data).digest("hex") !== asset.sha256) throw new Error(`${asset.name}: sha256 mismatch`);
  return data;
}

export async function fetchBytes(get: typeof fetch, url: string): Promise<Buffer> {
  const r = await get(url, { redirect: "follow", signal: AbortSignal.timeout(10 * 60_000) });
  if (!r.ok) throw new Error(`GET ${url}: ${r.status}`);
  return Buffer.from(await r.arrayBuffer());
}

/**
 * Puts a program in place in one rename: build() fills a private stage directory and returns the
 * directory that becomes <toolsDir>/<dir>. One already there (another daemon was faster) is kept.
 */
export function placeTool(toolsDir: string, dir: string, build: (stage: string) => string): string {
  mkdirSync(toolsDir, { recursive: true, mode: 0o755 });
  const stage = mkdtempSync(join(toolsDir, ".stage-"));
  try {
    const built = build(stage);
    const dest = join(toolsDir, dir);
    if (!existsSync(dest)) renameSync(built, dest);
    return dest;
  } finally {
    rmSync(stage, { recursive: true, force: true });
  }
}

/** Runs a download once for every caller that asks while it is under way; a failed one is tried again by the next. */
export function sharedDownload(run: () => Promise<string>): () => Promise<string> {
  let pending: Promise<string> | null = null;
  return () => (pending ??= run().finally(() => (pending = null)));
}
