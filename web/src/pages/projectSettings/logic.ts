// 项目设置 dialog helpers (pure): lead timeouts, usage rows.
import { $t } from "@/i18n";
import type { ProjectUpdate, ProjectUsage, ProjectView, RoleView } from "@/api/views";
import type { RepoRef } from "@/components/app/repo/repo";
import type { AgentPick } from "@/lib/agentPick";
import { personName } from "@/lib/people";

export const LEAD_TIMEOUTS = [60, 120, 300, 600];

export function leadTimeoutLabel(seconds: number): string {
  return seconds % 60 === 0 ? $t("{n} 分钟", { n: seconds / 60 }) : $t("{seconds} 秒", { seconds });
}

export function repoRefs(project: Pick<ProjectView, "repos">): RepoRef[] {
  return (project.repos ?? []).map((r) => ({ repo: r.repo, git_connection_id: r.git_connection_id ?? null, ...(r.git_repo_id ? { git_repo_id: r.git_repo_id } : {}), ...(r.base_branch ? { base_branch: r.base_branch } : {}) }));
}

/** Text-box commit rule: unchanged → nothing; a required field left empty → put the saved value back. */
export function inlineCommit(text: string, saved: string, required: boolean): { save?: string; reset?: boolean } {
  if (text === saved) return {};
  if (required && !text.trim()) return { reset: true };
  return { save: text };
}

type Tokens = { input: number; output: number; cache_read: number; cache_write: number };
export type UsageRow = { key: string; name: string; cost: number; tokens: Tokens };

/** Input tokens include cache reads and writes. */
export const inputTokens = (t: Tokens): number => t.input + t.cache_read + t.cache_write;

/** The observer's sessions count as this employee without a thread (core.ObserverHandle). */
const OBSERVER = "observer";

const minus = (a: Tokens, b: Tokens): Tokens => ({
  input: Math.max(0, a.input - b.input),
  output: Math.max(0, a.output - b.output),
  cache_read: Math.max(0, a.cache_read - b.cache_read),
  cache_write: Math.max(0, a.cache_write - b.cache_write),
});

/** The server counts the observer in the row without a thread: it gets a row of its own here, once it has run. */
export function threadRows(u: Pick<ProjectUsage, "by_thread"> & Partial<Pick<ProjectUsage, "observer">>): UsageRow[] {
  const seen = u.observer?.turns ? u.observer : undefined; // an older server sends none
  const rows = (u.by_thread ?? []).flatMap((t): UsageRow[] => {
    if (t.thread_no) return [{ key: String(t.thread_no), name: `#${t.thread_no} ${t.title}`, cost: t.cost_usd, tokens: t.tokens }];
    const row = { key: "c", name: $t("项目统筹"), cost: t.cost_usd, tokens: t.tokens };
    if (!seen) return [row];
    const own = { ...row, cost: Math.max(0, t.cost_usd - seen.cost_usd), tokens: minus(t.tokens, seen.tokens) };
    return inputTokens(own.tokens) + own.tokens.output > 0 ? [own] : [];
  });
  return seen ? [...rows, { key: OBSERVER, name: $t("观察员"), cost: seen.cost_usd, tokens: seen.tokens }] : rows;
}

export function employeeRows(u: Pick<ProjectUsage, "by_employee">): UsageRow[] {
  const nameOf = (employee: string, no: number | null) => (no ? `${employee} · #${no}` : employee === OBSERVER ? $t("观察员") : personName(employee));
  return (u.by_employee ?? []).map((e) => ({ key: `${e.thread_no ?? "c"}-${e.employee}`, name: nameOf(e.employee, e.thread_no), cost: e.cost_usd, tokens: e.tokens }));
}

/**
 * The project as a change leaves it, shown before the server answers. The goal, the instructions and the repositories
 * have their own 保存 and wait for the answer: a refused save must leave their draft as it was typed.
 */
export function withUpdate(p: ProjectView, u: ProjectUpdate): ProjectView {
  const { goal: _goal, context: _context, repos: _repos, delivery, coordinator_pick, lead_pick, ...rest } = u;
  const { gates, ci, ...ways } = delivery ?? {};
  return {
    ...p,
    ...rest,
    delivery: { ...p.delivery, ...ways, gates: { ...p.delivery.gates, ...gates }, ci: { ...p.delivery.ci, ...ci } },
    coordinator_pick: { ...p.coordinator_pick, ...(coordinator_pick as Partial<AgentPick>) },
    lead_pick: { ...p.lead_pick, ...(lead_pick as Partial<AgentPick>) },
  };
}

/** The member roles a project can leave out (the coordinator and the lead are always there). */
export const memberRoles = <R extends Pick<RoleView, "tier">>(roles: R[]): R[] => roles.filter((r) => r.tier === "member");

/** roles_disabled after switching one role; roles that are gone are dropped (the server refuses them). */
export function toggleRoleOff(off: string[], role: string, on: boolean, known: string[]): string[] {
  const kept = off.filter((r) => r !== role && known.includes(r));
  return on ? kept : [...kept, role];
}
