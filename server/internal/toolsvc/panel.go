package toolsvc

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/scheduler"
)

// Panel branches (#93 §4.2, §4.3): the tool side. assign_task(target_branch) checks and records
// the panel branch; drop_group gives a group up.

// checkTarget checks and records the panel branch of an assign_task(target_branch) before the
// task is assigned (the group rules then see its groups): a landing is work (or a fix) outside
// any group.
func (s *Service) checkTarget(ctx context.Context, tx *core.Tx, t core.Thread, branch, kind, group string) error {
	switch {
	case branch == "":
		return nil
	case group != "":
		return fmt.Errorf("%w：落地任务（target_branch）不能同时带 group", scheduler.ErrPanel)
	case kind != "work" && kind != "fix":
		return fmt.Errorf("%w：target_branch 只用于 work 或 fix 任务", scheduler.ErrPanel)
	}
	_, err := s.sched.EnsurePanel(ctx, tx, t, branch)
	return err
}

// dropGroup gives up a group (§4.3): its unfinished tasks and the tasks waiting on those are
// cancelled; the candidates already pushed are absorbed without
// content (after the commit). Calling it again retries the absorb.
func (s *Service) dropGroup(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.DropGroupInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	name, groups, err := s.dropTarget(ctx, tx, t, in)
	if err != nil {
		return Result{}, err
	}
	reason := "drop_group：" + cmp.Or(deref(in.Reason), "组长放弃了这组候选")
	cancelled, err := s.cancelGroupTasks(ctx, tx, t, groups, reason)
	if err != nil {
		return Result{}, err
	}
	absorbing, err := s.sched.DropPanel(ctx, tx, t, name, groups)
	if err != nil {
		return Result{}, err
	}
	text := fmt.Sprintf("dropped %s: cancelled tasks [%s]", strings.Join(groups, ", "), strings.Join(cancelled, ", "))
	if absorbing {
		text += "; the unfinished tasks on its panel branch are cancelled, the pushed candidates are absorbed without changes (panel branch, then the merge queue)"
	}
	return okText(text), nil
}

// dropTarget is the panel name and the groups drop_group gives up.
func (s *Service) dropTarget(ctx context.Context, tx *core.Tx, t core.Thread, in protocol.DropGroupInput) (string, []string, error) {
	g := string(*in.Group)
	if ts, err := core.GroupTasks(ctx, tx, t.ID, []string{g}); err != nil || len(ts) == 0 {
		return "", nil, cmp.Or(err, refuse("thread #%d has no group %s", t.No, g))
	}
	return g, []string{g}, nil
}

// cancelGroupTasks cancels the groups' unfinished tasks and, transitively, the unfinished tasks
// waiting on a task cancelled here (a review of a dropped candidate).
func (s *Service) cancelGroupTasks(ctx context.Context, tx *core.Tx, t core.Thread, groups []string, reason string) ([]string, error) {
	return s.sched.CancelWith(ctx, tx, t, func(x core.Task) bool { return slices.Contains(groups, x.Group) }, reason)
}

// landThenComplete is complete_task of a landing task once its push reported (§4.2 step 4, §4.5):
// the absorption check and the fast-forward of the panel branch run outside any transaction; a
// refusal answers the call and leaves the task as it was, else the task is completed.
func (s *Service) landThenComplete(ctx context.Context, meta map[string]any, out scheduler.Outcome) {
	mirrored := s.deliv.MirrorPanel(ctx, str(meta["thread_id"]), str(meta["task_id"]), out.Pushed)
	err := s.core.InTx(ctx, func(tx *core.Tx) error {
		if mirrored != nil {
			return s.Complete(ctx, tx, str(meta["session_id"]), str(meta["call_id"]), failure(mirrored))
		}
		return s.completeWith(ctx, tx, meta, out)
	})
	if err != nil {
		s.log.Warn("landing complete", "task_id", str(meta["task_id"]), "err", err)
	}
}
