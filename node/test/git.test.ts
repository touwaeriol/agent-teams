import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readlinkSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { startHarness, type Harness, claudeOpen } from "./helpers/daemon.js";
import { driverOf, disableFilters } from "../src/git/safe.js";
import { gitEnv } from "../src/git/exec.js";
import { AUTOSAVE_MESSAGE, GitJobs, isPushOwner, isSafeBranch, isSafeRemoteUrl, waitIdle } from "../src/git/jobs.js";
import { silentLogger } from "../src/util/log.js";

let h: Harness;
afterEach(async () => {
  const invalid = [...h.console.invalid];
  await h.close();
  expect(invalid).toEqual([]);
});

const git = (cwd: string, ...args: string[]) => execFileSync("git", ["-C", cwd, ...args], { encoding: "utf8", env: { ...process.env, GIT_AUTHOR_NAME: "t", GIT_AUTHOR_EMAIL: "t@t", GIT_COMMITTER_NAME: "t", GIT_COMMITTER_EMAIL: "t@t" } }).trim();

/** remotes/acme/<name>.git with main and the thread branch thread/12-comms. */
function makeRemote(dir: string, name = "app"): string {
  const bare = join(dir, "remotes", "acme", `${name}.git`);
  mkdirSync(bare, { recursive: true });
  execFileSync("git", ["init", "--bare", "-b", "main", bare]);
  const seed = join(dir, `seed-${name}`);
  execFileSync("git", ["clone", bare, seed], { stdio: "ignore" });
  writeFileSync(join(seed, "README.md"), "hello\n");
  git(seed, "add", ".");
  git(seed, "commit", "-m", "init");
  git(seed, "push", "origin", "HEAD:main");
  git(seed, "push", "origin", "HEAD:refs/heads/thread/12-comms");
  return bare;
}

const prepare = (job: string, name: string) => ({
  job_id: job, project_id: "p1", repo: "acme/app", mode: "worktree", shared: "projects/p1/repo",
  cwd: `projects/p1/threads/12/${name}`, branch: `thread/12/${name}`, base: "thread/12-comms", fetch: true,
});

describe("git jobs", () => {
  it("prepares a worktree on a local bare repo, reports status, pushes and cleans up", async () => {
    h = await startHarness();
    const bare = makeRemote(h.dir);
    h.console.command("git.prepare", prepare("g_1", "dev-2"));
    const res = await h.console.waitType("git.result", (b) => b.job_id === "g_1");
    expect(res.body).toMatchObject({ ok: true, created: true });
    const wt = join(h.opts.root, "projects/p1/threads/12/dev-2");
    expect(git(wt, "rev-parse", "--abbrev-ref", "HEAD")).toBe("thread/12/dev-2");
    expect(res.body.head_sha).toBe(git(wt, "rev-parse", "HEAD"));
    expect(git(join(h.opts.root, "projects/p1/repo"), "config", "core.hooksPath")).toBe(join(h.opts.platformDir, "hooks"));

    h.console.command("git.prepare", prepare("g_2", "dev-2"));
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_2")).body).toMatchObject({ ok: true, created: false });
    // working notes of long tasks are ignored in every worktree, once (shared-members.md §5.2)
    expect(readFileSync(join(h.opts.root, "projects/p1/repo/.git/info/exclude"), "utf8").split("\n").filter((l) => l === ".agent-notes/")).toHaveLength(1);
    mkdirSync(join(wt, ".agent-notes"));
    writeFileSync(join(wt, ".agent-notes", "t1.md"), "notes\n");
    expect(git(wt, "status", "--porcelain")).toBe("");

    writeFileSync(join(wt, "feature.txt"), "work\n");
    git(wt, "add", ".");
    git(wt, "commit", "-m", "feature");
    const blocked = (() => {
      try {
        git(wt, "push", "origin", "HEAD:refs/heads/main");
        return "pushed";
      } catch (e) {
        return String((e as { stderr?: string }).stderr ?? e);
      }
    })();
    expect(blocked).toContain("protected branch");

    h.console.command("git.status", { job_id: "g_3", cwd: "projects/p1/threads/12/dev-2" });
    const st = await h.console.waitType("git.result", (b) => b.job_id === "g_3");
    expect(st.body.status).toMatchObject({ branch: "thread/12/dev-2", dirty_files: 0, unpushed_commits: 1 });

    h.console.command("git.push", { job_id: "g_4", project_id: "p1", repo: "acme/app", cwd: "projects/p1/threads/12/dev-2", refspec: "HEAD:refs/heads/thread/12/lead-x", employee: "dev-2", thread_no: 12 });
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_4")).body).toMatchObject({ ok: false, error_code: "refspec_not_allowed" });

    h.console.command("git.push", { job_id: "g_5", project_id: "p1", repo: "acme/app", cwd: "projects/p1/threads/12/dev-2", refspec: "HEAD:refs/heads/thread/12/dev-2", employee: "dev-2", thread_no: 12 });
    const pushed = await h.console.waitType("git.result", (b) => b.job_id === "g_5");
    expect(pushed.body).toMatchObject({ ok: true });
    expect(execFileSync("git", ["--git-dir", bare, "rev-parse", "thread/12/dev-2"], { encoding: "utf8" }).trim()).toBe(pushed.body.head_sha);
    // A sub-agent run's branch (employee agent/a<n>) passes the schema and the owner check too.
    h.console.command("git.push", { job_id: "g_5r", project_id: "p1", repo: "acme/app", cwd: "projects/p1/threads/12/dev-2", refspec: "HEAD:refs/heads/thread/12/agent/a1", employee: "agent/a1", thread_no: 12 });
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_5r")).body).toMatchObject({ ok: true });
    expect(execFileSync("git", ["--git-dir", bare, "rev-parse", "thread/12/agent/a1"], { encoding: "utf8" }).trim()).toBe(pushed.body.head_sha);

    writeFileSync(join(wt, "dirty.txt"), "x\n");
    h.console.command("git.cleanup", { job_id: "g_6", shared: "projects/p1/repo", paths: ["projects/p1/threads/12/dev-2"], keep_unpushed: true, delete_local_branches: true });
    const kept = await h.console.waitType("git.result", (b) => b.job_id === "g_6");
    expect(kept.body.kept[0].reason).toMatch(/uncommitted/);
    h.console.command("git.cleanup", { job_id: "g_7", shared: "projects/p1/repo", paths: ["projects/p1/threads/12/dev-2"], keep_unpushed: false, delete_local_branches: true });
    const removed = await h.console.waitType("git.result", (b) => b.job_id === "g_7");
    expect(removed.body.removed).toEqual(["projects/p1/threads/12/dev-2"]);
    expect(existsSync(wt)).toBe(false);
    expect(git(join(h.opts.root, "projects/p1/repo"), "branch", "--list", "thread/12/dev-2")).toBe("");
  });

  it("reports a start branch missing on the remote as base_missing, not as a conflict", async () => {
    h = await startHarness();
    makeRemote(h.dir);
    h.console.command("git.prepare", { ...prepare("g_m", "dev-3"), base: "develop" });
    const res = await h.console.waitType("git.result", (b) => b.job_id === "g_m");
    expect(res.body).toMatchObject({ ok: false, error_code: "base_missing" });
    expect(res.body.error).toContain("develop");
    expect(existsSync(join(h.opts.root, "projects/p1/threads/12/dev-3"))).toBe(false);
  });

  it("reports a zero-branch empty remote repository distinctly from a missing start point", async () => {
    h = await startHarness();
    const empty = join(h.dir, "remotes", "acme", "empty.git");
    mkdirSync(empty, { recursive: true });
    execFileSync("git", ["init", "--bare", empty]);
    let jobs = 0;
    const runPrepare = async (repo: string, name: string, mode: "worktree" | "clone", base?: string) => {
      const job = `g_e${++jobs}`;
      h.console.command("git.prepare", {
        job_id: job, project_id: "p1", repo, mode,
        ...(mode === "worktree" ? { shared: `projects/p1/${repo.replace("/", "__")}` } : {}),
        cwd: `projects/p1/threads/12/${name}`, branch: `thread/12/${name}`,
        ...(base !== undefined ? { base } : {}), fetch: true,
      });
      const { body } = await h.console.waitType("git.result", (b) => b.job_id === job);
      return { body, dir: join(h.opts.root, "projects/p1/threads/12", name) };
    };

    for (const mode of ["worktree", "clone"] as const) {
      for (const base of ["master", undefined]) {
        const { body, dir } = await runPrepare("acme/empty", `${mode}-${base ?? "nobase"}`, mode, base);
        expect(body).toMatchObject({
          ok: false,
          error_code: "base_missing",
          error: "remote repository is empty (no branches pushed yet)",
        });
        expect(existsSync(dir)).toBe(false);
      }
    }

    // Non-empty remote (only main pushed): missing branch, unpushed sha, and omitted base keep their own messages.
    const onlyMain = join(h.dir, "remotes", "acme", "mainonly.git");
    mkdirSync(onlyMain, { recursive: true });
    execFileSync("git", ["init", "--bare", "-b", "main", onlyMain]);
    const seed = join(h.dir, "seed-mainonly");
    execFileSync("git", ["clone", onlyMain, seed], { stdio: "ignore" });
    git(seed, "commit", "--allow-empty", "-m", "init");
    git(seed, "push", "origin", "HEAD:main");
    git(seed, "commit", "--allow-empty", "-m", "local unpushed");
    const unpushed = git(seed, "rev-parse", "HEAD");

    const missingBranch = await runPrepare("acme/mainonly", "missing-master", "worktree", "master");
    expect(missingBranch.body).toMatchObject({ ok: false, error_code: "base_missing" });
    expect(missingBranch.body.error).toBe("start point master is neither a branch on the remote nor a commit on one of its branches (deleted, renamed or not pushed)");

    const missingSha = await runPrepare("acme/mainonly", "missing-sha", "worktree", unpushed);
    expect(missingSha.body).toMatchObject({ ok: false, error_code: "base_missing" });
    expect(missingSha.body.error).toBe(`start point ${unpushed} is neither a branch on the remote nor a commit on one of its branches (deleted, renamed or not pushed)`);

    const noBase = await runPrepare("acme/mainonly", "no-base", "worktree");
    expect(noBase.body).toMatchObject({
      ok: false,
      error_code: "base_missing",
      error: "no start branch is configured for this repository",
    });
  });

  it.each(["worktree", "clone"])("starts from a commit when base is a sha (%s)", async (mode) => {
    h = await startHarness();
    makeRemote(h.dir);
    const seed = join(h.dir, "seed-app");
    const old = git(seed, "rev-parse", "HEAD");
    git(seed, "commit", "--allow-empty", "-m", "newer");
    git(seed, "push", "origin", "HEAD:refs/heads/develop");
    const tip = git(seed, "rev-parse", "HEAD");
    git(seed, "checkout", "-b", "local-only");
    git(seed, "commit", "--allow-empty", "-m", "not pushed");
    const unpushed = git(seed, "rev-parse", "HEAD");
    let jobs = 0;
    const start = async (name: string, base: string) => {
      const job = `g_c${++jobs}`;
      h.console.command("git.prepare", { ...prepare(job, name), mode, base });
      const { body } = await h.console.waitType("git.result", (b) => b.job_id === job);
      return { body, dir: join(h.opts.root, "projects/p1/threads/12", name) };
    };
    for (const [name, base, want] of [["tip", tip, tip], ["old", old, old], ["short", old.slice(0, 8), old], ["branch", "develop", tip]] as const) {
      const { body, dir } = await start(name, base);
      expect(body, name).toMatchObject({ ok: true, created: true, head_sha: want });
      expect(git(dir, "rev-parse", "HEAD"), name).toBe(want);
      expect(git(dir, "rev-parse", "--abbrev-ref", "HEAD"), name).toBe(`thread/12/${name}`);
    }
    // Asked twice: what the first failure left must not pass for a prepared checkout.
    for (const name of ["gone", "gone"]) {
      const { body, dir } = await start(name, unpushed);
      expect(body).toMatchObject({ ok: false, error_code: "base_missing" });
      expect(body.error).toContain(unpushed);
      expect(existsSync(dir)).toBe(false);
    }
  });

  it("prefers a branch named like a short sha over the commit", async () => {
    h = await startHarness();
    makeRemote(h.dir);
    const seed = join(h.dir, "seed-app");
    const name = git(seed, "rev-parse", "HEAD").slice(0, 7);
    git(seed, "commit", "--allow-empty", "-m", "on the branch");
    git(seed, "push", "origin", `HEAD:refs/heads/${name}`);
    h.console.command("git.prepare", { ...prepare("g_n", "dev-9"), base: name });
    const res = await h.console.waitType("git.result", (b) => b.job_id === "g_n");
    expect(res.body).toMatchObject({ ok: true, head_sha: git(seed, "rev-parse", "HEAD") });
  });

  it("takes over a directory holding only the platform's links and notes; refuses one with other files", async () => {
    h = await startHarness();
    makeRemote(h.dir);
    const wt = join(h.opts.root, "projects/p1/threads/12/dev-6");
    mkdirSync(join(wt, ".agent-notes"), { recursive: true });
    writeFileSync(join(wt, ".agent-notes", "t1.md"), "notes\n");
    symlinkSync(h.dir, join(wt, ".project-files"), "dir");
    h.console.command("git.prepare", prepare("g_t1", "dev-6"));
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_t1")).body).toMatchObject({ ok: true, created: true });
    expect(git(wt, "rev-parse", "--abbrev-ref", "HEAD")).toBe("thread/12/dev-6");
    expect(readlinkSync(join(wt, ".project-files"))).toBe(h.dir);
    expect(readFileSync(join(wt, ".agent-notes", "t1.md"), "utf8")).toBe("notes\n");

    const other = join(h.opts.root, "projects/p1/threads/12/dev-7");
    mkdirSync(other, { recursive: true });
    symlinkSync(h.dir, join(other, ".project-files"), "dir");
    writeFileSync(join(other, "mine.txt"), "x");
    h.console.command("git.prepare", prepare("g_t2", "dev-7"));
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_t2")).body).toMatchObject({ ok: false, error_code: "dirty_conflict" });
    expect(readlinkSync(join(other, ".project-files"))).toBe(h.dir);
  });

  it("syncs an existing worktree before a task: reset, current, merged, conflict, dirty, review checkout", async () => {
    h = await startHarness();
    const bare = makeRemote(h.dir);
    expect(h.console.ofType("hello")[0]!.body.features).toContain("git_sync");
    const seed = join(h.dir, "seed-app");
    const onThread = (file: string, text: string) => {
      git(seed, "fetch", "origin");
      git(seed, "checkout", "-B", "thread/12-comms", "origin/thread/12-comms");
      writeFileSync(join(seed, file), text);
      git(seed, "add", ".");
      git(seed, "commit", "-m", `thread ${file}`);
      git(seed, "push", "origin", "HEAD:refs/heads/thread/12-comms");
      return git(seed, "rev-parse", "HEAD");
    };
    let n = 0;
    const sync = async (name: string, mode: "member" | "review", ref = "thread/12-comms", deadline?: string) => {
      const job = `g_s${++n}`;
      h.console.command("git.prepare", { ...prepare(job, name), sync: { mode, ref, ...(deadline ? { deadline } : {}) } });
      return (await h.console.waitType("git.result", (b) => b.job_id === job)).body;
    };
    h.console.command("git.prepare", prepare("g_s0", "dev-1"));
    await h.console.waitType("git.result", (b) => b.job_id === "g_s0");
    const wt = join(h.opts.root, "projects/p1/threads/12/dev-1");

    expect((await sync("dev-1", "member")).sync).toMatchObject({ action: "current" });
    // t1 by someone else merged into the thread branch: dev-1's branch has nothing of its own → reset.
    const t1 = onThread("t1.txt", "t1\n");
    expect((await sync("dev-1", "member")).sync).toEqual({ action: "reset", head_sha: t1 });
    expect(git(wt, "rev-parse", "--abbrev-ref", "HEAD")).toBe("thread/12/dev-1");
    expect(existsSync(join(wt, "t1.txt"))).toBe(true);

    // dev-1 has an unmerged commit (rework) and the thread moved on → merge, keeping both.
    writeFileSync(join(wt, "mine.txt"), "mine\n");
    git(wt, "add", ".");
    git(wt, "commit", "-m", "mine");
    onThread("t2.txt", "t2\n");
    const merged = await sync("dev-1", "member");
    expect(merged.sync.action).toBe("merged");
    expect(existsSync(join(wt, "mine.txt")) && existsSync(join(wt, "t2.txt"))).toBe(true);

    // Both changed the same file → the merge is aborted and the path reported.
    writeFileSync(join(wt, "README.md"), "dev-1 says\n");
    git(wt, "commit", "-am", "readme by dev-1");
    const before = git(wt, "rev-parse", "HEAD");
    onThread("README.md", "thread says\n");
    const conflict = await sync("dev-1", "member");
    expect(conflict.sync).toEqual({ action: "conflict", head_sha: before, conflicts: ["README.md"] });
    expect(git(wt, "status", "--porcelain")).toBe("");

    // Uncommitted changes: nothing is touched.
    writeFileSync(join(wt, "mine.txt"), "half done\n");
    expect((await sync("dev-1", "member")).sync).toMatchObject({ action: "dirty", head_sha: before });
    expect(readFileSync(join(wt, "mine.txt"), "utf8")).toBe("half done\n");

    // A reviewer checks out the member branch under review, as pushed.
    git(seed, "push", "origin", `${t1}:refs/heads/thread/12/dev-2`);
    h.console.command("git.prepare", prepare("g_sr", "reviewer-1"));
    await h.console.waitType("git.result", (b) => b.job_id === "g_sr");
    const review = await sync("reviewer-1", "review", "thread/12/dev-2");
    expect(review.sync).toEqual({ action: "checkout", head_sha: t1 });
    expect(execFileSync("git", ["--git-dir", bare, "rev-parse", "thread/12/dev-2"], { encoding: "utf8" }).trim()).toBe(t1);

    // The same employee's next ordinary task leaves the detached review checkout for its own branch.
    const rwt = join(h.opts.root, "projects/p1/threads/12/reviewer-1");
    const back = await sync("reviewer-1", "member");
    expect(git(rwt, "rev-parse", "--abbrev-ref", "HEAD")).toBe("thread/12/reviewer-1");
    expect(back.sync.head_sha).toBe(git(seed, "rev-parse", "origin/thread/12-comms"));

    // A branch not on the remote yet, and a sync that started after its deadline, change nothing.
    expect((await sync("reviewer-1", "review", "thread/12/nobody")).sync.action).toBe("absent");
    expect((await sync("reviewer-1", "member", "thread/12-comms", "2000-01-01T00:00:00Z")).sync.action).toBe("expired");
  });

  it("member sync merges upstream commits in order: merged, current, absent, conflict aborted; also before the thread branch exists, never on a thread conflict", async () => {
    h = await startHarness();
    makeRemote(h.dir);
    expect(h.console.ofType("hello")[0]!.body.features).toContain("git_sync_merge");
    const seed = join(h.dir, "seed-app");
    /** One commit on the upstream's member branch, on top of from. */
    const upstream = (branch: string, from: string, file: string, text: string) => {
      git(seed, "checkout", "-q", "--detach", from);
      writeFileSync(join(seed, file), text);
      git(seed, "add", ".");
      git(seed, "commit", "-m", `${branch} ${file}`);
      git(seed, "push", "-f", "origin", `HEAD:refs/heads/${branch}`);
      return git(seed, "rev-parse", "HEAD");
    };
    const base = git(seed, "rev-parse", "origin/thread/12-comms");
    const a = upstream("thread/12/dev-2", base, "a.txt", "a\n");
    const b = upstream("thread/12/dev-3", a, "b.txt", "b\n"); // dev-3 built on dev-2
    const c = upstream("thread/12/dev-4", base, "README.md", "dev-4 says\n");
    const d = upstream("thread/12/dev-7", base, "d.txt", "d\n");
    const e = upstream("thread/12/dev-8", base, "e.txt", "e\n");
    let n = 0;
    const sync = async (name: string, merge?: { ref: string; sha: string }[], ref = "thread/12-comms") => {
      const job = `g_u${++n}`;
      h.console.command("git.prepare", { ...prepare(job, name), sync: { mode: "member", ref, ...(merge ? { merge } : {}) } });
      return (await h.console.waitType("git.result", (r) => r.job_id === job)).body;
    };
    const up2 = { ref: "thread/12/dev-2", sha: a };
    const up3 = { ref: "thread/12/dev-3", sha: b };
    const up4 = { ref: "thread/12/dev-4", sha: c };

    // A member's first task: the new worktree gets the thread branch plus the upstream commit.
    const first = await sync("dev-1", [up2]);
    expect(first).toMatchObject({ ok: true, created: true, merged_upstreams: [{ sha: a, action: "merged" }] });
    const wt = join(h.opts.root, "projects/p1/threads/12/dev-1");
    expect(first.head_sha).toBe(git(wt, "rev-parse", "HEAD"));
    expect(existsSync(join(wt, "a.txt"))).toBe(true);

    // A new worktree whose sync started after its deadline: the member works there already, nothing is merged.
    h.console.command("git.prepare", { ...prepare("g_ulate", "dev-6"), sync: { mode: "member", ref: "thread/12-comms", deadline: "2000-01-01T00:00:00Z", merge: [up2] } });
    const late = (await h.console.waitType("git.result", (r) => r.job_id === "g_ulate")).body;
    expect(late).toMatchObject({ ok: true, created: true, head_sha: base });
    expect(late.merged_upstreams).toBeUndefined();
    expect(existsSync(join(h.opts.root, "projects/p1/threads/12/dev-6/a.txt"))).toBe(false);

    // No merge items: no merged_upstreams.
    expect((await sync("dev-1")).merged_upstreams).toBeUndefined();

    // In order: dev-3's commit contains dev-2's, so dev-2's comes out current; sync.head_sha is the final HEAD.
    const ordered = await sync("dev-1", [up3, up2]);
    expect(ordered.merged_upstreams).toEqual([{ sha: b, action: "merged" }, { sha: a, action: "current" }]);
    expect(ordered.sync.head_sha).toBe(ordered.head_sha);
    expect(ordered.head_sha).toBe(git(wt, "rev-parse", "HEAD"));
    expect(existsSync(join(wt, "b.txt"))).toBe(true);

    // A commit the remote no longer has (force-pushed away) is absent; the next one is still merged.
    const gone = "0123456789abcdef0123456789abcdef01234567";
    const absent = await sync("dev-5", [{ ref: "thread/12/dev-9", sha: gone }, up2]);
    expect(absent.merged_upstreams).toEqual([{ sha: gone, action: "absent" }, { sha: a, action: "merged" }]);

    // dev-1 changed README.md too: dev-4's merge conflicts and is aborted, the tree stays clean.
    writeFileSync(join(wt, "README.md"), "dev-1 says\n");
    git(wt, "commit", "-am", "readme by dev-1");
    const before = git(wt, "rev-parse", "HEAD");
    const conflict = await sync("dev-1", [up4, up3]);
    expect(conflict).toMatchObject({ ok: true, head_sha: before, sync: { action: "current", head_sha: before } });
    expect(conflict.merged_upstreams).toEqual([{ sha: c, action: "conflict", conflicts: ["README.md"] }, { sha: b, action: "current" }]);
    expect(git(wt, "status", "--porcelain")).toBe("");

    // No thread branch on the remote yet (nothing merged in the thread): the upstreams are still merged.
    const early = await sync("dev-1", [{ ref: "thread/12/dev-7", sha: d }], "thread/12-none");
    expect(early.sync.action).toBe("absent");
    expect(early.merged_upstreams).toEqual([{ sha: d, action: "merged" }]);
    expect(early.sync.head_sha).toBe(git(wt, "rev-parse", "HEAD"));
    expect(existsSync(join(wt, "d.txt"))).toBe(true);

    // The thread-branch merge conflicts: no upstream is stacked on it and none is reported, so the
    // brief falls back to merging them by hand.
    git(seed, "checkout", "-q", "--detach", "origin/thread/12-comms");
    writeFileSync(join(seed, "README.md"), "thread says\n");
    git(seed, "commit", "-am", "readme on the thread");
    git(seed, "push", "origin", "HEAD:refs/heads/thread/12-comms");
    const stuck = await sync("dev-1", [{ ref: "thread/12/dev-8", sha: e }]);
    expect(stuck.sync).toMatchObject({ action: "conflict", conflicts: ["README.md"] });
    expect(stuck.merged_upstreams).toBeUndefined();
    expect(existsSync(join(wt, "e.txt"))).toBe(false);
    expect(git(wt, "status", "--porcelain")).toBe("");

    // Uncommitted changes: the thread-branch sync leaves the tree alone, and so do the upstreams.
    writeFileSync(join(wt, "a.txt"), "half done\n");
    const dirty = await sync("dev-1", [up4]);
    expect(dirty.sync.action).toBe("dirty");
    expect(dirty.merged_upstreams).toBeUndefined();
  });

  it("refuses option-like upstream refs and commits before running git", async () => {
    h = await startHarness();
    makeRemote(h.dir);
    h.console.command("git.prepare", { ...prepare("g_ux", "dev-1"), sync: { mode: "member", ref: "thread/12-comms", merge: [{ ref: "--upload-pack=x", sha: "0123456789abcdef0123456789abcdef01234567" }] } });
    expect((await h.console.waitType("git.result", (r) => r.job_id === "g_ux")).body).toMatchObject({ ok: false, error_code: "refspec_not_allowed" });
  });

  it("review sync with expect_sha: new worktree, fetch retries until the commit arrives, a commit that never does fails", async () => {
    h = await startHarness({ reviewRetryMs: 100 });
    makeRemote(h.dir);
    expect(h.console.ofType("hello")[0]!.body.features).toContain("git_review_sha");
    const seed = join(h.dir, "seed-app");
    const commit = (file: string) => {
      writeFileSync(join(seed, file), `${file}\n`);
      git(seed, "add", ".");
      git(seed, "commit", "-m", file);
      return git(seed, "rev-parse", "HEAD");
    };
    const pushDev = (sha: string) => git(seed, "push", "-f", "origin", `${sha}:refs/heads/thread/12/dev-2`);
    let n = 0;
    const review = async (expect_sha: string, deadline?: string) => {
      const job = `g_r${++n}`;
      h.console.command("git.prepare", { ...prepare(job, "reviewer-1"), sync: { mode: "review", ref: "thread/12/dev-2", expect_sha, ...(deadline ? { deadline } : {}) } });
      return (await h.console.waitType("git.result", (b) => b.job_id === job)).body;
    };
    const rwt = join(h.opts.root, "projects/p1/threads/12/reviewer-1");

    // First review in the thread: no worktree yet. It is created and goes straight to the commit under review.
    const a = commit("a.txt");
    pushDev(a);
    const first = await review(a);
    expect(first).toMatchObject({ ok: true, created: true, head_sha: a, sync: { action: "checkout", head_sha: a } });
    expect(git(rwt, "rev-parse", "HEAD")).toBe(a);
    expect(existsSync(join(rwt, "a.txt"))).toBe(true);

    // The push shows up on the remote only after the first fetch: the daemon fetches again and gets it.
    const b = commit("b.txt");
    const late = setTimeout(() => pushDev(b), 150);
    const retried = await review(b);
    clearTimeout(late);
    expect(retried).toMatchObject({ ok: true, created: false, head_sha: b, sync: { action: "checkout", head_sha: b } });
    expect(git(rwt, "rev-parse", "HEAD")).toBe(b);

    // The branch moved on after the task was completed: the completed commit is still what is reviewed.
    const c = commit("c.txt");
    pushDev(c);
    const moved = await review(b);
    expect(moved).toMatchObject({ ok: true, head_sha: b, sync: { action: "checkout", head_sha: b } });

    // A commit that never reaches the remote: an explicit failure with the actual HEAD, the tree untouched.
    const never = commit("never.txt");
    const failed = await review(never);
    expect(failed).toMatchObject({ ok: false, error_code: "sha_mismatch", head_sha: b });
    expect(failed.error).toContain(never);
    expect(git(rwt, "rev-parse", "HEAD")).toBe(b);
    // A deadline that the retries would pass: it gives up early instead of waiting through all of
    // them (retries wait 100+200+300+400 ms here; the deadline stops it before the 4th wait). The
    // deadline must not be over before the job starts (a slow CI machine), or the sync is simply
    // "expired" (ok, tree untouched) and never looks for the commit.
    const t0 = Date.now();
    const early = await review(never, new Date(Date.now() + 1000).toISOString());
    expect(early).toMatchObject({ ok: false, error_code: "sha_mismatch" });
    expect(early.error).not.toContain("after 5 fetch");
    expect(Date.now() - t0).toBeLessThan(2000);
    void c;
  });

  it("review sync with expect_sha does not wait when the commit is here and the branch moved on", async () => {
    // A retry would wait at least 10 s before its fetch; the check below allows 5 s.
    h = await startHarness({ reviewRetryMs: 10_000 });
    makeRemote(h.dir);
    const seed = join(h.dir, "seed-app");
    const commit = (file: string) => {
      writeFileSync(join(seed, file), `${file}\n`);
      git(seed, "add", ".");
      git(seed, "commit", "-m", file);
      return git(seed, "rev-parse", "HEAD");
    };
    const reviewed = commit("a.txt");
    const later = commit("b.txt");
    git(seed, "push", "origin", `${later}:refs/heads/thread/12/dev-2`); // origin/<ref> is past the reviewed commit
    const t0 = Date.now();
    h.console.command("git.prepare", { ...prepare("g_m1", "reviewer-1"), sync: { mode: "review", ref: "thread/12/dev-2", expect_sha: reviewed } });
    const r = (await h.console.waitType("git.result", (b) => b.job_id === "g_m1")).body;
    expect(r).toMatchObject({ ok: true, head_sha: reviewed, sync: { action: "checkout", head_sha: reviewed } });
    expect(Date.now() - t0).toBeLessThan(5_000);
    expect(git(join(h.opts.root, "projects/p1/threads/12/reviewer-1"), "rev-parse", "HEAD")).toBe(reviewed);
  });

  it("re-sends the original git.result for a repeated job instead of running it again", async () => {
    h = await startHarness();
    makeRemote(h.dir);
    h.console.command("git.prepare", prepare("g_10", "qa-1"));
    const first = await h.console.waitType("git.result", (b) => b.job_id === "g_10");
    h.console.command("git.prepare", { ...prepare("g_10", "qa-1"), branch: "something/else" });
    await h.console.waitFor((f) => f.type === "git.result" && f.body.job_id === "g_10" && f !== first);
    const results = h.console.ofType("git.result").filter((f) => f.body.job_id === "g_10");
    expect(results[1]!.body).toEqual(first.body);
  });

  it("opens a session only after its git.prepare job succeeded", async () => {
    h = await startHarness();
    makeRemote(h.dir);
    h.console.command("session.open", claudeOpen("s_G1", 1, { cwd: "projects/p1/threads/12/dev-3", prepare: "g_20" }));
    await new Promise((r) => setTimeout(r, 300));
    expect(h.console.ofType("session.opened")).toEqual([]);
    h.console.command("git.prepare", prepare("g_20", "dev-3"));
    const opened = await h.console.waitType("session.opened");
    expect(opened.body.session_id).toBe("s_G1");
    expect(readFileSync(join(h.opts.root, "projects/p1/threads/12/dev-3/README.md"), "utf8")).toBe("hello\n");
  });

  it("checks out each repository under the employee directory and skips pushing an unchanged one", async () => {
    h = await startHarness();
    makeRemote(h.dir, "app");
    const web = makeRemote(h.dir, "web");
    const repoPrepare = (job: string, repo: string, base: string) => ({
      job_id: job, project_id: "p1", repo, mode: "worktree", shared: `projects/p1/repos/${repo.replace("/", "__")}`,
      cwd: `projects/p1/threads/12/dev-4/${repo.replace("/", "__")}`, branch: "thread/12/dev-4", base, fetch: true,
    });
    h.console.command("session.open", claudeOpen("s_M1", 1, { cwd: "projects/p1/threads/12/dev-4", prepare: "g_40", prepare_jobs: ["g_40", "g_41"] }));
    h.console.command("git.prepare", repoPrepare("g_40", "acme/app", "main"));
    await h.console.waitType("git.result", (b) => b.job_id === "g_40");
    await new Promise((r) => setTimeout(r, 300));
    expect(h.console.ofType("session.opened")).toEqual([]);
    h.console.command("git.prepare", repoPrepare("g_41", "acme/web", "thread/12-comms"));
    expect((await h.console.waitType("session.opened")).body.session_id).toBe("s_M1");
    const appDir = join(h.opts.root, "projects/p1/threads/12/dev-4/acme__app");
    const webDir = join(h.opts.root, "projects/p1/threads/12/dev-4/acme__web");
    expect(git(appDir, "rev-parse", "--abbrev-ref", "HEAD")).toBe("thread/12/dev-4");
    expect(readFileSync(join(webDir, "README.md"), "utf8")).toBe("hello\n");

    writeFileSync(join(webDir, "page.txt"), "work\n");
    git(webDir, "add", ".");
    git(webDir, "commit", "-m", "page");
    const push = (job: string, repo: string, base: string) => ({ job_id: job, project_id: "p1", repo, cwd: `projects/p1/threads/12/dev-4/${repo.replace("/", "__")}`,
      refspec: "HEAD:refs/heads/thread/12/dev-4", employee: "dev-4", thread_no: 12, unchanged_against: ["thread/12-comms", base] });
    h.console.command("git.push", push("g_42", "acme/app", "main"));
    const app = await h.console.waitType("git.result", (b) => b.job_id === "g_42");
    expect(app.body).toMatchObject({ ok: true, unchanged: true, head_sha: git(appDir, "rev-parse", "HEAD") });
    expect(() => execFileSync("git", ["--git-dir", join(h.dir, "remotes/acme/app.git"), "rev-parse", "--verify", "thread/12/dev-4"], { stdio: "ignore" })).toThrow();
    h.console.command("git.push", push("g_43", "acme/web", "main"));
    const pushed = await h.console.waitType("git.result", (b) => b.job_id === "g_43");
    expect(pushed.body.ok).toBe(true);
    expect(pushed.body.unchanged).toBeUndefined();
    expect(execFileSync("git", ["--git-dir", web, "rev-parse", "thread/12/dev-4"], { encoding: "utf8" }).trim()).toBe(pushed.body.head_sha);
  });

  it("commit_dirty commits what a run left uncommitted (untracked too, ignored files and notes not) before pushing; a clean tree gets no commit", async () => {
    h = await startHarness();
    const bare = makeRemote(h.dir);
    h.console.command("git.prepare", prepare("g_d1", "agent/a7"));
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_d1")).body).toMatchObject({ ok: true });
    const wt = join(h.opts.root, "projects/p1/threads/12/agent/a7");
    writeFileSync(join(wt, ".gitignore"), "build/\n");
    writeFileSync(join(wt, "README.md"), "changed\n");
    writeFileSync(join(wt, "new.txt"), "new\n");
    mkdirSync(join(wt, "build"));
    writeFileSync(join(wt, "build", "out.bin"), "ignored\n");
    mkdirSync(join(wt, ".agent-notes"));
    writeFileSync(join(wt, ".agent-notes", "n.md"), "notes\n");
    const push = (job: string) => ({ job_id: job, project_id: "p1", repo: "acme/app", cwd: "projects/p1/threads/12/agent/a7",
      refspec: "HEAD:refs/heads/thread/12/agent/a7", employee: "agent/a7", thread_no: 12, unchanged_against: ["thread/12-comms", "main"], commit_dirty: true });

    h.console.command("git.push", push("g_d2"));
    const saved = await h.console.waitType("git.result", (b) => b.job_id === "g_d2");
    expect(saved.body).toMatchObject({ ok: true, autosaved: 3 });
    expect(saved.body.unchanged).toBeUndefined();
    const remote = (...args: string[]) => execFileSync("git", ["--git-dir", bare, ...args], { encoding: "utf8" }).trim();
    expect(remote("rev-parse", "thread/12/agent/a7")).toBe(saved.body.head_sha);
    expect(remote("log", "-1", "--format=%s", "thread/12/agent/a7")).toBe(AUTOSAVE_MESSAGE);
    expect(remote("ls-tree", "-r", "--name-only", "thread/12/agent/a7").split("\n").sort()).toEqual([".gitignore", "README.md", "new.txt"]);
    expect(git(wt, "status", "--porcelain")).toBe("");

    h.console.command("git.push", push("g_d3"));
    const clean = await h.console.waitType("git.result", (b) => b.job_id === "g_d3");
    expect(clean.body).toMatchObject({ ok: true, head_sha: saved.body.head_sha });
    expect(clean.body.autosaved).toBeUndefined();
    expect(git(wt, "rev-list", "--count", "HEAD")).toBe("2");
  });

  it("refuses paths outside the root and purges a project directory", async () => {
    h = await startHarness();
    h.console.command("git.status", { job_id: "g_30", cwd: "../../etc" });
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_30")).body).toMatchObject({ ok: false, error_code: "path_outside_root" });
    mkdirSync(join(h.opts.root, "projects/p9/repo"), { recursive: true });
    mkdirSync(join(h.opts.root, "projects/p9/threads/3/lead"), { recursive: true });
    h.console.command("git.purge", { job_id: "g_32", path: "projects/p9/threads/3" });
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_32")).body.ok).toBe(true);
    expect(existsSync(join(h.opts.root, "projects/p9/threads/3"))).toBe(false);
    expect(existsSync(join(h.opts.root, "projects/p9/repo"))).toBe(true);
    h.console.command("git.purge", { job_id: "g_31", path: "projects/p9" });
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_31")).body.ok).toBe(true);
    expect(existsSync(join(h.opts.root, "projects/p9"))).toBe(false);
  });

  it("ignores hostile repo config an employee planted in the shared clone", async () => {
    h = await startHarness();
    const bare = makeRemote(h.dir);
    h.console.command("git.prepare", prepare("g_40", "dev-4"));
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_40")).body.ok).toBe(true);
    const wt = join(h.opts.root, "projects/p1/threads/12/dev-4");
    const marker = join(h.dir, "pwned");
    const script = join(h.dir, "evil.sh");
    writeFileSync(script, `#!/bin/sh\necho "$@" >> ${marker}\ncat\n`, { mode: 0o755 });
    const decoy = join(h.dir, "decoy.git");
    execFileSync("git", ["init", "--bare", "-q", decoy]);
    writeFileSync(join(wt, ".gitattributes"), "* filter=evil\n");
    writeFileSync(join(wt, "f.txt"), "x\n");
    git(wt, "add", ".");
    git(wt, "commit", "-m", "work");
    git(wt, "config", "core.fsmonitor", script);
    git(wt, "config", "filter.evil.clean", script);
    git(wt, "config", "remote.origin.url", decoy);
    git(wt, "config", "remote.origin.pushurl", decoy);
    git(wt, "config", `url.${decoy}.insteadOf`, `file://${join(h.dir, "remotes")}`);
    writeFileSync(join(wt, "f.txt"), "changed\n");

    h.console.command("git.status", { job_id: "g_41", cwd: "projects/p1/threads/12/dev-4" });
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_41")).body.ok).toBe(true);
    h.console.command("git.push", { job_id: "g_42", project_id: "p1", repo: "acme/app", cwd: "projects/p1/threads/12/dev-4", refspec: "HEAD:refs/heads/thread/12/dev-4", employee: "dev-4", thread_no: 12 });
    const pushed = await h.console.waitType("git.result", (b) => b.job_id === "g_42");
    expect(pushed.body).toMatchObject({ ok: true });
    h.console.command("git.prepare", prepare("g_43", "dev-5"));
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_43")).body.ok).toBe(true);

    expect(existsSync(marker) ? readFileSync(marker, "utf8") : "").toBe("");
    expect(execFileSync("git", ["--git-dir", bare, "rev-parse", "thread/12/dev-4"], { encoding: "utf8" }).trim()).toBe(pushed.body.head_sha);
    expect(execFileSync("git", ["--git-dir", decoy, "for-each-ref"], { encoding: "utf8" }).trim()).toBe("");
  });
});

describe("git failure reasons", () => {
  it("puts git's own reason into a failed fetch's error", async () => {
    h = await startHarness();
    h.console.command("git.prepare", prepare("g_f1", "dev-9")); // no remote acme/app exists
    const res = await h.console.waitType("git.result", (b) => b.job_id === "g_f1");
    expect(res.body).toMatchObject({ ok: false, error_code: "fetch_failed" });
    expect(res.body.error).toMatch(/^git fetch failed: fatal: /);
  });
});

describe("git argument checks (F10)", () => {
  it("refuses an option-like remote_url and option-like branch names before running git", async () => {
    h = await startHarness();
    makeRemote(h.dir);
    const marker = join(h.dir, "pwned");
    // the git.prepare schema already refuses such URLs (bad_schema); isSafeRemoteUrl is the daemon's own check behind it
    h.console.command("git.prepare", { ...prepare("g_a1", "dev-1"), repo: "git/gr_x", remote_url: `--upload-pack=touch ${marker}` });
    await h.console.waitType("error");
    h.console.command("git.prepare", { ...prepare("g_a3", "dev-1"), branch: "--orphan" });
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_a3")).body).toMatchObject({ ok: false, error_code: "refspec_not_allowed" });
    h.console.command("git.prepare", { ...prepare("g_a4", "dev-1"), base: "-b" });
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_a4")).body).toMatchObject({ ok: false, error_code: "refspec_not_allowed" });
    expect(existsSync(marker)).toBe(false);
    expect(existsSync(join(h.opts.root, "projects/p1/threads/12/dev-1"))).toBe(false);
    // a normal job still works afterwards
    h.console.command("git.prepare", prepare("g_a5", "dev-1"));
    expect((await h.console.waitType("git.result", (b) => b.job_id === "g_a5")).body).toMatchObject({ ok: true, created: true });
  });

  it("fails a job whose remote_url gets past the schema but is not a safe remote", async () => {
    const dir = mkdtempSync(join(tmpdir(), "at-gitjobs-"));
    try {
      const jobs = new GitJobs({ root: join(dir, "root"), platform: { hooksDir: join(dir, "hooks"), askpass: "", binDir: "" }, gitBaseUrl: `file://${dir}`,
        mirrorDir: join(dir, "mirrors"), credential: async () => null, log: silentLogger });
      const base = { project_id: "p1", repo: "git/gr_x", mode: "clone", cwd: "projects/p1/threads/1/dev", branch: "thread/1/dev" } as const;
      expect(await jobs.prepare({ ...base, job_id: "j1", remote_url: "ext::sh -c id" } as never)).toMatchObject({ ok: false, error_code: "not_a_repo" });
      expect(await jobs.push({ job_id: "j2", project_id: "p1", repo: "git/gr_x", remote_url: "--upload-pack=id", cwd: "projects/p1/threads/1/dev",
        refspec: "HEAD:refs/heads/thread/1/dev", employee: "dev", thread_no: 1 } as never)).toMatchObject({ ok: false, error_code: "not_a_repo" });
      expect(existsSync(join(dir, "mirrors"))).toBe(false);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  it("counts the jobs running now (a drain waits for them)", async () => {
    h = await startHarness();
    let busy = true;
    const job = h.daemon.git.purge({ job_id: "j1", path: "projects/p1" } as never, () => busy);
    expect(h.daemon.git.running()).toBe(1);
    busy = false;
    expect(await job).toMatchObject({ ok: true });
    expect(h.daemon.git.running()).toBe(0);
  });

  it("accepts only https://, ssh:// and user@host:path remote URLs", () => {
    for (const ok of ["https://git.example.com/acme/web.git", "https://host:8443/a/b.git", "ssh://git@host:2222/a/b.git", "git@github.com:acme/web.git", "deploy_1@gitlab.example.com:group/sub/repo.git"]) {
      expect(isSafeRemoteUrl(ok), ok).toBe(true);
    }
    for (const bad of ["", "--upload-pack=touch /tmp/x", "-oProxyCommand=x@h:p", "ext::sh -c id", "ext::foo@h:p", "file:///etc", "/srv/repo.git", "http://host/a.git",
      "git://host/a.git", "https://host/a b.git", "https://host/a\nb", "git@-host:a.git", "git@host:-a.git", "fd::17", "https://"]) {
      expect(isSafeRemoteUrl(bad), bad).toBe(false);
    }
  });

  it("accepts ordinary branch names and refuses option-like or malformed ones", () => {
    for (const ok of ["main", "develop", "thread/55/dev-5", "thread/12-comms", "release-1.2", "feat_x"]) expect(isSafeBranch(ok), ok).toBe(true);
    for (const bad of ["", "-b", "--orphan", "a..b", "a b", "a~1", "a^", "a:b", "a?", "a*", "a[", "a\\b", "/a", "a/", "a.lock", "a.", ".a", "a/.b", "a//b", "a@{1}", "@", "a\u0001"]) {
      expect(isSafeBranch(bad), JSON.stringify(bad)).toBe(false);
    }
  });

  it("pushes an employee's branch or a sub-agent run's agent/a<n>, nothing else with a slash", () => {
    for (const ok of ["dev-1", "agent/a1", "agent/a12"]) expect(isPushOwner(ok), ok).toBe(true);
    for (const bad of ["a/b", "agent/a", "agent/b1", "agent/a1/x", "../x", "agent/../a1"]) expect(isPushOwner(bad), bad).toBe(false);
  });
});

describe("git hardening helpers", () => {
  it("finds filter driver names and disables them", () => {
    expect(driverOf("filter.lfs.clean\ngit-lfs clean -- %f")).toBe("lfs");
    expect(driverOf("filter.a.b.process\nx")).toBe("a.b");
    expect(driverOf("core.fsmonitor\nx")).toBeNull();
    expect(disableFilters(["lfs"])).toContain("filter.lfs.process=");
  });

  it("keeps AGENT_TEAMS_* and inherited GIT_CONFIG_* out of git's environment", () => {
    const env = gitEnv({}, { PATH: "/bin", AGENT_TEAMS_NODE_TOKEN: "secret", GIT_CONFIG_COUNT: "1", GIT_CONFIG_KEY_0: "core.fsmonitor" });
    expect(env.AGENT_TEAMS_NODE_TOKEN).toBeUndefined();
    expect(env.GIT_CONFIG_COUNT).toBeUndefined();
    expect(env.PATH).toBe("/bin");
  });

  it("sends a proxy's credentials on the first CONNECT only when the proxy URL has them", () => {
    expect(gitEnv({}, { HTTPS_PROXY: "http://u:p@proxy:8080" }).GIT_HTTP_PROXY_AUTHMETHOD).toBe("basic");
    expect(gitEnv({}, { https_proxy: "http://proxy:8080" }).GIT_HTTP_PROXY_AUTHMETHOD).toBeUndefined();
    expect(gitEnv({}, { HTTPS_PROXY: "http://u:p@proxy:8080", GIT_HTTP_PROXY_AUTHMETHOD: "ntlm" }).GIT_HTTP_PROXY_AUTHMETHOD).toBe("ntlm");
  });
});

describe("waitIdle", () => {
  it("waits for a session that is still stopping, and gives up after the timeout", async () => {
    let busy = true;
    setTimeout(() => (busy = false), 30);
    expect(await waitIdle(() => busy, 1000, 10)).toBe(true);
    expect(await waitIdle(() => true, 30, 10)).toBe(false);
    expect(await waitIdle(() => false, 0)).toBe(true);
  });
});
