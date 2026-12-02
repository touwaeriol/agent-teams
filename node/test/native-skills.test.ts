import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import type { SessionOpen, SkillBundle } from "../src/protocol.js";
import { MANAGED_FILE, agySkillsRoot, codexSkillsDir, placeSkills, removeAgySkills, syncManagedSkills, writeAgySkills } from "../src/agent/skills.js";

const skill = (name: string, body = "Do it."): SkillBundle => ({ name, files: [{ path: "SKILL.md", content: `---\nname: ${name}\ndescription: ${name}\n---\n${body}` }, { path: "ref/notes.md", content: "notes" }] });
const tmp = () => mkdtempSync(join(tmpdir(), "native-skills-"));
const manifest = (dir: string) => JSON.parse(readFileSync(join(dir, MANAGED_FILE), "utf8")) as { skills: string[] };

describe("Codex managed skills (<cwd>/.agents/skills)", () => {
  it("writes the skills with a manifest, then adds and removes only its own directories", () => {
    const dir = codexSkillsDir(tmp());
    syncManagedSkills(dir, [skill("review"), skill("deploy")]);
    expect(readFileSync(join(dir, "review", "SKILL.md"), "utf8")).toContain("Do it.");
    expect(existsSync(join(dir, "review", "ref", "notes.md"))).toBe(true);
    expect(manifest(dir).skills).toEqual(["review", "deploy"]);

    mkdirSync(join(dir, "mine"));
    writeFileSync(join(dir, "mine", "SKILL.md"), "the user's own");
    syncManagedSkills(dir, [skill("review", "Changed."), skill("lint")]);
    expect(readdirSync(dir).sort()).toEqual([MANAGED_FILE, "lint", "mine", "review"].sort());
    expect(readFileSync(join(dir, "review", "SKILL.md"), "utf8")).toContain("Changed.");
    expect(manifest(dir).skills).toEqual(["review", "lint"]);
    expect(readFileSync(join(dir, "mine", "SKILL.md"), "utf8")).toBe("the user's own");
  });

  it("leaves a user's directory of the same name alone and reports the skill", () => {
    const dir = codexSkillsDir(tmp());
    mkdirSync(join(dir, "review"), { recursive: true });
    writeFileSync(join(dir, "review", "SKILL.md"), "user");
    expect(syncManagedSkills(dir, [skill("review"), skill("lint")]).skipped).toEqual(["review"]);
    expect(readFileSync(join(dir, "review", "SKILL.md"), "utf8")).toBe("user");
    expect(manifest(dir).skills).toEqual(["lint"]);
  });

  it("removes everything it wrote when the role has no skills left, empty directories included", () => {
    const cwd = tmp();
    const dir = codexSkillsDir(cwd);
    syncManagedSkills(dir, [skill("review")]);
    syncManagedSkills(dir, []);
    expect(existsSync(join(cwd, ".agents"))).toBe(false);
  });

  it("keeps the directory when the user has files in it, and creates nothing without skills", () => {
    const cwd = tmp();
    const dir = codexSkillsDir(cwd);
    syncManagedSkills(dir, []);
    expect(existsSync(join(cwd, ".agents"))).toBe(false);
    syncManagedSkills(dir, [skill("review")]);
    mkdirSync(join(dir, "mine"));
    syncManagedSkills(dir, []);
    expect(readdirSync(dir)).toEqual(["mine"]);
  });

  it("a write failing halfway leaves its directories in the manifest, removed by the next open", () => {
    const cwd = tmp();
    const dir = codexSkillsDir(cwd);
    const bad: SkillBundle = { name: "broken", files: [{ path: "../escape.md", content: "x" }] };
    expect(() => syncManagedSkills(dir, [skill("review"), bad])).toThrow(/outside/);
    expect(manifest(dir).skills).toEqual(["review", "broken"]);
    syncManagedSkills(dir, []);
    expect(existsSync(join(cwd, ".agents"))).toBe(false);
  });

  it("ignores manifest entries that could leave the directory", () => {
    const cwd = tmp();
    const dir = codexSkillsDir(cwd);
    mkdirSync(dir, { recursive: true });
    mkdirSync(join(cwd, "keep"));
    writeFileSync(join(dir, MANAGED_FILE), JSON.stringify({ skills: ["../../keep", ".", ""] }));
    syncManagedSkills(dir, [skill("review")]);
    expect(existsSync(join(cwd, "keep"))).toBe(true);
  });
});

describe("Antigravity session skills (<agyHome>/skills/<session>)", () => {
  it("rebuilds the session's .agents/skills on each open and removes it when the session is gone", () => {
    const home = tmp();
    const root = writeAgySkills(home, "s_1", [skill("review"), skill("old")])!;
    expect(root).toBe(agySkillsRoot(home, "s_1"));
    writeAgySkills(home, "s_1", [skill("review")]);
    expect(readdirSync(join(root, ".agents", "skills"))).toEqual(["review"]);
    expect(writeAgySkills(home, "s_1", [])).toBeNull();
    expect(existsSync(root)).toBe(false);
    writeAgySkills(home, "s_1", [skill("review")]);
    removeAgySkills(home, "s_1");
    expect(existsSync(root)).toBe(false);
  });
});

describe("placeSkills", () => {
  const open = (runtime: SessionOpen["runtime"], agent: boolean): SessionOpen => ({
    session_id: "s_2", open_gen: 1, cwd: "x", runtime, skills: [skill("review")],
    employee: { name: "dev-1", project_id: "p1", tier: "member", thread_no: 3, scope: "thread" },
    ...(agent ? { agent: { instructions: "", model: "", profile: "writer", permission: "ask", mode: "default", builtin_tools: { mode: "all", tools: [] }, allowed_tools: [], disallowed_tools: [] } } : {}),
  }) as SessionOpen;

  it("Claude: the local plugin; Codex: the working directory; Antigravity: an additional directory", () => {
    const r = { skillsRoot: tmp(), agyHome: tmp() };
    const cwd = tmp();
    expect(placeSkills(open("claude", true), cwd, r).plugin?.names).toEqual(["agent-teams-skills:review"]);
    expect(placeSkills(open("codex", true), cwd, r)).toEqual({ plugin: null, dirs: [], skipped: [] });
    expect(existsSync(join(codexSkillsDir(cwd), "review", "SKILL.md"))).toBe(true);
    expect(placeSkills(open("antigravity", true), cwd, r).dirs).toEqual([agySkillsRoot(r.agyHome, "s_2")]);
  });

  it("an older console (no AgentSpec) puts no Codex / Antigravity skills on disk", () => {
    const r = { skillsRoot: tmp(), agyHome: tmp() };
    const cwd = tmp();
    expect(placeSkills(open("codex", false), cwd, r).dirs).toEqual([]);
    expect(placeSkills(open("antigravity", false), cwd, r).dirs).toEqual([]);
    expect(existsSync(join(cwd, ".agents"))).toBe(false);
  });
});
