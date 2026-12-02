import { lstatSync, readdirSync, readlinkSync, renameSync, symlinkSync, unlinkSync } from "node:fs";
import { dirname, join } from "node:path";
import { LINK_NAMES } from "../fs/session.js";

/** The working-notes directory members keep (jobs.ts NOTES_DIR without the slash). */
const NOTES = ".agent-notes";

/**
 * A single-repository employee directory is itself the worktree, but the platform may have put its
 * own entries there before the repository could be checked out (the shared-folder links, working
 * notes; e.g. the session opened while the repository had no GitHub connection). Moves exactly
 * those aside so `git worktree add` gets an empty directory, and returns the function that puts
 * them back; null when anything else is in the directory (the employee's files are never moved).
 */
export function setAsidePlatformEntries(cwd: string): (() => void) | null {
  const links: [string, string][] = [];
  let notes = false;
  for (const name of readdirSync(cwd)) {
    const at = join(cwd, name);
    const st = lstatSync(at);
    if (LINK_NAMES.includes(name) && st.isSymbolicLink()) links.push([name, readlinkSync(at)]);
    else if (name === NOTES && st.isDirectory()) notes = true;
    else return null;
  }
  const parked = join(dirname(cwd), `.${NOTES}.${process.pid}.${Date.now()}`);
  for (const [name] of links) unlinkSync(join(cwd, name));
  if (notes) renameSync(join(cwd, NOTES), parked);
  return () => {
    for (const [name, target] of links) symlinkSync(target, join(cwd, name), "dir");
    if (notes) renameSync(parked, join(cwd, NOTES));
  };
}
