package observer

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// problem is something a rule found; Key names it in the project (stable while it lasts). Titles
// carry no counts or durations: a finding keeps the words it was raised with.
type problem struct {
	ProjectID string
	ThreadID  *string
	Key       string
	Title     msg.Text
	Detail    any // a msg.Text, or somebody's own words (a string)
}

func (p problem) finding() core.NewFinding {
	n := core.NewFinding{ProjectID: p.ProjectID, ThreadID: p.ThreadID, Source: core.FindingFromRule, DedupeKey: p.Key, Words: core.Words{TitleText: &p.Title}}
	if t, ok := p.Detail.(msg.Text); ok {
		n.Words.DetailText = &t
	} else {
		n.Detail = fmt.Sprint(p.Detail)
	}
	return n
}

// hit is a thread a rule's query found; GroupID and GroupName are what stopped it (its node).
type hit struct {
	ProjectID string
	ThreadID  string
	No        int
	Title     string
	GroupID   string
	GroupName string
}

func (h hit) name() msg.Text { return taskName(h.No, h.Title) }

func taskName(no int, title string) msg.Text {
	return msg.T("#{no}「{title}」", "no", no, "title", title)
}

// hitCols and watched are the head of every rule's query: threads t of the watched projects p.
const (
	hitCols = `SELECT DISTINCT t.project_id, t.id AS thread_id, t.no, t.title`
	watched = ` JOIN at_projects p ON p.id = t.project_id AND NOT p.archived AND p.kind <> 'session' `
)

// CheckRules raises what the rules find in every project and resolves what they no longer find.
func (e *Engine) CheckRules(ctx context.Context) (string, error) {
	found, err := e.scan(ctx)
	if err != nil {
		return "", err
	}
	owners, err := e.ruleProjects(ctx, found)
	if err != nil {
		return "", err
	}
	raised, resolved := 0, int64(0)
	for id, owner := range owners {
		mine := slices.DeleteFunc(slices.Clone(found), func(p problem) bool { return p.ProjectID != id })
		up, gone, err := e.settleRules(ctx, id, owner, mine)
		if err != nil {
			e.log.Warn("observer rules", "project_id", id, "err", err)
			continue
		}
		raised, resolved = raised+up, resolved+gone
	}
	if raised == 0 && resolved == 0 {
		return "", nil
	}
	return fmt.Sprintf("新提醒 %d 条，消失 %d 条", raised, resolved), nil
}

// ruleProjects are the unarchived projects to settle with their owners: those with a problem and
// those with a rule finding that has not ended, ignored ones included.
func (e *Engine) ruleProjects(ctx context.Context, found []problem) (map[string]string, error) {
	ids := store.TextArray{}
	for _, p := range found {
		ids = append(ids, p.ProjectID)
	}
	var rows []struct{ ID, UserID string }
	err := store.Raw(ctx, e.core.Pool, `SELECT p.id, p.user_id FROM at_projects p WHERE NOT p.archived AND (p.id = ANY($1)
		OR EXISTS (SELECT 1 FROM at_observer_findings f WHERE f.project_id = p.id AND f.source = 'rule' AND f.status <> 'resolved'))`, ids).
		Scan(&rows).Error
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.ID] = r.UserID
	}
	return out, err
}

func (e *Engine) settleRules(ctx context.Context, projectID, owner string, found []problem) (raised int, resolved int64, err error) {
	err = e.core.InTx(ctx, func(tx *core.Tx) error {
		raised = 0
		var threads []string
		for _, p := range found {
			if p.ThreadID != nil {
				threads = append(threads, *p.ThreadID)
			}
		}
		if err := core.LockThreads(ctx, tx, "id = ANY(?)", store.TextArray(threads)); err != nil {
			return err
		}
		if err := core.LockProject(ctx, tx, projectID); err != nil {
			return err
		}
		keys := make([]string, len(found))
		for i, p := range found {
			keys[i] = p.Key
			up, err := e.raise(ctx, tx, owner, p.finding())
			if err != nil {
				return err
			}
			if up {
				raised++
			}
		}
		if resolved, err = core.ResolveFindings(ctx, tx, projectID, core.FindingFromRule, keys); err != nil {
			return err
		}
		if raised == 0 && resolved == 0 {
			return nil
		}
		return tx.EmitObserver(ctx, projectID)
	})
	return raised, resolved, err
}

// scan runs every rule. A thread its node or quota stopped is not reported as idle too.
func (e *Engine) scan(ctx context.Context) ([]problem, error) {
	now, l := e.Now(), e.Limits
	offline, err := e.offline(ctx, now.Add(-l.NodeOffline))
	if err != nil {
		return nil, err
	}
	quota, err := e.hits(ctx, hitCols+`, 'quota' AS group_id FROM at_rate_limit_waits w JOIN at_threads t ON t.id = w.thread_id`+watched+
		`WHERE t.status = 'paused' AND w.created_at < $1`, now.Add(-l.Quota))
	if err != nil {
		return nil, err
	}
	stopped := map[string]bool{}
	for _, h := range slices.Concat(offline, quota) {
		stopped[h.ThreadID] = true
	}
	out := grouped(offline, func(first hit, tasks any) problem {
		return problem{Key: "node:" + first.GroupID, Title: msg.T("节点「{node}」离线，上面有任务停着", "node", first.GroupName),
			Detail: msg.T("停着的任务：{tasks}。节点重新连上后会接着做", "tasks", tasks)}
	})
	out = append(out, grouped(quota, func(_ hit, tasks any) problem {
		return problem{Key: "quota", Title: msg.T("额度用完，有任务一直暂停着"),
			Detail: msg.T("暂停的任务：{tasks}。等额度重置，或者换一个有额度的节点", "tasks", tasks)}
	})...)
	for _, r := range e.threadRules(now) {
		list, err := e.hits(ctx, r.query, r.args...)
		if err != nil {
			return nil, err
		}
		for _, h := range list {
			if r.key != "idle" || !stopped[h.ThreadID] {
				out = append(out, problem{ProjectID: h.ProjectID, ThreadID: &h.ThreadID, Key: r.key + ":" + h.ThreadID,
					Title: msg.T(r.title, "task", h.name()), Detail: msg.T(r.detail)})
			}
		}
	}
	waiting, err := e.waiting(ctx, now.Add(-l.Waiting))
	return append(out, waiting...), err
}

// threadRule finds threads with a problem of their own; title (of {task}) and detail are message keys.
type threadRule struct {
	key, title, detail, query string
	args                      []any
}

// threadRules leaves out what the lead was already reminded of (stall_nudged_at, finish_nudged_at:
// delivery's stall and finish reminders) and what waits on purpose (a scheduled wake-up).
func (e *Engine) threadRules(now time.Time) []threadRule {
	const running = ` FROM at_threads t` + watched + `WHERE t.status = 'running' AND t.stall_nudged_at IS NULL AND t.finish_nudged_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM at_schedules s WHERE s.thread_id = t.id AND s.status = 'active' AND s.enabled) `
	const steps = `EXISTS (SELECT 1 FROM at_main_tasks m WHERE m.thread_id = t.id)`
	return []threadRule{
		{key: "idle", title: msg.K("任务 {task}很久没有推进"), detail: msg.K("进行中，但一直没有新的动静"),
			query: hitCols + running + `AND ` + steps + ` AND GREATEST(COALESCE(t.status_since, t.started_at, t.created_at),
				(SELECT m.created_at FROM at_messages m WHERE m.conversation_id = t.id ORDER BY m.id DESC LIMIT 1),
				(SELECT max(a.last_active_at) FROM at_agent_sessions a WHERE a.thread_id = t.id)) < $1`,
			args: []any{now.Add(-e.Limits.Idle)}},
		{key: "no_steps", title: msg.K("任务 {task}一直没有步骤"), detail: msg.K("已经在进行，但组长还没列出要做的步骤，看不出进度"),
			query: hitCols + running + `AND NOT ` + steps + ` AND COALESCE(t.started_at, t.created_at) < $1`,
			args:  []any{now.Add(-e.Limits.NoSteps)}},
		{key: "ci", title: msg.K("任务 {task}的 CI 反复失败"), detail: msg.K("最近几次提交的 CI 都没有通过"),
			query: hitCols + ` FROM at_threads t` + watched + `JOIN LATERAL (SELECT bool_and(failed) AS failing, count(*) AS n, max(at) AS at
				FROM (SELECT bool_or(c.conclusion IN ('failure', 'timed_out')) AS failed, max(c.updated_at) AS at FROM at_ci_runs c
					WHERE c.thread_id = t.id AND c.status = 'completed' GROUP BY c.sha ORDER BY 2 DESC LIMIT $1) shas) ci ON TRUE
				WHERE t.status IN ('running', 'waiting', 'review') AND ci.failing AND ci.n >= $1 AND ci.at > $2`,
			args: []any{e.Limits.CIFails, now.Add(-e.Limits.CIRecent)}},
	}
}

func (e *Engine) hits(ctx context.Context, query string, args ...any) ([]hit, error) {
	var out []hit
	return out, store.Raw(ctx, e.core.Pool, query+` ORDER BY 1, 3`, args...).Scan(&out).Error
}

// offline are the going threads whose lead or a working run has its session on a node that has been
// away since before.
func (e *Engine) offline(ctx context.Context, before time.Time) ([]hit, error) {
	list, err := e.hits(ctx, hitCols+`, n.id AS group_id, n.name AS group_name FROM at_agent_sessions a JOIN at_nodes n ON n.id = a.node_id
		JOIN at_threads t ON t.id = a.thread_id`+watched+`WHERE a.state <> 'closed' AND t.status IN ('running', 'waiting')
		AND (a.run_id IS NULL OR a.run_id IN (SELECT r.id FROM at_agent_runs r WHERE r.thread_id = t.id AND r.status = ANY($2)))
		AND n.last_seen_at < $1`, before, store.TextArray(core.RunOpen))
	return slices.DeleteFunc(list, func(h hit) bool { return e.orch.NodeOnline(h.GroupID) }), err // last_seen_at stands still on a quiet link
}

// grouped makes one problem of the hits of a project with the same group.
func grouped(hits []hit, name func(first hit, tasks any) problem) []problem {
	var out []problem
	for i, h := range hits {
		same := func(o hit) bool { return o.ProjectID == h.ProjectID && o.GroupID == h.GroupID }
		if slices.IndexFunc(hits, same) != i {
			continue
		}
		var tasks []any
		for _, o := range hits {
			if same(o) {
				tasks = append(tasks, o.name())
			}
		}
		p := name(h, listed(msg.K("{list}、{item}"), tasks))
		p.ProjectID = h.ProjectID
		out = append(out, p)
	}
	return out
}

// longWaits are the kinds of waiting items the user may have forgotten; the others are the
// platform's own reminders.
var longWaits = []string{core.WaitQuestion, core.WaitApproval, core.WaitAcceptance, core.WaitAIRequest, core.WaitMilestones}

// waiting is one problem for each thread (or coordinator) with something waiting on the user since before.
func (e *Engine) waiting(ctx context.Context, before time.Time) ([]problem, error) {
	users, err := store.Strings(ctx, e.core.Pool, `SELECT DISTINCT user_id FROM at_projects WHERE NOT archived AND kind <> 'session'`)
	if err != nil {
		return nil, err
	}
	sessions, err := store.Strings(ctx, e.core.Pool, `SELECT id FROM at_projects WHERE kind = 'session'`)
	if err != nil {
		return nil, err
	}
	var out []problem
	for _, u := range users {
		items, err := core.WaitingItems(ctx, e.core.Pool, u, "")
		if err != nil {
			return nil, err
		}
		items = slices.DeleteFunc(items, func(it core.WaitingItem) bool {
			return !slices.Contains(longWaits, it.Kind) || !it.At.Before(before) || slices.Contains(sessions, it.ProjectID)
		})
		out = append(out, waitingProblems(items)...)
	}
	return out, nil
}

// waitingProblems goes from the oldest item: it names its thread's problem, so once it is settled (or
// ignored) the next one that waits too long is a new problem.
func waitingProblems(items []core.WaitingItem) []problem {
	var out []problem
	var what [][]any       // what waits in each of them
	at := map[string]int{} // conversation → its problem
	for _, it := range slices.Backward(items) {
		i, ok := at[it.ConversationID]
		if !ok {
			title := msg.T("统筹那里有事一直等你处理")
			if it.ThreadNo != nil {
				title = msg.T("任务 {task}一直等你处理", "task", taskName(*it.ThreadNo, it.ThreadTitle))
			}
			i = len(out)
			at[it.ConversationID] = i
			out = append(out, problem{ProjectID: it.ProjectID, ThreadID: it.ThreadID, Key: "waiting:" + it.ID, Title: title})
			what = append(what, nil)
		}
		what[i] = append(what[i], waitsFor(it))
	}
	for i := range out {
		out[i].Detail = listed(msg.K("{list}；{item}"), what[i])
	}
	return out
}

func waitsFor(it core.WaitingItem) any {
	if it.TitleText != nil {
		return *it.TitleText
	}
	return clip(it.Title, 80)
}

const maxListed = 5

// listed joins items (messages, or somebody's own words) with key, the first ones when there are many.
func listed(key string, items []any) any {
	if len(items) > maxListed {
		items = append(slices.Clone(items[:maxListed]), "…")
	}
	list := items[0]
	for _, it := range items[1:] {
		list = msg.T(key, "list", list, "item", it)
	}
	return list
}

func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}
