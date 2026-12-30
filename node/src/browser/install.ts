import { chmodSync, existsSync, mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { fetchAsset, placeTool, sharedDownload, type ReleaseAsset } from "../util/release-asset.js";

export interface BrowserCliRelease {
  version: string;
  /** Release file per platformKey() with its pinned sha256. */
  assets: Record<string, ReleaseAsset>;
}

/**
 * agent-browser (vercel-labs/agent-browser), the program employees drive the browser with
 * (docs/v2/browser.md §5). The GitHub release's bare binaries: the npm package's postinstall would
 * fetch the same files, and nothing here ever downloads a Chrome. The hashes are the release
 * assets' digests. glibc builds need glibc 2.28; the musl ones are static.
 */
export const AGENT_BROWSER_RELEASE: BrowserCliRelease = {
  version: "0.45.1",
  assets: {
    "linux-x64": { name: "agent-browser-linux-x64", sha256: "02a8212b11c45807eea77cee4dd3cd394f5b7574106d3b7f9d289fc23b934603" },
    "linux-arm64": { name: "agent-browser-linux-arm64", sha256: "dfb777dc8730ed24ddbb9f832265307d3027c302660a04bd6c83f60fc7dc78c3" },
    "linux-musl-x64": { name: "agent-browser-linux-musl-x64", sha256: "34c35e3092926ac095dc36a1772980463a1d10012d2a93699bc253869b013a55" },
    "linux-musl-arm64": { name: "agent-browser-linux-musl-arm64", sha256: "e3557e14509dcdb6cbdc18d8c740a1dd95470e185d54ee555aea28c2164d8c5d" },
    "darwin-x64": { name: "agent-browser-darwin-x64", sha256: "8bedfd15ffc822f171ea835272d2afb0524489ecbf1204ea4d52d8c8dcf17e7b" },
    "darwin-arm64": { name: "agent-browser-darwin-arm64", sha256: "2d066f18d715ef7e89eb5bd4026cd2a266e9532c9e1dcd07fe018bdf87183fc7" },
  },
};

const DOWNLOAD_BASE = "https://github.com/vercel-labs/agent-browser/releases/download";

export interface BrowserCliOptions {
  toolsDir: string;
  release?: BrowserCliRelease;
  baseUrl?: string;
  /** Default: this machine's (platformKey). */
  platform?: string;
  fetchFn?: typeof fetch;
}

/** The daemon's own copy of agent-browser, downloaded on first use; concurrent callers share one download. */
export class BrowserCli {
  readonly version: string;
  readonly bin: string;
  private readonly download = sharedDownload(() => this.fetch());

  constructor(private readonly o: BrowserCliOptions) {
    this.version = this.release.version;
    this.bin = join(o.toolsDir, this.dir, "bin", "agent-browser");
  }

  get installed(): boolean {
    return existsSync(this.bin);
  }

  resolve(): Promise<string> {
    return this.installed ? Promise.resolve(this.bin) : this.download();
  }

  private get release(): BrowserCliRelease {
    return this.o.release ?? AGENT_BROWSER_RELEASE;
  }

  private get dir(): string {
    return `agent-browser-${this.release.version}`;
  }

  private async fetch(): Promise<string> {
    const key = this.o.platform ?? platformKey();
    const asset = this.release.assets[key];
    if (!asset) throw new Error(`no agent-browser release for ${key}`);
    const data = await fetchAsset(this.o.fetchFn ?? fetch, `${this.o.baseUrl ?? DOWNLOAD_BASE}/v${this.version}/${asset.name}`, asset);
    placeTool(this.o.toolsDir, this.dir, (stage) => {
      const out = join(stage, "x");
      const bin = join(out, "bin", "agent-browser");
      mkdirSync(join(out, "bin"), { recursive: true });
      writeFileSync(bin, data);
      chmodSync(bin, 0o755);
      return out;
    });
    return this.bin;
  }
}

/** <platform>-<arch>, with -musl- on Linux without glibc (Alpine). */
export function platformKey(platform: string = process.platform, arch: string = process.arch, glibc = hasGlibc()): string {
  return platform === "linux" && !glibc ? `linux-musl-${arch}` : `${platform}-${arch}`;
}

function hasGlibc(): boolean {
  const report = process.report?.getReport() as { header?: { glibcVersionRuntime?: string } } | undefined;
  return !!report?.header?.glibcVersionRuntime;
}
