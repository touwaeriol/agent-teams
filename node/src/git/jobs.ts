import { appendFileSync, existsSync, mkdirSync, readdirSync, readFileSync, rmSync } from "node:fs";
import { basename, dirname, join, resolve } from "node:path";
import type { GitCleanup, GitKeptPath, GitPrepare, GitPurge, GitPush, GitResult, GitStatus } from "../protocol.js";
import { deferred, withTimeout, type Deferred } from "../util/async.js";
import type { Logger } from "../util/log.js";
import { PathOutsideRoot, resolveInRoot } from "../util/paths.js";
import { redact } from "../util/redact.js";
import { gitEnv, run, type RunResult } from "./exec.js";
import { clearStaleGitLocks, LockTimeout, withLock } from "./lock.js";
import type { PlatformFiles } from "./platform.js";
import { untrustedRepoArgs } from "./safe.js";
import { setAsidePlatformEntries } from "./takeover.js";
import { upstreamOf, type GitSshKey } from "../cred/gitssh.js";
import { gitIdentity } from "../sessions/env.js";

/** A job's credential for host and path: a token, or a standalone SSH repository's key. */
export type JobCredential = (jobId: string, repo: string, purpose: "read" | "push", host: string, path: string) => Promise<{ username: string; password: string; sshKey?: GitSshKey } | null>;
type ErrorCode = NonNullable<GitResult["error_code"]>;

/** Where members keep the working notes of long tasks (git-ignored through info/exclude). */
export const NOTES_DIR = ".agent-notes/";

export interface GitJobsOptions {
  root: string;
  platform: PlatformFiles;
  /** Remote base, https://github.com in production; file:///… in tests. */
  gitBaseUrl: string;
  /**
   * Daemon-only directory for bare mirrors (one per repository). Every git command that
   * carries a token runs in a mirror, whose config employees cannot touch; the shared
   * clones and worktrees (employee-writable .git) only ever fetch from the mirror.
   */
  mirrorDir: string;
  credential: JobCredential;
  /** GIT_SSH_COMMAND running the git-ssh wrapper (standalone repositories over SSH). */
  gitSsh?: string;
  log: Logger;
  /** git.result already recorded by an earlier process (done.jsonl), for prepare waits. */
  lookup?: (jobId: string) => GitResult | undefined;
  /** How long git.purge waits for sessions still stopping there (a deleted thread's close frames arrive with it). */
  purgeWaitMs?: number;
  /**
   * A review sync with expect_sha fetches again while the commit under review is not there
   * yet (GitHub may not show a fresh push at once): up to reviewFetchRetries more fetches,
   * waiting reviewRetryMs × attempt before each, never past the sync's deadline.
   */
  reviewFetchRetries?: number;
  reviewRetryMs?: number;
}

class JobError extends Error {
  constructor(readonly code: ErrorCode, message: string, readonly log = "", readonly extra: Partial<GitResult> = {}) {
    super(message);
  }
}

const LOG_TAIL = 4096;

/** A base that may name a commit: a full or abbreviated sha. */
const COMMIT_BASE = /^[0-9a-f]{7,40}$/i;

/**
 * A standalone repository's remote_url (set by the console) must be https://, ssh:// or the scp
 * form user@host:path: nothing starting with "-" (an option such as --upload-pack=…), no ext::,
 * file:// or other transports, no whitespace or control characters.
 */
export function isSafeRemoteUrl(url: string): boolean {
  if (!url || url.length > 2048 || /[\s\x00-\x1f\x7f]/.test(url) || url.startsWith("-")) return false;
  if (/^(https|ssh):\/\//.test(url)) return upstreamOf(url) !== null;
  return /^[A-Za-z0-9_][A-Za-z0-9._-]*@[A-Za-z0-9][A-Za-z0-9.-]*:(?!-)[^:].*$/.test(url) && !url.includes("::");
}

/** Branch names from the console: refused when git could read them as an option or a bad ref (git check-ref-format --branch). */
export function isSafeBranch(name: string): boolean {
  if (!name || name.length > 255 || name.startsWith("-") || name.startsWith("/") || name.endsWith("/") || name.endsWith(".") || name.endsWith(".lock")) return false;
  if (/[\x00-\x20\x7f~^:?*[\\]/.test(name) || name.includes("..") || name.includes("@{") || name.includes("//") || name === "@") return false;
  return name.split("/").every((part) => part !== "" && !part.startsWith("."));
}

/** Whose branch a push may write: an employee name (no "/" or "..") or a sub-agent run (agent/a<n>). */
export function isPushOwner(employee: string): boolean {
  return /^agent\/a[0-9]+$/.test(employee) || (!employee.includes("..") && !employee.includes("/"));
}

function checkBranch(name: string): void {
  if (!isSafeBranch(name)) throw new JobError("refspec_not_allowed", `bad branch name ${JSON.stringify(name)}`);
}

type GitSyncRequest = NonNullable<GitPrepare["sync"]>;
type GitSyncResult = NonNullable<GitResult["sync"]>;
type GitMergedUpstream = NonNullable<GitResult["merged_upstreams"]>[number];
type GitMergeUpstream = NonNullable<GitSyncRequest["merge"]>[number];

/** Past the deadline the console has already sent the brief: the tree is the member's now. */
function expired(s: GitSyncRequest): boolean {
  return s.deadline !== undefined && Date.now() > Date.parse(s.deadline);
}

function checkCommit(sha: string): void {
  if (!/^[0-9a-f]{7,64}$/i.test(sha)) throw new JobError("refspec_not_allowed", `bad commit ${sha}`);
}

/** Thread-branch sync outcomes after which the member branch is checked out and clean: upstreams may be merged. */
const MERGEABLE = new Set<GitSyncResult["action"]>(["current", "reset", "merged"]);

/** The merge commit a sync makes is the platform's, not the employee's. */
const SYNC_IDENTITY = ["-c", "user.name=Agent Teams", "-c", "user.email=platform@agent-teams.local"];

/** The commit git.push commit_dirty makes of what a run left uncommitted. */
export const AUTOSAVE_MESSAGE = "（平台）自动保存未提交的改动";

/** Local git work for the console (protocol.md §7, architecture.md §8.1). Every job is idempotent. */
export class GitJobs {
  private readonly results = new Map<string, GitResult>();
  private readonly waiters = new Map<string, Deferred<GitResult>>();
  /** remote_url of repositories not at gitBaseUrl (standalone repositories, git/<id>), from their jobs. */
  private readonly remotes = new Map<string, string>();
  /** Jobs running now (a drain waits for them: a clone killed halfway leaves locks behind). */
  private active = 0;

  constructor(private readonly o: GitJobsOptions) {}

  prepare(b: GitPrepare): Promise<GitResult> {
    return this.job(b.job_id, () => {
      this.remember(b.repo, b.remote_url);
      checkBranch(b.branch);
      if (b.base !== undefined) checkBranch(b.base);
      if (b.sync?.ref !== undefined) checkBranch(b.sync.ref);
      if (b.sync?.expect_sha !== undefined) checkCommit(b.sync.expect_sha);
      for (const u of b.sync?.merge ?? []) {
        checkBranch(u.ref);
        checkCommit(u.sha);
      }
      return b.mode === "clone" ? this.prepareClone(b) : this.prepareWorktree(b);
    });
  }

  status(b: GitStatus): Promise<GitResult> {
    return this.job(b.job_id, async () => ({ status: await this.checkoutStatus(this.repoDir(b.cwd)) }));
  }

  push(b: GitPush): Promise<GitResult> {
    return this.job(b.job_id, () => {
      this.remember(b.repo, b.remote_url);
      for (const branch of b.unchanged_against ?? []) checkBranch(branch);
      return this.doPush(b);
    });
  }

  cleanup(b: GitCleanup): Promise<GitResult> {
    return this.job(b.job_id, () => this.doCleanup(b));
  }

  purge(b: GitPurge, busy: (abs: string) => boolean): Promise<GitResult> {
    return this.job(b.job_id, async () => {
      if (!/^projects\/[^/]+(\/threads\/[0-9]+)?$/.test(b.path)) throw new PathOutsideRoot(b.path);
      const abs = resolveInRoot(this.o.root, b.path);
      if (!(await waitIdle(() => busy(abs), this.o.purgeWaitMs ?? 60_000))) {
        throw new JobError("dirty_conflict", "a session is still active in this project");
      }
      rmSync(abs, { recursive: true, force: true });
      return {};
    });
  }

  /** Waits for a git.prepare job (session.open `prepare`), up to timeoutMs. */
  async waitFor(jobId: string, timeoutMs: number): Promise<GitResult> {
    const known = this.results.get(jobId) ?? this.o.lookup?.(jobId);
    if (known) return known;
    let w = this.waiters.get(jobId);
    if (!w) this.waiters.set(jobId, (w = deferred<GitResult>()));
    return withTimeout(w.promise, timeoutMs, () => new Error(`git job ${jobId} did not finish in time`));
  }

  running(): number {
    return this.active;
  }

  private async job(jobId: string, fn: () => Promise<Partial<GitResult>>): Promise<GitResult> {
    this.active++;
    const result = await this.capture(jobId, fn).finally(() => this.active--);
    this.results.set(jobId, result);
    this.waiters.get(jobId)?.resolve(result);
    this.waiters.delete(jobId);
    return result;
  }

  private async capture(jobId: string, fn: () => Promise<Partial<GitResult>>): Promise<GitResult> {
    try {
      return { job_id: jobId, ok: true, ...(await fn()) };
    } catch (err) {
      return failure(jobId, err);
    }
  }

  private async prepareWorktree(b: GitPrepare): Promise<Partial<GitResult>> {
    const shared = resolveInRoot(this.o.root, b.shared ?? `projects/${b.project_id}/repo`);
    const cwd = resolveInRoot(this.o.root, b.cwd);
    const lock = join(dirname(shared), `.${basename(shared)}.agent-teams.lock`);
    try {
      return await withLock(lock, () => this.worktreeLocked(b, shared, cwd));
    } catch (err) {
      if (err instanceof LockTimeout) throw new JobError("locked_timeout", err.message);
      throw err;
    }
  }

  private async worktreeLocked(b: GitPrepare, shared: string, cwd: string): Promise<Partial<GitResult>> {
    // A job re-run after a restart: git locks the killed daemon's git left would fail it.
    clearStaleGitLocks([shared, cwd, this.mirrorOf(b.repo)]);
    const cloned = await this.ensureClone(b.job_id, b.repo, shared);
    if (!cloned && b.fetch !== false) await this.fetch(b.job_id, b.repo, shared);
    await this.git(shared, ["config", "core.hooksPath", this.o.platform.hooksDir]);
    await this.excludeNotes(shared);
    const refetch = () => this.fetch(b.job_id, b.repo, shared);
    if (isGitDir(cwd)) return { created: false, ...(b.sync ? await this.syncWorktree(cwd, b.branch, b.sync, refetch) : { head_sha: await this.head(cwd) }) };
    const start = await this.startPoint(shared, b.branch, b.base);
    const restore = existsSync(cwd) && readdirSync(cwd).length > 0 ? setAsidePlatformEntries(cwd) : () => {};
    if (!restore) throw new JobError("dirty_conflict", `${b.cwd} exists and is not a worktree`);
    const add = await this.git(shared, ["worktree", "add", "-B", b.branch, "--", cwd, start]).finally(restore);
    if (add.code !== 0) throw new JobError("dirty_conflict", "git worktree add failed", add.stderr);
    const log_tail = tail(add.stdout + add.stderr);
    // A reviewer's first review in a thread: the new worktree goes on to the commit under review.
    if (b.sync?.mode === "review") return { created: true, log_tail, ...(await this.syncWorktree(cwd, b.branch, b.sync, refetch)) };
    // A member's first task in a thread starts from the thread branch plus its upstreams' commits.
    if (b.sync?.mode === "member" && b.sync.merge?.length && !expired(b.sync)) return { created: true, log_tail, ...(await this.mergeUpstreams(cwd, b.sync.merge)) };
    return { created: true, head_sha: await this.head(cwd), log_tail };
  }

  /**
   * Brings an existing worktree up to date before a task (shared-members.md §4.2). The shared
   * clone was just fetched, so origin/* is current: a member's branch follows the thread branch,
   * a reviewer checks out the branch under review. Nothing is discarded: a dirty tree is
   * reported, the member branch only fast-forwards, a conflicting merge is aborted and reported.
   * Past the deadline the console has already sent the brief, so the tree is left alone.
   */
  private async syncWorktree(cwd: string, branch: string, s: GitSyncRequest, refetch: () => Promise<void>): Promise<Partial<GitResult>> {
    if (expired(s)) return this.syncDone(cwd, "expired");
    if (s.mode === "review" && s.expect_sha) return this.syncReviewSHA(cwd, s, s.expect_sha, refetch);
    const target = `origin/${s.ref}`;
    const exists = await this.git(cwd, ["rev-parse", "--verify", "--quiet", `refs/remotes/${target}`]);
    if (exists.code !== 0) return this.syncAbsent(cwd, branch, s);
    if (await this.dirty(cwd)) return this.syncDone(cwd, "dirty");
    if (s.mode === "review") return this.syncReview(cwd, target);
    await this.onBranch(cwd, branch, target);
    const r = await this.syncMember(cwd, target);
    // A thread-branch merge that conflicted is not stacked with upstream merges: without
    // merged_upstreams the brief tells the member to merge them by hand.
    if (!s.merge?.length || !MERGEABLE.has(r.sync!.action)) return r;
    return this.withUpstreams(cwd, r, s.merge);
  }

  /**
   * The thread branch is not on the remote yet (nothing merged in the thread so far): there is
   * nothing to follow, but a member still gets its upstreams' commits, on its own branch of a
   * clean tree.
   */
  private async syncAbsent(cwd: string, branch: string, s: GitSyncRequest): Promise<Partial<GitResult>> {
    const r = await this.syncDone(cwd, "absent");
    if (s.mode !== "member" || !s.merge?.length || (await this.dirty(cwd))) return r;
    const local = await this.git(cwd, ["rev-parse", "--verify", "--quiet", `refs/heads/${branch}`]);
    if (local.code !== 0) return r;
    await this.onBranch(cwd, branch, branch);
    return this.withUpstreams(cwd, r, s.merge);
  }

  private async withUpstreams(cwd: string, r: Partial<GitResult>, merge: GitMergeUpstream[]): Promise<Partial<GitResult>> {
    const up = await this.mergeUpstreams(cwd, merge);
    return { ...r, ...up, sync: { ...r.sync!, head_sha: up.head_sha } };
  }

  /**
   * Soft dependencies: merges each upstream task's submitted commit into the member branch, in
   * order. A commit already in HEAD (an earlier upstream contained it) is skipped, one the clone
   * does not have (force-pushed away) is reported absent, a conflicting merge is aborted.
   */
  private async mergeUpstreams(cwd: string, merge: GitMergeUpstream[]): Promise<{ head_sha: string; merged_upstreams: GitMergedUpstream[] }> {
    const merged_upstreams: GitMergedUpstream[] = [];
    for (const { sha } of merge) merged_upstreams.push({ sha, ...(await this.mergeUpstream(cwd, sha)) });
    return { head_sha: await this.head(cwd), merged_upstreams };
  }

  private async mergeUpstream(cwd: string, sha: string): Promise<Omit<GitMergedUpstream, "sha">> {
    if (!(await this.hasCommit(cwd, sha))) return { action: "absent" };
    if ((await this.git(cwd, ["merge-base", "--is-ancestor", sha, "HEAD"])).code === 0) return { action: "current" };
    const conflicts = await this.tryMerge(cwd, sha);
    return conflicts.length ? { action: "conflict", conflicts } : { action: "merged" };
  }

  /** Merges target into HEAD; a conflicting merge is aborted and its paths returned ([] when it merged). */
  private async tryMerge(cwd: string, target: string): Promise<string[]> {
    const merge = await this.git(cwd, [...SYNC_IDENTITY, "merge", "--no-edit", target]);
    if (merge.code === 0) return [];
    const conflicts = (await this.git(cwd, ["diff", "--name-only", "--diff-filter=U"])).stdout.split("\n").filter(Boolean);
    if (conflicts.length === 0) throw new JobError("dirty_conflict", `cannot merge ${target}`, merge.stderr);
    await this.git(cwd, ["merge", "--abort"]);
    return conflicts;
  }

  private async syncReview(cwd: string, target: string): Promise<Partial<GitResult>> {
    await this.mustGit(cwd, ["checkout", "--detach", target], `cannot check out ${target}`);
    return this.syncDone(cwd, "checkout");
  }

  /**
   * Review of a known commit: fetch again (bounded, before the deadline) until the shared clone
   * has it, check it out detached and verify HEAD. A commit that
   * never arrives, or a HEAD that is not it, fails the job (sha_mismatch with the actual HEAD):
   * the console must not hand the reviewer a tree that is not the work under review.
   */
  private async syncReviewSHA(cwd: string, s: GitSyncRequest, want: string, refetch: () => Promise<void>): Promise<Partial<GitResult>> {
    if (await this.dirty(cwd)) return this.syncDone(cwd, "dirty");
    const retries = this.o.reviewFetchRetries ?? 4;
    const step = this.o.reviewRetryMs ?? 2000;
    for (let i = 0; ; i++) {
      // The commit is here: review it, even when origin/<ref> moved on after the task was completed.
      if (await this.hasCommit(cwd, want)) break;
      const wait = step * (i + 1);
      const late = s.deadline !== undefined && Date.now() + wait > Date.parse(s.deadline);
      if (i >= retries || late) {
        throw new JobError("sha_mismatch", `commit ${want} of ${s.ref} not found after ${i + 1} fetch(es)`, "", { head_sha: await this.head(cwd) });
      }
      await new Promise((r) => setTimeout(r, wait));
      await refetch();
    }
    await this.mustGit(cwd, ["checkout", "--detach", want], `cannot check out ${want}`);
    const head = await this.head(cwd);
    if (head !== want) throw new JobError("sha_mismatch", `HEAD is ${head}, expected ${want}`, "", { head_sha: head });
    return this.syncDone(cwd, "checkout");
  }

  private async hasCommit(cwd: string, rev: string): Promise<boolean> {
    return (await this.git(cwd, ["cat-file", "-e", `${rev}^{commit}`])).code === 0;
  }

  /** A worktree last used for a review sits on a detached HEAD: back to the member's own branch. */
  private async onBranch(cwd: string, branch: string, target: string): Promise<void> {
    if ((await this.git(cwd, ["symbolic-ref", "--quiet", "--short", "HEAD"])).stdout.trim() === branch) return;
    const local = await this.git(cwd, ["rev-parse", "--verify", "--quiet", `refs/heads/${branch}`]);
    await this.mustGit(cwd, local.code === 0 ? ["checkout", branch, "--"] : ["checkout", "-b", branch, target, "--"], `cannot switch to ${branch}`);
  }

  private async syncMember(cwd: string, target: string): Promise<Partial<GitResult>> {
    if ((await this.count(cwd, `HEAD..${target}`)) === 0) return this.syncDone(cwd, "current");
    if ((await this.count(cwd, `${target}..HEAD`)) === 0) {
      await this.mustGit(cwd, ["merge", "--ff-only", target], `cannot fast-forward to ${target}`);
      return this.syncDone(cwd, "reset");
    }
    const conflicts = await this.tryMerge(cwd, target);
    return conflicts.length ? this.syncDone(cwd, "conflict", conflicts) : this.syncDone(cwd, "merged");
  }

  private async mustGit(cwd: string, args: string[], message: string): Promise<void> {
    const r = await this.git(cwd, args);
    if (r.code !== 0) throw new JobError("dirty_conflict", message, r.stderr);
  }

  private async syncDone(cwd: string, action: GitSyncResult["action"], conflicts?: string[]): Promise<Partial<GitResult>> {
    const head_sha = await this.head(cwd);
    return { head_sha, sync: { action, head_sha, ...(conflicts?.length ? { conflicts } : {}) } };
  }

  /** Tracked changes only: untracked files survive a reset and never block it. */
  private async dirty(cwd: string): Promise<boolean> {
    return (await this.git(cwd, ["status", "--porcelain", "--untracked-files=no"])).stdout.trim() !== "";
  }

  private async count(cwd: string, range: string): Promise<number> {
    return Number((await this.git(cwd, ["rev-list", "--count", range])).stdout.trim()) || 0;
  }

  private async prepareClone(b: GitPrepare): Promise<Partial<GitResult>> {
    const cwd = resolveInRoot(this.o.root, b.cwd);
    const cloned = await this.ensureClone(b.job_id, b.repo, cwd);
    if (!cloned && b.fetch !== false) await this.fetch(b.job_id, b.repo, cwd);
    await this.git(cwd, ["config", "core.hooksPath", this.o.platform.hooksDir]);
    await this.excludeNotes(cwd);
    if (cloned) await this.checkoutNew(cwd, b.branch, b.base);
    return { created: cloned, head_sha: await this.head(cwd) };
  }

  /**
   * Members keep working notes of long tasks in .agent-notes/ (shared-members.md §5.2): ignored
   * through the repository's info/exclude, which every worktree of a shared clone reads.
   */
  private async excludeNotes(repo: string): Promise<void> {
    const common = (await this.git(repo, ["rev-parse", "--git-common-dir"])).stdout.trim();
    if (!common) return;
    const file = join(resolve(repo, common), "info", "exclude");
    const text = existsSync(file) ? readFileSync(file, "utf8") : "";
    if (text.split("\n").includes(NOTES_DIR)) return;
    mkdirSync(dirname(file), { recursive: true });
    appendFileSync(file, `${text && !text.endsWith("\n") ? "\n" : ""}${NOTES_DIR}\n`);
  }

  /** First checkout of a fresh clone; one that fails is removed, or the next prepare would take it for a prepared one. */
  private async checkoutNew(cwd: string, branch: string, base?: string): Promise<void> {
    try {
      await this.checkoutBranch(cwd, branch, base);
    } catch (err) {
      rmSync(cwd, { recursive: true, force: true });
      throw err;
    }
  }

  private async checkoutBranch(cwd: string, branch: string, base?: string): Promise<void> {
    const start = await this.startPoint(cwd, branch, base);
    const r = await this.git(cwd, ["checkout", "-B", branch, start, "--"]);
    if (r.code !== 0) throw new JobError("dirty_conflict", `cannot check out ${branch}`, r.stderr);
  }

  /**
   * Where a new checkout starts: origin/<branch> when the branch already exists remotely, else
   * origin/<base>, else the commit base names. An empty remote or a missing start point (renamed,
   * deleted or unpushed) gets its own base_missing message so the console tells the user what to fix.
   */
  private async startPoint(repo: string, branch: string, base?: string): Promise<string> {
    if (await this.hasCommit(repo, `refs/remotes/origin/${branch}`)) return `origin/${branch}`;
    if (!(await this.hasRemoteBranch(repo))) throw new JobError("base_missing", "remote repository is empty (no branches pushed yet)");
    if (!base) throw new JobError("base_missing", "no start branch is configured for this repository");
    if (await this.hasCommit(repo, `refs/remotes/origin/${base}`)) return `origin/${base}`;
    if (COMMIT_BASE.test(base) && (await this.hasCommit(repo, base))) return base;
    throw new JobError("base_missing", `start point ${base} is neither a branch on the remote nor a commit on one of its branches (deleted, renamed or not pushed)`);
  }

  /** True when origin has at least one branch ref (ignoring any origin/HEAD symbolic ref). */
  private async hasRemoteBranch(repo: string): Promise<boolean> {
    const r = await this.git(repo, ["for-each-ref", "--count=2", "--format=%(refname)", "refs/remotes/origin/"]);
    return r.code === 0 && r.stdout.split(/\r?\n/).some((ref) => ref !== "" && ref !== "refs/remotes/origin/HEAD");
  }

  /** Clones from the mirror (no token), then points origin at the real remote for employees' own fetches. */
  private async ensureClone(jobId: string, repo: string, dir: string): Promise<boolean> {
    if (isGitDir(dir)) return false;
    if (existsSync(dir) && readdirSync(dir).length > 0) throw new JobError("not_a_repo", `${dir} exists and is not a git repository`);
    const mirror = await this.syncMirror(jobId, repo);
    const r = await run("git", ["clone", "--no-checkout", "--", mirror, dir], { env: gitEnv(), timeoutMs: 30 * 60_000 });
    if (r.code !== 0) throw new JobError("clone_failed", "git clone failed", r.stderr);
    await this.git(dir, ["remote", "set-url", "--", "origin", this.url(repo)]);
    await this.fromMirror(dir, mirror);
    return true;
  }

  private async fetch(jobId: string, repo: string, dir: string): Promise<void> {
    await this.fromMirror(dir, await this.syncMirror(jobId, repo));
  }

  /** Updates the shared clone's origin/* from the mirror; nothing secret is in this git's environment. */
  private async fromMirror(dir: string, mirror: string): Promise<void> {
    const r = await this.git(dir, ["fetch", "--prune", "--no-tags", "--", mirror, "+refs/heads/*:refs/remotes/origin/*"], 30 * 60_000);
    if (r.code !== 0) throw new JobError("fetch_failed", "git fetch failed", r.stderr);
  }

  /** Fetches the remote into the daemon-owned bare mirror (the only place a read token is used). */
  private async syncMirror(jobId: string, repo: string): Promise<string> {
    const mirror = this.mirrorOf(repo);
    if (!existsSync(join(mirror, "HEAD"))) {
      mkdirSync(this.o.mirrorDir, { recursive: true, mode: 0o700 });
      const init = await run("git", ["init", "--bare", "--quiet", mirror], { env: gitEnv() });
      if (init.code !== 0) throw new JobError("clone_failed", "cannot create the mirror", init.stderr);
    }
    const env = await this.credEnv(jobId, repo, "read");
    const r = await run("git", ["-C", mirror, "fetch", "--prune", "--no-tags", "--", this.url(repo), "+refs/heads/*:refs/heads/*"], { env, timeoutMs: 30 * 60_000 });
    if (r.code !== 0) throw new JobError("fetch_failed", "git fetch failed", r.stderr);
    return mirror;
  }

  private mirrorOf(repo: string): string {
    if (!/^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/.test(repo) || repo.split("/").some((p) => p === "." || p === "..")) {
      throw new JobError("not_a_repo", `bad repository name ${repo}`);
    }
    return join(this.o.mirrorDir, `${repo.replace("/", "__")}.git`);
  }

  /**
   * Copies the worktree's HEAD into the mirror, then pushes that commit from the mirror, so the
   * write token never meets the employee-writable config (remote URL, url.*.insteadOf, http.proxy…).
   */
  private async doPush(b: GitPush): Promise<Partial<GitResult>> {
    const cwd = this.repoDir(b.cwd);
    const target = `refs/heads/thread/${b.thread_no}/${b.employee}`;
    if (b.refspec !== `HEAD:${target}` || !isPushOwner(b.employee)) throw new JobError("refspec_not_allowed", `refspec must be HEAD:${target}`);
    const saved = b.commit_dirty ? await this.autosave(cwd, b.employee).catch((err) => this.autosaveFailed(b, err)) : 0;
    const autosaved = saved > 0 ? { autosaved: saved } : {};
    const mirror = this.mirrorOf(b.repo);
    if (!existsSync(join(mirror, "HEAD"))) await this.syncMirror(b.job_id, b.repo);
    const local = `refs/at-push/${b.thread_no}/${b.employee}`;
    const copy = await run("git", ["-C", mirror, "fetch", "--no-tags", "--no-write-fetch-head", "--", cwd, `+HEAD:${local}`], { env: gitEnv(), timeoutMs: 15 * 60_000 });
    if (copy.code !== 0) throw new JobError("not_a_repo", "cannot read the worktree's commits", copy.stderr);
    const sha = (await run("git", ["-C", mirror, "rev-parse", "--verify", `${local}^{commit}`], { env: gitEnv() })).stdout.trim();
    if (b.unchanged_against?.length && (await this.nothingNew(b, mirror, local))) return { head_sha: sha, unchanged: true, ...autosaved };
    const env = await this.credEnv(b.job_id, b.repo, "push");
    const lease = b.force_with_lease ? [`--force-with-lease=${target}:${b.force_with_lease}`] : [];
    const r = await run("git", ["-C", mirror, "push", "--no-verify", "--porcelain", ...lease, "--", this.url(b.repo), `${sha}:${target}`], { env, timeoutMs: 15 * 60_000 });
    if (r.code !== 0) throw new JobError(pushErrorCode(r), "git push failed", r.stderr + r.stdout);
    await this.git(cwd, ["update-ref", `refs/remotes/origin/thread/${b.thread_no}/${b.employee}`, sha]);
    return { head_sha: sha, log_tail: tail(r.stdout + r.stderr), ...autosaved };
  }

  /**
   * commit_dirty: everything uncommitted (untracked files too, .gitignore honoured) becomes one
   * platform commit on the current branch, as the checkout's configured identity, else the
   * employee's (gitIdentity). Returns how many files it committed (0: the tree was clean).
   */
  private async autosave(cwd: string, employee: string): Promise<number> {
    const add = await this.git(cwd, ["add", "-A"]);
    if (add.code !== 0) throw new JobError("dirty_conflict", "git add -A failed", add.stderr);
    const files = (await this.git(cwd, ["diff", "--cached", "--name-only", "-z"])).stdout.split("\0").filter(Boolean).length;
    if (files === 0) return 0;
    const configured = (await this.git(cwd, ["config", "user.email"])).stdout.trim() !== "";
    const env = configured ? {} : gitIdentity(employee);
    const c = await this.git(cwd, ["commit", "--no-verify", "-q", "-m", AUTOSAVE_MESSAGE], 10 * 60_000, env);
    if (c.code !== 0) throw new JobError("dirty_conflict", "cannot commit the uncommitted changes", c.stderr + c.stdout);
    return files;
  }

  /** A failed autosave does not stop the push of what was committed. */
  private autosaveFailed(b: GitPush, err: unknown): number {
    const why = err instanceof JobError ? `${err.message}: ${lastLine(err.log)}` : String(err);
    this.o.log.warn({ job_id: b.job_id, cwd: b.cwd, err: why }, "autosave before push failed");
    return 0;
  }

  /**
   * True when the checkout has no commit outside the given branches (thread branch, base): the
   * employee did not change this repository. The mirror is refreshed first so the branches are current;
   * branches that do not exist are ignored, and with none left the work counts as new.
   */
  private async nothingNew(b: GitPush, mirror: string, local: string): Promise<boolean> {
    await this.syncMirror(b.job_id, b.repo);
    const refs: string[] = [];
    for (const branch of b.unchanged_against ?? []) {
      const ref = `refs/heads/${branch}`;
      const ok = await run("git", ["-C", mirror, "rev-parse", "--verify", "--quiet", `${ref}^{commit}`], { env: gitEnv() });
      if (ok.code === 0) refs.push(ref);
    }
    if (refs.length === 0) return false;
    const r = await run("git", ["-C", mirror, "rev-list", "--count", local, "--not", ...refs], { env: gitEnv() });
    return r.code === 0 && Number(r.stdout.trim()) === 0;
  }

  private async doCleanup(b: GitCleanup): Promise<Partial<GitResult>> {
    const shared = resolveInRoot(this.o.root, b.shared);
    const removed: string[] = [];
    const kept: GitKeptPath[] = [];
    for (const path of b.paths) {
      const reason = await this.removeWorktree(shared, path, b);
      if (reason) kept.push({ path, reason });
      else removed.push(path);
    }
    if (isGitDir(shared)) await this.git(shared, ["worktree", "prune"]);
    if (b.remove_shared_if_empty && (await this.worktreeCount(shared)) <= 1) rmSync(shared, { recursive: true, force: true });
    return { removed, kept };
  }

  /** Returns a reason when the worktree is kept. */
  private async removeWorktree(shared: string, path: string, b: GitCleanup): Promise<string | null> {
    const abs = resolveInRoot(this.o.root, path);
    if (!existsSync(abs)) return null;
    const st = await this.checkoutStatus(abs);
    if (b.keep_unpushed && st.unpushed_commits > 0) return `${st.unpushed_commits} unpushed commit(s)`;
    if (b.keep_unpushed && st.dirty_files > 0) return `${st.dirty_files} uncommitted change(s)`;
    const r = await this.git(shared, ["worktree", "remove", "--force", abs]);
    if (r.code !== 0) rmSync(abs, { recursive: true, force: true });
    if (b.delete_local_branches && st.branch.startsWith("thread/")) await this.git(shared, ["branch", "-D", st.branch]);
    return null;
  }

  private async worktreeCount(shared: string): Promise<number> {
    if (!isGitDir(shared)) return 0;
    const r = await this.git(shared, ["worktree", "list", "--porcelain"]);
    return r.stdout.split("\n").filter((l) => l.startsWith("worktree ")).length;
  }

  private async checkoutStatus(cwd: string): Promise<NonNullable<GitResult["status"]>> {
    const branch = (await this.git(cwd, ["rev-parse", "--abbrev-ref", "HEAD"])).stdout.trim();
    const head_sha = await this.head(cwd);
    const dirty = (await this.git(cwd, ["status", "--porcelain"])).stdout.split("\n").filter(Boolean).length;
    const unpushed = Number((await this.git(cwd, ["rev-list", "--count", "HEAD", "--not", "--remotes"])).stdout.trim() || 0);
    const counts = await this.git(cwd, ["rev-list", "--left-right", "--count", `refs/remotes/origin/${branch}...HEAD`]);
    const [behind, ahead] = counts.code === 0 ? counts.stdout.trim().split(/\s+/).map(Number) : [0, unpushed];
    return { branch, head_sha, ahead: ahead ?? 0, behind: behind ?? 0, dirty_files: dirty, unpushed_commits: unpushed };
  }

  private repoDir(rel: string): string {
    const abs = resolveInRoot(this.o.root, rel);
    if (!isGitDir(abs)) throw new JobError("not_a_repo", `${rel} is not a git checkout`);
    return abs;
  }

  private async head(cwd: string): Promise<string> {
    return (await this.git(cwd, ["rev-parse", "HEAD"])).stdout.trim();
  }

  /** git inside a shared clone or worktree: untrusted config is neutralised, no token in the env. */
  private async git(cwd: string, args: string[], timeoutMs = 10 * 60_000, env: Record<string, string> = {}): Promise<RunResult> {
    const safe = await untrustedRepoArgs(cwd, this.o.platform.hooksDir);
    return run("git", [...safe, "-C", cwd, ...args], { env: gitEnv(env), timeoutMs });
  }

  private url(repo: string): string {
    return this.remotes.get(repo) ?? `${this.o.gitBaseUrl.replace(/\/$/, "")}/${repo}.git`;
  }

  private remember(repo: string, remote: string | undefined): void {
    if (!remote) return;
    if (!isSafeRemoteUrl(remote)) throw new JobError("not_a_repo", `remote URL not allowed: ${redact(remote)}`);
    this.remotes.set(repo, remote);
  }

  /**
   * The job's credential goes only into this one git child, never to disk: a token through
   * GIT_ASKPASS, a standalone SSH repository's key through the git-ssh wrapper (git-repos.md §5).
   */
  private async credEnv(jobId: string, repo: string, purpose: "read" | "push"): Promise<NodeJS.ProcessEnv> {
    const url = this.url(repo);
    const up = this.remotes.has(repo) ? upstreamOf(url) : null;
    if (up?.transport === "ssh") return this.sshEnv(jobId, repo, purpose, up);
    if (!/^https?:\/\//.test(url) || (url.startsWith("http://") && !up)) return gitEnv();
    // GitHub tokens are asked for github.com whatever gitBaseUrl is (a GitHub emulator in tests).
    const cred = await this.o.credential(jobId, repo, purpose, up?.host ?? "github.com", up?.path ?? `${repo}.git`).catch(() => null);
    if (!cred?.password) return gitEnv();
    return gitEnv({
      GIT_ASKPASS: this.o.platform.askpass, AT_GIT_USERNAME: cred.username, AT_GIT_PASSWORD: cred.password,
      GIT_CONFIG_COUNT: "1", GIT_CONFIG_KEY_0: "credential.helper", GIT_CONFIG_VALUE_0: "",
    });
  }

  private async sshEnv(jobId: string, repo: string, purpose: "read" | "push", up: { host: string; path: string }): Promise<NodeJS.ProcessEnv> {
    const cred = await this.o.credential(jobId, repo, purpose, up.host, up.path).catch(() => null);
    if (!cred?.sshKey || !this.o.gitSsh) return gitEnv();
    return gitEnv({ GIT_SSH_COMMAND: this.o.gitSsh, AT_GIT_SSH_KEY: cred.sshKey.private_key, AT_GIT_SSH_PUB: cred.sshKey.public_key, AT_GIT_SSH_KNOWN_HOSTS: cred.sshKey.known_hosts });
  }
}

function isGitDir(dir: string): boolean {
  return existsSync(join(dir, ".git"));
}

function pushErrorCode(r: RunResult): ErrorCode {
  const text = r.stderr + r.stdout;
  if (/workflow/i.test(text) && /permission|scope/i.test(text)) return "workflow_permission";
  if (/non-fast-forward|fetch first|\[rejected\]|stale info/i.test(text)) return "rejected_non_ff";
  if (/authentication failed|403|could not read username|permission denied/i.test(text)) return "auth_failed";
  return "rejected_non_ff";
}

function failure(jobId: string, err: unknown): GitResult {
  const e = err as Error & { code?: string; log?: string };
  const code = (err instanceof JobError ? err.code : e.code === "path_outside_root" ? "path_outside_root" : undefined) as ErrorCode | undefined;
  const extra = err instanceof JobError ? err.extra : {};
  const reason = e.log ? lastLine(e.log) : "";
  const error = reason ? `${e.message}: ${reason}` : e.message;
  return { ...extra, job_id: jobId, ok: false, ...(code ? { error_code: code } : {}), error, ...(e.log ? { log_tail: tail(e.log) } : {}) };
}

/** git's own reason (its last fatal:/error: line, e.g. "fatal: unable to access …"), redacted and clipped. */
function lastLine(log: string): string {
  const lines = log.split("\n").map((l) => l.trim()).filter(Boolean);
  const line = lines.filter((l) => /^(fatal|error):/.test(l)).pop() ?? lines.pop() ?? "";
  return redact(line.length > 300 ? `${line.slice(0, 300)}…` : line);
}

function tail(text: string): string {
  return redact(text.length > LOG_TAIL ? text.slice(-LOG_TAIL) : text);
}

/** Polls until busy() turns false; false when it is still busy after timeoutMs. */
export async function waitIdle(busy: () => boolean, timeoutMs: number, stepMs = 200): Promise<boolean> {
  for (let waited = 0; busy(); waited += stepMs) {
    if (waited >= timeoutMs) return false;
    await new Promise((r) => setTimeout(r, stepMs));
  }
  return true;
}
