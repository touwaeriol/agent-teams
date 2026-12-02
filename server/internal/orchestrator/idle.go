package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The idle watch is the periodic form of the reconnect's stall check (wakeStalledThreads): a
// running thread nobody pushes on (#94: gaps of hours after a lead turn ended with nothing left
// to wait for) gets one note to its lead, on the same stalled_note_at mark and debounce.

// idleQuiet (on thread t) is when the thread last saw a message or an event.
const idleQuiet = `GREATEST(
	COALESCE((SELECT m.created_at FROM at_messages m WHERE m.conversation_id = t.id ORDER BY m.id DESC LIMIT 1), t.created_at),
	COALESCE((SELECT ev.created_at FROM at_events ev WHERE ev.thread_id = t.id ORDER BY ev.id DESC LIMIT 1), t.created_at))`

// idleSolo (on thread t): the thread is a Solo session's (core.Thread.Solo), which gets no stalled note.
const idleSolo = `t.roles_snapshot @> '[{"tier":"lead","solo":true}]'::jsonb`

// idleWhere (on thread t) holds when the thread was quiet for idleFor, but not for longer than
// within (a thread abandoned long ago is not woken by the first round after a deploy), is no Solo
// session's and may get a stalled note (stalledArmed). It adds to stalledIdle what a thread that only waits would still have: an open task, a merge on its way, a session in a turn, a wake-up or reminder
// to come, a usage limit to reset, an end that is due, an archived project.
func idleWhere(idleFor, within time.Duration) string {
	return stalledIdle + `
	AND NOT ` + idleSolo + `
	AND t.done_pending_at IS NULL
	AND (t.remind_at IS NULL OR t.remind_at <= now())
	AND EXISTS (SELECT 1 FROM at_projects p WHERE p.id = t.project_id AND NOT p.archived)
	AND NOT EXISTS (SELECT 1 FROM at_tasks k WHERE k.conversation_id = t.id AND k.status IN ('pending','claimed','running'))
	AND NOT EXISTS (SELECT 1 FROM at_merge_queue mq WHERE mq.thread_id = t.id AND mq.status IN ('queued','merging','ci_running'))
	AND NOT EXISTS (SELECT 1 FROM at_agent_sessions a3 WHERE a3.thread_id = t.id AND a3.state <> 'closed' AND a3.in_turn)
	AND NOT EXISTS (SELECT 1 FROM at_schedules s WHERE s.thread_id = t.id AND s.status = 'active' AND s.enabled
		AND s.next_run_at > now())
	AND NOT EXISTS (SELECT 1 FROM at_rate_limit_waits w WHERE w.thread_id = t.id)
	AND ` + idleQuiet + fmt.Sprintf(` < now() - interval '%d seconds'`, int(idleFor.Seconds())) +
		` AND ` + idleQuiet + fmt.Sprintf(` > now() - interval '%d seconds'`, int(within.Seconds())) + ` AND ` + stalledArmed
}

// WakeIdleThreads notes the lead of every thread idle for idleFor but active within (idleWhere), once per stall, and
// says how many it noted. warm runs before each thread's transaction (the note may open the
// lead's session: no network call under the project lock).
func (o *Orchestrator) WakeIdleThreads(ctx context.Context, idleFor, within time.Duration, warm func(ctx context.Context, threadID string)) (int, error) {
	armed := idleWhere(idleFor, within)
	ids, err := firstColumn(ctx, o.core.Pool, `SELECT t.id FROM at_threads t WHERE `+armed)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		warm(ctx, id)
		err := o.core.InTx(ctx, func(tx *core.Tx) error {
			sent, err := o.noteStalled(ctx, tx, id, armed, func(t core.Thread) (string, map[string]any) {
				return o.idleNote(ctx, tx, t)
			})
			if sent {
				n++
			}
			return err
		})
		if err != nil {
			o.log.Warn("idle thread note", "thread_id", id, "err", err)
		}
	}
	return n, nil
}

// idleNote tells the lead how long its thread has been idle and what may be next.
func (o *Orchestrator) idleNote(ctx context.Context, q core.DB, t core.Thread) (string, map[string]any) {
	var since time.Time
	if err := store.QueryRow(ctx, q, `SELECT `+idleQuiet+` FROM at_threads t WHERE t.id = $1`, t.ID).Scan(&since); err != nil {
		since = time.Now()
	}
	mins := max(1, int(time.Since(since)/time.Minute))
	var b strings.Builder
	fmt.Fprintf(&b, "（平台）讨论串已经停了 %d 分钟：没有进行中或待领取的任务，合并队列是空的，没有成员在工作，"+
		"也没有定时唤醒或待回答的卡片。可能的下一步：", mins)
	for _, s := range idleSteps(ctx, q, t) {
		b.WriteString("\n- " + s)
	}
	b.WriteString("\n什么都不需要做（比如在等用户自己验收或关闭）就不用回复这条提醒。同一段空转只提醒一次，有新动静后重新计时。")
	return b.String(), map[string]any{"idle_minutes": mins}
}

// idleSteps suggests the lead's next steps from the thread's state: blocked tasks, plan steps
// left, commits without a PR, and in any case finishing or asking the user.
func idleSteps(ctx context.Context, q core.DB, t core.Thread) []string {
	var steps []string
	if ids := pluck(ctx, q, `SELECT id FROM at_tasks WHERE conversation_id = $1 AND status = 'blocked' ORDER BY created_at`, t.ID); len(ids) > 0 {
		steps = append(steps, fmt.Sprintf("任务 %s 是 blocked：看清原因，处理后重新派发（assign_task），或者 cancel_task。", strings.Join(ids, "、")))
	}
	if left := pluck(ctx, q, `SELECT title FROM at_main_tasks WHERE thread_id = $1 AND status IN ('todo','doing') ORDER BY pos`, t.ID); len(left) > 0 {
		steps = append(steps, fmt.Sprintf("计划里还有没做完的主任务「%s」：派任务推进（assign_task），或者用 update_plan 更新状态。", strings.Join(left, "」「")))
	}
	if t.PRNumber == nil && len(pluck(ctx, q, `SELECT id FROM at_tasks WHERE conversation_id = $1 AND status = 'done'
		AND merged IS NOT NULL AND merged NOT IN ('{}'::jsonb, 'null'::jsonb) LIMIT 1`, t.ID)) > 0 {
		steps = append(steps, "已有改动合进了讨论串分支，但还没有 PR：确认没有别的工作后调用 open_pr。")
	}
	return append(steps, "工作都完成了：调用 finish(summary) 收尾。", "在等用户决定或回复：用 ask_user 问一次，然后等待。")
}

// pluck lists the first column of a query ([] on error: the note only suggests).
func pluck(ctx context.Context, q core.DB, query string, args ...any) []string {
	out, err := firstColumn(ctx, q, query, args...)
	if err != nil {
		return nil
	}
	return out
}
