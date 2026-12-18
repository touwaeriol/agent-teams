package status

import (
	"context"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// facts loads the persisted facts and merges the in-memory activity.
func (e *Engine) facts(ctx context.Context, tx *core.Tx, emp core.Employee, a activity) (Facts, error) {
	f := Facts{ToolCat: a.toolCat, ToolSub: a.toolSub, Turn: a.turn,
		Waking: time.Now().Before(a.wakeUntil)}
	sess, err := core.LiveSession(ctx, tx, emp.ID)
	switch {
	case err == nil:
		f.Broken = sess.State == "crashed"
		f.Queued = sess.State == "queued"
		if f.Queued {
			f.QueueNote = a.queueNote
		}
		f.Turn = f.Turn || sess.State == "turn_running"
		f.Waking = f.Waking || sess.State == "opening"
		f.NodeOffline = sess.NodeID != nil && !e.online(*sess.NodeID)
	case err != core.ErrNotFound:
		return f, err
	default:
		h, err := core.HoldOf(ctx, tx, emp.ID)
		if err != nil && err != core.ErrNotFound {
			return f, err
		}
		f.Held = h.Reason
		if err == nil && f.Held == "" {
			f.Held = "没有能运行它的节点"
		}
	}
	hands, err := core.RaisedHands(ctx, tx, emp.ProjectID, emp.WorkThreadID(), emp.Name)
	if err != nil {
		return f, err
	}
	f.RaisedHand = hands > 0
	if f.ToolCat == "platform" {
		f.ToolCat = ""
	}
	return f, nil
}
