package delivery

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// DefaultStallGrace is how long a lead may stay stopped with the plan open and nothing to wake it
// before it is reminded, and again before the coordinator is told. A lead whose session still runs
// background tasks is not stalled (phase bg_tasks): its runtime wakes it when they end.
const DefaultStallGrace = 10 * time.Minute

// stallNudge reminds a lead that stopped with the plan open (stallTx).
const stallNudge = "（平台）[Thread #%d · 停住了] 你这一回合已经结束，但计划还没完成（%d/%d），也没有任何会叫醒你的东西" +
	"（子代理、后台任务、定时唤醒、等 CI 的合并、待答卡片）。" +
	"如果在等 CI、部署等外部结果，请用后台任务（run_in_background）等，结束时会自动叫醒你，或者用 schedule_create 设定时唤醒后再结束回合；如果在等用户决定，请用 ask_user 发卡片，不要只在文字里问；否则继续推进下一步。"

// stalledLead tells the coordinator (a subthread's parent lead) that a reminded lead did not move.
const stalledLead = "讨论串 #%d 的组长停下了：计划还没完成（%d/%d），平台提醒过它继续，又过了 %d 分钟仍然没有动静，" +
	"也没有会叫醒它的东西。请催组长（message_thread）或决定下一步。"

// stallTick looks at the running threads with an open plan (or a stall mark to clear): see stallTx.
func (e *Engine) stallTick(ctx context.Context) {
	var ids []string
	err := e.core.Pool.Gorm(ctx).Table("at_threads").Where(`status = 'running' AND (stall_nudged_at IS NOT NULL
		OR EXISTS (SELECT 1 FROM at_main_tasks m WHERE m.thread_id = at_threads.id AND m.status <> 'done'))`).Pluck("id", &ids).Error
	if err != nil {
		e.log.Warn("stall tick", "err", err)
		return
	}
	for _, id := range ids {
		err := e.core.InTx(ctx, func(tx *core.Tx) error {
			t, err := core.LockThread(ctx, tx, id)
			if err != nil {
				return ignoreMissing(err)
			}
			return e.stallTx(ctx, tx, t)
		})
		if err != nil {
			e.log.Warn("stall step", "thread_id", id, "err", err)
		}
	}
}

// stallTx keeps a thread (locked) from stopping silently: when its lead's turn ended with the
// plan open and nothing that would wake it (ThreadPhase.Stalls), the lead is reminded once after
// StallGrace (stall_nudged_at) and, still stalled a grace period later, the coordinator is told
// once and the thread waits on the user (stalled_at). Nothing is done while the lead is in a turn;
// the marks are cleared once the thread no longer stalls (and the told mark at the lead's next
// turn end, LeadTurnEnded).
func (e *Engine) stallTx(ctx context.Context, tx *core.Tx, t core.Thread) error {
	if early, err := e.nudgeEarly(ctx, tx, t); err != nil || early {
		return err
	}
	v, err := e.core.ThreadViewOf(ctx, tx, t)
	if err != nil {
		return err
	}
	switch p := core.PhaseOf(v); {
	case p.ID == "working": // the lead (or someone) is at it: look again after
		return nil
	case !p.Stalls():
		return e.clearStall(ctx, tx, t)
	}
	since, err := e.leadIdleSince(ctx, tx, t)
	if err != nil || e.now().Sub(since) < e.stallGrace() {
		return err
	}
	c := v.Counts
	switch {
	case t.StallNudgedAt == nil:
		if err := e.markStall(ctx, tx, t, "stall_nudged_at"); err != nil {
			return err
		}
		return e.orch.NotifyLead(ctx, tx, t, fmt.Sprintf(stallNudge, t.No, c.MainDone, c.MainTotal))
	case t.StalledAt != nil || e.now().Sub(*t.StallNudgedAt) < e.stallGrace():
		return nil
	}
	if err := e.markStall(ctx, tx, t, "stalled_at"); err != nil {
		return err
	}
	mins := max(int(e.stallGrace()/time.Minute), 1)
	return e.orch.ReportUp(ctx, tx, t, "组长停住了", fmt.Sprintf(stalledLead, t.No, c.MainDone, c.MainTotal, mins))
}

func (e *Engine) markStall(ctx context.Context, tx *core.Tx, t core.Thread, col string) error {
	if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{col: gorm.Expr("now()")}); err != nil {
		return err
	}
	return tx.EmitThread(ctx, t.ID)
}

// clearStall drops a thread's stall marks.
func (e *Engine) clearStall(ctx context.Context, tx *core.Tx, t core.Thread) error {
	if t.StallNudgedAt == nil && t.StalledAt == nil {
		return nil
	}
	if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{"stall_nudged_at": nil, "stalled_at": nil}); err != nil {
		return err
	}
	return tx.EmitThread(ctx, t.ID)
}

// leadIdleSince is when the lead's session was last active (its turn's end); the thread's last
// change when the lead has no live session.
func (e *Engine) leadIdleSince(ctx context.Context, q core.DB, t core.Thread) (time.Time, error) {
	s, err := e.leadSession(ctx, q, t)
	if errors.Is(err, core.ErrNotFound) || (err == nil && s.LastActiveAt == nil) {
		return t.UpdatedAt, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return *s.LastActiveAt, nil
}

func (e *Engine) stallGrace() time.Duration {
	if e.StallGrace <= 0 {
		return DefaultStallGrace
	}
	return e.StallGrace
}
