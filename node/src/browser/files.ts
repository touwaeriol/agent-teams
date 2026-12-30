import { constants } from "node:fs";
import { lstat, open, realpath, rm, type FileHandle } from "node:fs/promises";
import { basename, extname, join, resolve } from "node:path";
import { Readable } from "node:stream";
import { pipeline } from "node:stream/promises";
import { sanitizeName } from "../sessions/attachments.js";
import { ensureDir, writeNew } from "../toolhost/download.js";
import type { BrowserApi } from "./api.js";

/** One file, either way (server browsers.MaxFile). */
export const MAX_FILE = 200 * 1024 * 1024;
/** Where the page's downloads land, in the session's working directory; git-ignored by its own .gitignore. */
export const BROWSER_DOWNLOAD_DIR = ".browser-downloads";
const GITIGNORE = "# Files downloaded in the browser; never committed.\n*\n";
const GUID = /^[A-Za-z0-9-]{1,100}$/;
const MAX_SAME_NAME = 1000;

export interface BrowserFilesOptions {
  api: BrowserApi;
  /** The session's working directory. */
  cwd: string;
  /** Why the session may not read this path (secrets, read-only roots); null when it may. */
  denyRead: (path: string) => string | null;
}

/** Moves files between the session's node and its browser: what an upload names, what a page downloads. */
export class BrowserFiles {
  private readonly names = new Map<string, string>();
  private readonly fetched = new Map<string, Promise<string>>();

  constructor(private readonly o: BrowserFilesOptions) {}

  /** Copies a file of the node into the browser's container; returns its path there. */
  async send(path: string): Promise<string> {
    const fh = await this.openReadable(resolve(this.o.cwd, path));
    try {
      return await this.o.api.upload(basename(path), () => Readable.from(limit(path)(fh.createReadStream({ start: 0, autoClose: false }))));
    } finally {
      await fh.close();
    }
  }

  /** Opens a regular file the employee may read, checked by its given and its real path. */
  private async openReadable(path: string): Promise<FileHandle> {
    const real = await realpath(path).catch(() => {
      throw new Error(`no such file: ${path}`);
    });
    const denied = this.o.denyRead(path) ?? this.o.denyRead(real);
    if (denied) throw new Error(`${path}: ${denied}`);
    // Never follow a link swapped in after the check, nor wait for a FIFO's writer.
    const fh = await open(real, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK).catch((err: NodeJS.ErrnoException) => {
      throw new Error(`${path}: cannot read (${err.code})`);
    });
    const st = await fh.stat();
    const why = !st.isFile() ? "not a regular file" : st.size > MAX_FILE ? tooLarge : null;
    if (!why) return fh;
    await fh.close();
    throw new Error(`${path}: ${why}`);
  }

  /** The name the page gave a download (downloadWillBegin). */
  name(guid: string, suggested: string): void {
    this.names.set(guid, suggested);
  }

  /** Fetches a finished download into the working directory, once however many events report it; returns its path. */
  receive(guid: string): Promise<string> {
    const known = this.fetched.get(guid);
    if (known) return known;
    const p = this.save(guid);
    this.fetched.set(guid, p);
    p.catch(() => this.fetched.delete(guid));
    return p;
  }

  private async save(guid: string): Promise<string> {
    if (!GUID.test(guid)) throw new Error("bad download id");
    const dir = await ensureDir(join(await realpath(this.o.cwd), BROWSER_DOWNLOAD_DIR));
    if (!(await lstat(join(dir, ".gitignore")).catch(() => null))) await writeNew(join(dir, ".gitignore"), Buffer.from(GITIGNORE), true);
    const res = await this.o.api.download(guid);
    const { path, fh } = await createUnique(dir, sanitizeName(this.names.get(guid) ?? "download"));
    try {
      await pipeline(res, limit(path), fh.createWriteStream());
      return path;
    } catch (err) {
      await rm(path, { force: true });
      throw err;
    }
  }
}

const tooLarge = `larger than ${MAX_FILE / 1048576} MB`;

/** Passes bytes on and fails once more than MAX_FILE went through (the file grew, or the sender did not say its size). */
function limit(what: string): (src: AsyncIterable<Buffer>) => AsyncGenerator<Buffer> {
  return async function* (src) {
    let left = MAX_FILE;
    for await (const chunk of src) {
      left -= chunk.length;
      if (left < 0) throw new Error(`${what}: ${tooLarge}`);
      yield chunk;
    }
  };
}

/** Creates name, name-1, name-2… : an earlier download is never overwritten and no link at the name is followed. */
async function createUnique(dir: string, name: string): Promise<{ path: string; fh: FileHandle }> {
  const ext = extname(name);
  const stem = name.slice(0, name.length - ext.length);
  for (let i = 0; i < MAX_SAME_NAME; i++) {
    const path = join(dir, i ? `${stem}-${i}${ext}` : name);
    const fh = await open(path, constants.O_WRONLY | constants.O_CREAT | constants.O_EXCL | constants.O_NOFOLLOW, 0o644).catch((err: NodeJS.ErrnoException) => {
      if (err.code === "EEXIST") return null;
      throw err;
    });
    if (fh) return { path, fh };
  }
  throw new Error(`too many downloads named ${name}`);
}
