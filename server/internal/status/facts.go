package status

import (
	"context"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// facts loads the persisted facts and merges the in-memory activity.
func (e *Engine) facts(ctx context.Context, tx *core.Tx, emp core.Employee, a activity) (Facts, core.Task, error) {
	f := Facts{Claiming: a.claimTask != "", ToolCat: a.toolCat, ToolSub: a.toolSub, Turn: a.turn,
		Waking: time.Now().Before(a.wakeUntil)}
	sess, err := core.LiveSession(ctx, tx, emp.ID)
	switch {
	case err == nil:
		f.Broken = sess.State == "crashed"
		f.Queued = sess.State == "queued"
		f.Turn = f.Turn || sess.State == "turn_running"
		f.Waking = f.Waking || sess.State == "opening"
		f.NodeOffline = sess.NodeID != nil && !e.online(*sess.NodeID)
	case err != core.ErrNotFound:
		return f, core.Task{}, err
	default:
		h, err := core.HoldOf(ctx, tx, emp.ID)
		if err != nil && err != core.ErrNotFound {
			return f, core.Task{}, err
		}
		f.Held = h.Reason
		if err == nil && f.Held == "" {
			f.Held = "没有能运行它的节点"
		}
	}
	hands, err := core.RaisedHands(ctx, tx, emp.ProjectID, emp.WorkThreadID(), emp.Name)
	if err != nil {
		return f, core.Task{}, err
	}
	f.RaisedHand = hands > 0
	task, waiting, err := currentWork(ctx, tx, emp)
	f.Waiting = waiting
	if f.ToolCat == "platform" {
		f.ToolCat = ""
	}
	return f, task, err
}

// currentWork returns the employee's current task and whether it is waiting on others: a claimed
// or running task never is, even when a dependency it started on went back to rework (soft
// dependencies, p9 §3): the member keeps working on it.
func currentWork(ctx context.Context, tx *core.Tx, emp core.Employee) (core.Task, bool, error) {
	task, err := core.CurrentTaskOf(ctx, tx, emp)
	if err == nil {
		return task, false, nil
	}
	if err != core.ErrNotFound {
		return core.Task{}, false, err
	}
	if emp.WorkThreadID() == nil {
		return core.Task{}, false, nil
	}
	var n int64
	err = tx.Gorm(ctx).Model(&core.Task{}).Where(`thread_id = ? AND claimed_by = ? AND status IN ('review','decision','merging')
		AND EXISTS (SELECT 1 FROM at_threads th WHERE th.id = at_tasks.thread_id AND th.status NOT IN ('done','failed','archived'))`,
		*emp.WorkThreadID(), emp.Name).Count(&n).Error
	return core.Task{}, n > 0, err
}
