package scheduler

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// NamedBusyAfter is how long a ready task named to a busy member waits before the sweep moves it to
// its role's pool, when another member of the role is free (#113 P10).
const NamedBusyAfter = 5 * time.Minute

// poolBusyNamed moves to the role's pool every plain named task (the lead's or a member's; not a
// meeting, group, bound, reserved or platform task: those name their member on purpose) ready for
// NamedBusyAfter whose member is busy while a peer of the role is free, and tells the lead. It
// returns the tasks it moved ("thread/id"): the unclaimed sweep leaves them to the next pass.
func (s *Scheduler) poolBusyNamed(ctx context.Context) map[string]bool {
	var rows []overdueTask
	err := store.Raw(ctx, s.core.Pool, `SELECT t.conversation_id, t.id, th.project_id
		FROM at_tasks t JOIN at_threads th ON th.id = t.thread_id
		WHERE t.status = 'pending' AND `+core.TaskReady+` AND t.ready_at <= $1 AND `+core.ClaimingThread+`
		AND t.assignee <> '' AND t.assignee <> t.role AND t.kind <> 'meeting' AND t.task_group = ''
		AND t.reserved_for = '' AND t.created_by <> 'platform' AND NOT `+core.BoundSQL+` AND `+core.NamedActive+`
		ORDER BY t.ready_at, t.created_at`, time.Now().Add(-NamedBusyAfter)).Scan(&rows).Error
	if err != nil {
		s.log.Warn("busy named sweep", "err", err)
		return nil
	}
	pooled := map[string]bool{}
	for _, r := range rows {
		if moved, err := s.poolIfBusy(ctx, r); err != nil {
			s.log.Warn("pool busy named task", "thread_id", r.ConversationID, "task_id", r.ID, "err", err)
		} else if moved {
			pooled[r.ConversationID+"/"+r.ID] = true
		}
	}
	return pooled
}

func (s *Scheduler) poolIfBusy(ctx context.Context, r overdueTask) (bool, error) {
	moved := false
	err := s.core.InTx(ctx, func(tx *core.Tx) error {
		if err := core.LockProject(ctx, tx, r.ProjectID); err != nil {
			return err
		}
		th, err := core.ThreadByID(ctx, tx, r.ConversationID)
		if err != nil || !th.Active() {
			return ignoreMissing(err)
		}
		task, err := core.TryLockTask(ctx, tx, r.ConversationID, r.ID)
		if err != nil || task.Status != "pending" || !Named(task) || !roleAllowed(th, task, task.Role) {
			return ignoreMissing(err)
		}
		m, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, task.Assignee)
		if err != nil {
			return ignoreMissing(err)
		}
		state, busy := s.memberBusyWhere(ctx, tx, th, m)
		free, _ := s.rolePeerSummary(ctx, tx, th, task.Role, m.Name)
		if !busy || len(free) == 0 {
			return nil
		}
		if task, err = core.UpdateTask(ctx, tx, task, map[string]any{"assignee": task.Role}); err != nil {
			return err
		}
		if err := tx.EmitTask(ctx, task); err != nil {
			return err
		}
		s.kickAfter(tx, th.ProjectID)
		moved = true
		text := fmt.Sprintf("[Task %s · 点名转岗位队列] %s 点名给 %s，已就绪 %s：%s %s，同岗位 %s 空闲。任务已转入 %s 岗位队列，由空闲成员领取。如必须由 %s 做：等他空闲后再点名派（他忙且同岗位有人空闲时，点名任务满 5 分钟会再次转入队列）。",
			task.ID, task.ID, m.Name, formatWait(time.Since(*task.ReadyAt)), m.Name, state, strings.Join(free, "、"), task.Role, m.Name)
		return s.leadNote(ctx, tx, th, text, map[string]any{"pooled_task": task.ID}, core.EventFromText(text))
	})
	return moved && err == nil, err
}
