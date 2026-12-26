package orchestrator

import (
	"context"
	"errors"
	"fmt"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

const goalTitle = "用户改了任务目标"

// goalNote tells the lead that t is for something else now than was.
func goalNote(t core.Thread, was string) string {
	now := t.Goal
	if now == "" {
		now = t.Title + "（用户清空了单独写的目标，恢复用任务标题）"
	}
	return fmt.Sprintf("（平台）%s。\n新目标：%s\n原目标：%s\n请对照新目标检查计划和正在跑的子代理，需要时调整；新目标和原来的需求有冲突，就用 ask_user 问用户。", goalTitle, now, was)
}

// UserChangedGoal tells the lead of t (locked, with its new goal) that the user changed what the
// thread is for; nothing when it still says was. A paused or queued thread does not start working
// for it, and a lead no node can run is not woken: the note then goes along with the next message
// the lead gets (withGoal). A session has no goal.
func (o *Orchestrator) UserChangedGoal(ctx context.Context, tx *core.Tx, t core.Thread, was string) error {
	if t.Solo() || t.GoalOrTitle() == was {
		return nil
	}
	lead, err := core.Lead(ctx, tx, t.ID)
	if err != nil {
		return ignoreMissing(err)
	}
	text := goalNote(t, was)
	ev := core.SystemEvent{Type: core.EventNotice, Title: goalTitle}
	if t.Active() {
		err := tx.Savepoint(ctx, func(sub *core.Tx) error {
			_, err := o.Deliver(ctx, sub, lead, Delivery{Text: text, Kind: "system", Priority: "next", Event: &ev})
			return err
		})
		if !errors.Is(err, ErrNoNode) {
			return err
		}
	}
	_, err = o.insertEmit(ctx, tx, lead, core.EventRecord(t.ID, text, ev,
		map[string]any{"to": lead.Name, core.GoalUnseenMeta: "", core.GoalWasMeta: was}))
	return err
}

// withGoal appends the thread's goal to a delivery to its lead when the user changed it since the
// lead last knew.
func (o *Orchestrator) withGoal(ctx context.Context, tx *core.Tx, e core.Employee, msgID, text string) (string, error) {
	if e.Tier != "lead" || e.Spec.Solo || e.WorkThreadID() == nil {
		return text, nil
	}
	was, err := core.CarryGoal(ctx, tx, *e.WorkThreadID(), msgID)
	if err != nil || was == "" {
		return text, err
	}
	t, err := core.ThreadByID(ctx, tx, *e.WorkThreadID())
	if err != nil || t.GoalOrTitle() == was {
		return text, err // changed back meanwhile
	}
	return text + "\n\n" + goalNote(t, was), nil
}

// threadGoalSection is what the thread is for in its lead's prompt when the session opens ("" when
// its title says it, and for sub-agents and sessions).
func threadGoalSection(e core.Employee, t *core.Thread) string {
	if t == nil || t.Goal == "" || e.Tier != "lead" || e.IsRun() || e.Spec.Solo {
		return ""
	}
	return "## Thread goal (as of now; the user can change it, and you are told when they do)\n" + t.Goal
}
