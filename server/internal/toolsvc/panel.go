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

// Panel branches (#93 §4.2, §4.3): the tool side. assign_task(target_branch) and a meeting's
// landing check and record the panel branch; drop_group gives a group up.

// PanelSide is the Panels a meeting's end uses: the scheduler's panel branches.
func (s *Service) PanelSide() Panels { return panelSide{s} }

type panelSide struct{ s *Service }

// LandingBranch records the panel branch before the landing task is assigned, so the group rules
// let a candidate's author land it.
func (p panelSide) LandingBranch(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) (string, error) {
	return p.s.sched.LandingPanel(ctx, tx, th, m)
}

func (panelSide) Landing(context.Context, *core.Tx, core.Thread, core.Meeting, core.Task) error {
	return nil
}

// Drop gives up the meeting's groups as drop_group does: the other meetings on them and their
// unfinished tasks are cancelled first, then the empty absorb is recorded; a refusal undoes the
// cancellations too (the meeting still ends, the lead is told).
func (p panelSide) Drop(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) error {
	groups, err := scheduler.RefGroups(ctx, tx, m)
	if err != nil || len(groups) == 0 {
		return err
	}
	reason := "会议 " + m.ID + " 决定都不采纳（synth=none）"
	return tx.Savepoint(ctx, func(sub *core.Tx) error {
		if _, err := p.s.cancelGroupMeetings(ctx, sub, th, groups, m.ID, reason); err != nil {
			return err
		}
		if _, err := p.s.cancelGroupTasks(ctx, sub, th, groups, reason); err != nil {
			return err
		}
		_, err := p.s.sched.DropPanel(ctx, sub, th, m.ID, groups)
		return err
	})
}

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

// dropGroup gives up a group, or the groups of a meeting (§4.3): the meetings waiting on them are
// cancelled first (so cancelling the tasks does not convene them), then the groups' unfinished
// tasks and the tasks waiting on those; the candidates already pushed are absorbed without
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
	meetings, err := s.cancelGroupMeetings(ctx, tx, t, groups, name, reason)
	if err != nil {
		return Result{}, err
	}
	cancelled, err := s.cancelGroupTasks(ctx, tx, t, groups, reason)
	if err != nil {
		return Result{}, err
	}
	absorbing, err := s.sched.DropPanel(ctx, tx, t, name, groups)
	if err != nil {
		return Result{}, err
	}
	text := fmt.Sprintf("dropped %s: cancelled meetings [%s], tasks [%s]", strings.Join(groups, ", "), strings.Join(meetings, ", "),
		strings.Join(cancelled, ", "))
	if absorbing {
		text += "; the unfinished tasks on its panel branch are cancelled, the pushed candidates are absorbed without changes (panel branch, then the merge queue)"
	}
	return okText(text), nil
}

// dropTarget is the panel name and the groups drop_group gives up.
func (s *Service) dropTarget(ctx context.Context, tx *core.Tx, t core.Thread, in protocol.DropGroupInput) (string, []string, error) {
	switch {
	case in.Group != nil && in.MeetingID != nil, in.Group == nil && in.MeetingID == nil:
		return "", nil, refuse("give group or meeting_id (one of them)")
	case in.Group != nil:
		g := string(*in.Group)
		if ts, err := core.GroupTasks(ctx, tx, t.ID, []string{g}); err != nil || len(ts) == 0 {
			return "", nil, cmp.Or(err, refuse("thread #%d has no group %s", t.No, g))
		}
		return g, []string{g}, nil
	}
	m, err := core.MeetingByID(ctx, tx, t.ID, string(*in.MeetingID))
	if err != nil {
		return "", nil, refuse("thread #%d has no meeting %s", t.No, *in.MeetingID)
	}
	groups, err := scheduler.RefGroups(ctx, tx, m)
	if err == nil && len(groups) == 0 {
		err = refuse("meeting %s refers to no group's candidates", m.ID)
	}
	return m.ID, groups, err
}

// cancelGroupMeetings cancels the live meetings that wait on or refer to the groups' tasks (or
// are the meeting given up).
func (s *Service) cancelGroupMeetings(ctx context.Context, tx *core.Tx, t core.Thread, groups []string, name, reason string) ([]string, error) {
	tasks, err := core.GroupTasks(ctx, tx, t.ID, groups)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(tasks))
	for i, x := range tasks {
		ids[i] = x.ID
	}
	all, err := core.ThreadMeetings(ctx, tx, t.ID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range all {
		if !m.Live() || (m.ID != name && !refersTo(m, ids)) {
			continue
		}
		th, locked, err := s.lockMeeting(ctx, tx, t.ID, m.ID)
		if err != nil {
			return out, err
		}
		if !locked.Live() {
			continue
		}
		if err := s.cancelMeeting(ctx, tx, th, locked, reason); err != nil {
			return out, err
		}
		out = append(out, m.ID)
	}
	return out, nil
}

func refersTo(m core.Meeting, ids []string) bool {
	return slices.ContainsFunc(m.WaitFor, func(id string) bool { return slices.Contains(ids, id) }) ||
		slices.ContainsFunc(m.Refs, func(r core.MeetingRef) bool { return slices.Contains(ids, r.Task) })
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
