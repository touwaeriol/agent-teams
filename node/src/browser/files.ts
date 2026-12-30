import { constants } from "node:fs";
import { open, realpath, type FileHandle } from "node:fs/promises";
import { basename, join, resolve } from "node:path";
import { Readable } from "node:stream";
import { sanitizeName } from "../sessions/attachments.js";
import { ensureDir } from "../toolhost/download.js";
import { openedPath } from "../util/opened.js";
import type { BrowserApi } from "./api.js";
import { DownloadDir, type DownloadAllowance } from "./downloads.js";

/** One file, either way (server browsers.MaxFile). */
export const MAX_FILE = 200 * 1024 * 1024;
/** Where the page's downloads land, in the session's working directory; git-ignored by its own .gitignore. */
export const BROWSER_DOWNLOAD_DIR = ".browser-downloads";
const GITIGNORE = "# Files downloaded in the browser; never committed.\n*\n";
const GUID = /^[A-Za-z0-9-]{1,100}$/;

export interface BrowserFilesOptions {
  api: BrowserApi;
  /** The session's working directory. */
  cwd: string;
  /** Why the session may not read this path (secrets, read-only roots); null when it may. */
  denyRead: (path: string) => string | null;
  allowance: DownloadAllowance;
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

  /** Opens a regular file the employee may read, checked by its given and its real path, and again once it is open. */
  private async openReadable(path: string): Promise<FileHandle> {
    const real = await realpath(path).catch(() => {
      throw new Error(`no such file: ${path}`);
    });
    const denied = this.o.denyRead(path) ?? this.o.denyRead(real);
    if (denied) throw new Error(`${path}: ${denied}`);
    // O_NONBLOCK: never wait for a FIFO's writer.
    const fh = await open(real, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK).catch((err: NodeJS.ErrnoException) => {
      throw new Error(`${path}: cannot read (${err.code})`);
    });
    const why = await this.unfit(fh, real);
    if (!why) return fh;
    await fh.close();
    throw new Error(`${path}: ${why}`);
  }

  /** Why an open file is not sent. Its place is checked again: a directory on the way may have become a link since. */
  private async unfit(fh: FileHandle, path: string): Promise<string | null> {
    const actual = await openedPath(fh, path);
    if (!actual) return "changed while it was being opened";
    const st = await fh.stat();
    return this.o.denyRead(actual) ?? (!st.isFile() ? "not a regular file" : st.size > MAX_FILE ? tooLarge : null);
  }

  /** The name the page gave a download (downloadWillBegin). */
  name(guid: string, suggested: string): void {
    this.names.set(guid, suggested);
  }

  nameOf(guid: string): string {
    return this.names.get(guid) || "download";
  }

  /** Fetches a finished download into the working directory, once however many events report it; returns its path. */
  receive(guid: string): Promise<string> {
    const known = this.fetched.get(guid);
    if (known) return known;
    const p = this.o.allowance.slot(() => this.save(guid));
    this.fetched.set(guid, p);
    p.catch(() => this.fetched.delete(guid));
    return p;
  }

  private async save(guid: string): Promise<string> {
    if (!GUID.test(guid)) throw new Error("bad download id");
    this.o.allowance.check();
    const path = await ensureDir(join(await realpath(this.o.cwd), BROWSER_DOWNLOAD_DIR));
    const dir = await DownloadDir.open(path);
    try {
      const ignore = await dir.create(".gitignore");
      if (ignore) await ignore.writeFile(GITIGNORE).finally(() => ignore.close());
      return join(path, await this.fetchInto(dir, guid));
    } finally {
      await dir.close();
    }
  }

  private async fetchInto(dir: DownloadDir, guid: string): Promise<string> {
    const { allowance, api } = this.o;
    const res = await api.download(guid);
    const { name, fh } = await dir.createUnique(sanitizeName(this.nameOf(guid)));
    try {
      await fh.writeFile(allowance.meter(limit(name)(res)));
    } catch (err) {
      await dir.discard(name, fh);
      throw err;
    }
    await fh.close();
    return name;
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
