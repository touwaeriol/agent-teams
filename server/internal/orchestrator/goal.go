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
// thread is for; nothing when it still says was. The lead is told of the goal it goes by (GoalWas),
// so not of one changed back before it heard. A paused or queued thread does not start working for
// it, and a lead no node can run is not woken: the note then waits for the next message the lead
// gets (withGoal). A session has no goal.
func (o *Orchestrator) UserChangedGoal(ctx context.Context, tx *core.Tx, t core.Thread, was string) error {
	if t.Solo() || t.GoalOrTitle() == was {
		return nil
	}
	lead, err := core.Lead(ctx, tx, t.ID)
	if err != nil {
		return ignoreMissing(err)
	}
	note := func(from string) *core.NewMessage {
		return core.EventRecord(t.ID, goalNote(t, from), core.SystemEvent{Type: core.EventNotice, Title: goalTitle},
			map[string]any{"to": lead.Name, core.GoalUnseenMeta: "", core.GoalWasMeta: was})
	}
	known, err := core.GoalWas(ctx, tx, t.ID, t.GoalOrTitle(), was)
	if err != nil {
		return err
	}
	if t.Active() && known != "" {
		err := tx.Savepoint(ctx, func(sub *core.Tx) error {
			// No text of its own: withGoal writes it from this note and those that waited.
			_, err := o.Deliver(ctx, sub, lead, Delivery{Kind: "system", Priority: "next", Record: note(known)})
			return err
		})
		if !errors.Is(err, ErrNoNode) {
			return err
		}
	}
	_, err = o.insertEmit(ctx, tx, lead, note(was))
	return err
}

// withGoal appends the thread's goal to a delivery to its lead while a change of it waits.
func (o *Orchestrator) withGoal(ctx context.Context, tx *core.Tx, e core.Employee, msgID, text string) (string, error) {
	if e.Tier != "lead" || e.Spec.Solo || e.WorkThreadID() == nil {
		return text, nil
	}
	t, err := core.ThreadByID(ctx, tx, *e.WorkThreadID())
	if err != nil {
		return text, err
	}
	was, err := core.GoalWas(ctx, tx, t.ID, t.GoalOrTitle(), t.GoalOrTitle())
	if err != nil || was == "" {
		return text, err
	}
	if text != "" {
		text += "\n\n"
	}
	return text + goalNote(t, was), core.CarryGoal(ctx, tx, t.ID, msgID, t.GoalOrTitle(), was)
}

// threadGoalSection is what the thread is for in its lead's prompt when the session opens ("" when
// its title says it, and for sub-agents and sessions).
func threadGoalSection(e core.Employee, t *core.Thread) string {
	if t == nil || t.Goal == "" || e.Tier != "lead" || e.IsRun() || e.Spec.Solo {
		return ""
	}
	return "## Thread goal (as of now; the user can change it, and you are told when they do)\n" + t.Goal
}
