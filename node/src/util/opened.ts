import type { FileHandle } from "node:fs/promises";
import { lstat, readlink, realpath } from "node:fs/promises";

/**
 * Where an open file really is, whatever was swapped on its path since it was checked: Linux names
 * it by its descriptor; elsewhere the path is resolved again and must still lead to the same file
 * (null when it does not).
 */
export async function openedPath(fh: FileHandle, path: string): Promise<string | null> {
  if (process.platform === "linux") return readlink(`/proc/self/fd/${fh.fd}`);
  const real = await realpath(path).catch(() => null);
  return real && (await sameFile(fh, real)) ? real : null;
}

/** True when path (not followed if it is a link) is the file fh has open. */
export async function sameFile(fh: FileHandle, path: string): Promise<boolean> {
  const [a, b] = await Promise.all([fh.stat(), lstat(path).catch(() => null)]);
  return b !== null && a.dev === b.dev && a.ino === b.ino;
}
