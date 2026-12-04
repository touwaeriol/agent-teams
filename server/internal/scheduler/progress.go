package scheduler

import (
	"context"
	"fmt"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// A thread moves on only while something drives it: once its lead's turn ends with nothing left
// to drive it, nothing would look at it again (#94, #112 P2). The check runs on that event, never
// on a timer.

// LeadTurnEnded runs in the transaction of a lead's turn_ended, after the delivery engine's: the
// checks of a thread its lead stopped working on.
func (s *Scheduler) LeadTurnEnded(ctx context.Context, tx *core.Tx, threadID string) error {
	if stall, err := s.noteStall(ctx, tx, threadID); err != nil || stall {
		return err // a stalled thread has its note: no parallelism note on top
	}
	return s.CheckParallel(ctx, tx, threadID)
}

// driving (on thread th) holds when something moves the thread on without its lead: a claimed or
// running task, or a pending one ready to claim; a merge on its way; a session in a turn; a
// wake-up to come; an open card; a usage limit to reset. A pending task that waits counts through
// its upstream, which is itself live, ready, or stuck where the note names it (blocked, waiting
// for enqueue_merge). A task in review whose gates passed and a blocked task wait for the lead.
const driving = `(EXISTS (SELECT 1 FROM at_tasks t WHERE t.conversation_id = th.id
		AND (t.status IN ('claimed','running') OR t.status = 'pending' AND ` + core.TaskReady + `))
	OR EXISTS (SELECT 1 FROM at_merge_queue mq WHERE mq.thread_id = th.id AND mq.status IN ('queued','merging','ci_running'))
	OR EXISTS (SELECT 1 FROM at_agent_sessions a WHERE a.thread_id = th.id AND a.state <> 'closed' AND a.in_turn)
	OR EXISTS (SELECT 1 FROM at_schedules sc WHERE sc.thread_id = th.id AND sc.status = 'active' AND sc.enabled
		AND sc.next_run_at > now())
	OR EXISTS (SELECT 1 FROM at_questions q WHERE q.thread_id = th.id AND q.status = 'open')
	OR EXISTS (SELECT 1 FROM at_rate_limit_waits w WHERE w.thread_id = th.id))`

// stalled (thread $1) holds for a running team thread nobody drives (driving). An end on its way,
// an archived project and a thread without any task yet (the lead still talks with the user) are
// no stall.
const stalled = `SELECT EXISTS (SELECT 1 FROM at_threads th JOIN at_projects p ON p.id = th.project_id
	WHERE th.id = ? AND th.status = 'running' AND th.done_pending_at IS NULL AND NOT p.archived
	AND EXISTS (SELECT 1 FROM at_tasks k WHERE k.conversation_id = th.id) AND NOT ` + driving + `)`

// noteStall tells the lead of a stalled thread what waits for it, once per stall
// (orchestrator.ClaimTurnStall: the next note waits for a user message or a task, merge or CI
// event). It reports whether the thread is stalled, noted now or before.
func (s *Scheduler) noteStall(ctx context.Context, tx *core.Tx, threadID string) (bool, error) {
	var stall bool
	if err := tx.Gorm(ctx).Raw(stalled, threadID).Scan(&stall).Error; err != nil || !stall {
		return false, err
	}
	th, err := core.ThreadByID(ctx, tx, threadID)
	if err != nil || th.Solo() {
		return false, ignoreMissing(err) // a session's employee idles while it waits for the user
	}
	if claimed, err := orchestrator.ClaimTurnStall(ctx, tx, threadID); err != nil || !claimed {
		return true, err
	}
	text, title, err := stallNote(ctx, tx, th)
	if err != nil {
		return true, err
	}
	return true, s.leadNote(ctx, tx, th, text, map[string]any{"stalled": true}, core.SystemEvent{Type: core.EventCheck, Title: title})
}

const (
	stallHead = "（平台）讨论串现在没有任何东西在推进：没有进行中或可领取的任务，合并队列是空的，没有成员在工作，" +
		"也没有定时唤醒、待回答的卡片或限速等待。下一步："
	wrapHead  = "（平台）收尾提醒：讨论串的小任务都已结束，现在没有任何东西在推进。下一步："
	stallTail = "\n用户说过会自己关闭这个讨论串的话，不用回复这条提醒。同一段停滞只提醒一次。"
)

// stallNote is the stalled note and its event title: what waits for the lead, or, when every
// task is over, how to wrap the thread up.
func stallNote(ctx context.Context, q core.DB, th core.Thread) (string, string, error) {
	live, err := pluck(ctx, q, `SELECT id FROM at_tasks WHERE conversation_id = ? AND status NOT IN ('done','failed','cancelled') LIMIT 1`, th.ID)
	if err != nil {
		return "", "", err
	}
	steps, err := stallSteps(ctx, q, th)
	if err != nil {
		return "", "", err
	}
	head, title := stallHead, "没有东西在推进"
	if len(live) == 0 {
		head, title = wrapHead, "收尾提醒"
	}
	var b strings.Builder
	b.WriteString(head)
	for _, step := range steps {
		b.WriteString("\n- " + step)
	}
	b.WriteString(stallTail)
	return b.String(), title, nil
}

// stallStep is a query listing what waits (first column) and how the note says it.
type stallStep struct {
	query string
	say   func(items []string) string
}

// nextSteps run on the thread (? = its id); a step shows only when its query lists something.
var nextSteps = []stallStep{
	{`SELECT id FROM at_tasks WHERE conversation_id = ? AND status = 'blocked' ORDER BY substring(id from 2)::int`,
		func(ids []string) string {
			return fmt.Sprintf("任务 %s 是 blocked：看清原因，处理后重新派发（assign_task），或者 cancel_task。", strings.Join(ids, "、"))
		}},
	{`SELECT x.id FROM at_tasks x WHERE x.conversation_id = ? AND x.status = 'review' AND NOT EXISTS (SELECT 1 FROM at_tasks g
		WHERE g.conversation_id = x.conversation_id AND g.parent = x.id AND g.kind IN ('review','decision')
		AND g.status NOT IN ('done','failed','cancelled')) ORDER BY substring(x.id from 2)::int`,
		func(ids []string) string {
			return fmt.Sprintf("%s 审查已通过，等你 enqueue_merge。", strings.Join(ids, "、"))
		}},
	{`SELECT title FROM at_main_tasks WHERE thread_id = ? AND status IN ('todo','doing') ORDER BY pos`,
		func(titles []string) string {
			return fmt.Sprintf("计划里还有没做完的主任务「%s」：派任务推进（assign_task），或者用 update_plan 更新状态。", strings.Join(titles, "」「"))
		}},
	{`SELECT th.id FROM at_threads th WHERE th.id = ? AND th.pr_number IS NULL AND EXISTS (SELECT 1 FROM at_tasks x
		WHERE x.conversation_id = th.id AND x.status = 'done' AND x.merged IS NOT NULL AND x.merged NOT IN ('{}'::jsonb, 'null'::jsonb))`,
		func([]string) string {
			return "已有改动合进了讨论串分支，但还没有 PR：确认没有别的工作后调用 open_pr。"
		}},
}

// stallSteps suggests the lead's next steps from the thread's state, and in any case finishing
// or asking the user.
func stallSteps(ctx context.Context, q core.DB, th core.Thread) ([]string, error) {
	var steps []string
	for _, st := range nextSteps {
		items, err := pluck(ctx, q, st.query, th.ID)
		if err != nil {
			return nil, err
		}
		if len(items) > 0 {
			steps = append(steps, st.say(items))
		}
	}
	return append(steps, "工作都完成了：调用 finish(summary) 收尾。", "在等用户决定或回复：用 ask_user 问一次，然后等待。"), nil
}

// pluck lists the first column of a query.
func pluck(ctx context.Context, q core.DB, query string, args ...any) ([]string, error) {
	var out []string
	err := q.Gorm(ctx).Raw(query, args...).Scan(&out).Error
	return out, err
}
