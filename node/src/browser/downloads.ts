import { constants } from "node:fs";
import { open, rm, type FileHandle } from "node:fs/promises";
import { extname, join } from "node:path";
import { limitConcurrency } from "../util/async.js";
import { openedPath, sameFile } from "../util/opened.js";

const MAX_SAME_NAME = 1000;
const AT_ONCE = 2;
/** What one session may download in all; a page can start downloads by itself. */
export const MAX_DOWNLOADS = 2 * 1024 * 1024 * 1024;

/** A session's downloads: how many run at a time and how much disk they may take, across its runs. */
export class DownloadAllowance {
  readonly slot = limitConcurrency(AT_ONCE);
  private used = 0;

  constructor(private readonly max = MAX_DOWNLOADS) {}

  check(): void {
    if (this.used >= this.max) throw this.over();
  }

  /** Counts the bytes passing through; those of a file that fails are given back. */
  async *meter(src: AsyncIterable<Buffer>): AsyncGenerator<Buffer> {
    let mine = 0;
    let complete = false;
    try {
      for await (const chunk of src) {
        mine += chunk.length;
        this.used += chunk.length;
        if (this.used > this.max) throw this.over();
        yield chunk;
      }
      complete = true;
    } finally {
      if (!complete) this.used -= mine;
    }
  }

  private over(): Error {
    return new Error(`this session reached its limit of ${(this.max / 1024 ** 3).toFixed(1)} GB of browser downloads; fetch the file with curl instead`);
  }
}

/**
 * The download directory, held open: the session can swap it for a link at any time, and the daemon
 * must not write through that link to where the session's sandbox may not. Linux creates files
 * through the descriptor; elsewhere each new file is checked before anything is written to it.
 */
export class DownloadDir {
  private constructor(private readonly path: string, private readonly fh: FileHandle) {}

  static async open(path: string): Promise<DownloadDir> {
    const fh = await open(path, constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW);
    if ((await openedPath(fh, path)) === path) return new DownloadDir(path, fh);
    await fh.close();
    throw swapped(path);
  }

  close(): Promise<void> {
    return this.fh.close();
  }

  /** Creates name, name-1, name-2…: an earlier download is never overwritten. */
  async createUnique(name: string): Promise<{ name: string; fh: FileHandle }> {
    const ext = extname(name);
    const stem = name.slice(0, name.length - ext.length);
    for (let i = 0; i < MAX_SAME_NAME; i++) {
      const tried = i ? `${stem}-${i}${ext}` : name;
      const fh = await this.create(tried);
      if (fh) return { name: tried, fh };
    }
    throw new Error(`too many downloads named ${name}`);
  }

  /** Creates a new, empty file; null when something is there already. */
  async create(name: string): Promise<FileHandle | null> {
    const fh = await open(this.at(name), constants.O_WRONLY | constants.O_CREAT | constants.O_EXCL | constants.O_NOFOLLOW, 0o644).catch((err: NodeJS.ErrnoException) => {
      if (err.code === "EEXIST") return null;
      throw err;
    });
    if (!fh || (await openedPath(fh, this.at(name))) === join(this.path, name)) return fh;
    await this.discard(name, fh);
    throw swapped(this.path);
  }

  /** Removes a file create() made, and only that one, and closes it. */
  async discard(name: string, fh: FileHandle): Promise<void> {
    if (await sameFile(fh, this.at(name))) await rm(this.at(name), { force: true });
    await fh.close();
  }

  private at(name: string): string {
    return process.platform === "linux" ? `/proc/self/fd/${this.fh.fd}/${name}` : join(this.path, name);
  }
}

const swapped = (path: string) => new Error(`${path} changed while the file was being saved`);
