// Native skill directories of Codex and Antigravity (#96): the role's skills (session.open.skills)
// as SKILL.md bundles where each runtime discovers them, instead of text in the instructions.
// Claude keeps its local plugin (sessions/skills.ts).
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, rmdirSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import type { SessionOpen, SkillBundle } from "../protocol.js";
import { resolveInRoot } from "../util/paths.js";
import { materializeSkills, writeSkill, type MaterializedSkills } from "../sessions/skills.js";

/** Lists the skill directories the daemon put into a Codex skills directory: only these are ever removed. */
export const MANAGED_FILE = ".agent-teams-managed.json";

/** <cwd>/.agents/skills: where Codex discovers skills from the session's working directory. */
export function codexSkillsDir(absCwd: string): string {
  return join(absCwd, ".agents", "skills");
}

/**
 * Brings a Codex skills directory to exactly `skills`: the daemon's directories from the last
 * open (MANAGED_FILE) are rewritten or removed; directories it did not write are the user's and
 * stay untouched (a skill of the same name is then left out and returned).
 */
export function syncManagedSkills(dir: string, skills: readonly SkillBundle[]): { skipped: string[] } {
  const before = readManaged(dir);
  for (const name of before) rmSync(join(dir, name), { recursive: true, force: true });
  const skipped = skills.filter((s) => existsSync(join(dir, s.name))).map((s) => s.name);
  const write = skills.filter((s) => !skipped.includes(s.name));
  if (!write.length) {
    if (before.length) removeEmpty(dir);
    return { skipped };
  }
  // The manifest goes first: a write failing halfway still leaves its directories the daemon's to remove.
  mkdirSync(dir, { recursive: true });
  writeFileSync(join(dir, MANAGED_FILE), JSON.stringify({ skills: write.map((s) => s.name) }));
  for (const s of write) writeSkill(dir, s);
  return { skipped };
}

function readManaged(dir: string): string[] {
  try {
    const names = (JSON.parse(readFileSync(join(dir, MANAGED_FILE), "utf8")) as { skills?: unknown }).skills;
    return Array.isArray(names) ? names.filter((n): n is string => typeof n === "string" && n !== "" && !n.includes("/") && !n.startsWith(".")) : [];
  } catch {
    return [];
  }
}

/** Drops the manifest, then the skills directory and its .agents parent when nothing else is in them. */
function removeEmpty(dir: string): void {
  rmSync(join(dir, MANAGED_FILE), { force: true });
  for (const d of [dir, dirname(dir)]) {
    if (readdirSync(d).length) return;
    rmdirSync(d);
  }
}

/**
 * <agyHome>/skills/<session>: a node-controlled directory agy gets as an additional directory
 * (ACP additionalDirectories), where it discovers .agents/skills/<name>. Rebuilt on every open.
 * A Codex session's <cwd>/.agents/skills may be discovered as well when both work in one
 * directory; agy then sees the same skills twice, which is harmless.
 */
export function agySkillsRoot(agyHome: string, sessionId: string): string {
  return resolveInRoot(join(agyHome, "skills"), sessionId.replace(/[^A-Za-z0-9_-]/g, "_"));
}

export function writeAgySkills(agyHome: string, sessionId: string, skills: readonly SkillBundle[]): string | null {
  const root = agySkillsRoot(agyHome, sessionId);
  rmSync(root, { recursive: true, force: true });
  if (!skills.length) return null;
  const dir = join(root, ".agents", "skills");
  mkdirSync(dir, { recursive: true, mode: 0o700 });
  for (const s of skills) writeSkill(dir, s);
  return root;
}

/** The session is gone: its agy skills directory goes too. */
export function removeAgySkills(agyHome: string, sessionId: string): void {
  rmSync(agySkillsRoot(agyHome, sessionId), { recursive: true, force: true });
}

/** Where a session's skills went: Claude's plugin, and directories the runtime gets beside cwd (also readable by the node policy). */
export interface PlacedSkills {
  plugin: MaterializedSkills | null;
  dirs: string[];
  /** Skills left out because the user has a directory of that name. */
  skipped: string[];
}

export interface SkillRoots {
  skillsRoot: string;
  agyHome: string;
}

const NONE: PlacedSkills = { plugin: null, dirs: [], skipped: [] };

/**
 * Puts the session's skills where its runtime loads them natively. Codex and Antigravity only
 * get skills from a console that sends the AgentSpec (older consoles inline them as text); a
 * Codex open with an AgentSpec always syncs, so skills taken off the role disappear.
 */
const placers: Record<SessionOpen["runtime"], (spec: SessionOpen, absCwd: string, r: SkillRoots) => PlacedSkills> = {
  claude: (spec, _cwd, r) => ({ ...NONE, plugin: materializeSkills(r.skillsRoot, spec) }),
  codex: (spec, absCwd) => (spec.agent ? { ...NONE, ...syncManagedSkills(codexSkillsDir(absCwd), spec.skills ?? []) } : NONE),
  antigravity: (spec, _cwd, r) => {
    const root = spec.agent ? writeAgySkills(r.agyHome, spec.session_id, spec.skills ?? []) : null;
    return root ? { ...NONE, dirs: [root] } : NONE;
  },
};

export function placeSkills(spec: SessionOpen, absCwd: string, r: SkillRoots): PlacedSkills {
  return placers[spec.runtime](spec, absCwd, r);
}
