package scheduler

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// Panel branches (#93 §4.2, §4.3): the database side. A task with target_branch works on
// panel/<n>/<meeting or group>; the row is inserted (not ready) in the transaction that assigns
// the first such task, and the delivery engine creates the branch after the commit
// (SettlePanels), so the task is claimable only once the branch exists.

// ErrPanel refuses a target_branch or a drop the panel rules forbid (an ErrGroupRule).
var ErrPanel = fmt.Errorf("%w：汇总分支", ErrGroupRule)

// EnsurePanel returns the panel branch a task works on (assign_task target_branch, a meeting's
// landing), inserting its row when it is new: the
// branch names a meeting of the thread that ended, or one of its groups, with a code candidate;
// its groups belong to no other unfinished panel branch; a merged or dropped branch takes no more
// tasks.
func (s *Scheduler) EnsurePanel(ctx context.Context, tx *core.Tx, th core.Thread, branch string) (core.Panel, error) {
	name, err := panelName(th, branch)
	if err != nil {
		return core.Panel{}, err
	}
	if err := core.LockPanels(ctx, tx, th.ID); err != nil {
		return core.Panel{}, err
	}
	p, err := core.PanelByBranch(ctx, tx, th.ID, branch)
	switch {
	case err == nil && p.Ended():
		return p, endedPanel(p, branch)
	case err == nil:
		return p, nil
	case !errors.Is(err, core.ErrNotFound):
		return p, err
	}
	meetingID, groups, err := s.panelGroups(ctx, tx, th, name)
	if err != nil {
		return p, err
	}
	other, ok, err := core.AnyPanelOf(ctx, tx, th.ID, groups)
	switch {
	case err != nil:
		return p, err
	case ok && other.Ended():
		return p, endedPanel(other, strings.Join(groups, "、"))
	case ok:
		return p, fmt.Errorf("%w：%s 已经在 %s 里（未合并）：落地任务请用 target_branch=%s；要放弃用 drop_group",
			ErrPanel, strings.Join(groups, "、"), other.Branch, other.Branch)
	}
	p, err = core.InsertPanel(ctx, tx, core.Panel{ConversationID: th.ID, Branch: branch, MeetingID: meetingID, Groups: groups})
	if err == nil {
		s.settleAfter(tx, th.ID)
	}
	return p, err
}

// endedPanel refuses what a merged or dropped panel branch already ended (the group names cannot
// be used again).
func endedPanel(p core.Panel, what string) error {
	word := map[string]string{core.PanelMerged: "合并", core.PanelDropped: "放弃"}[p.State]
	if what == p.Branch {
		return fmt.Errorf("%w：%s 已%s，不能再在上面派任务", ErrPanel, p.Branch, word)
	}
	return fmt.Errorf("%w：%s 已随 %s %s，组名不能再用", ErrPanel, what, p.Branch, word)
}

// panelName is the meeting id or group name of a panel branch of the thread.
func panelName(th core.Thread, branch string) (string, error) {
	name, ok := strings.CutPrefix(branch, "panel/"+strconv.Itoa(th.No)+"/")
	if !ok || name == "" {
		return "", fmt.Errorf("%w：%s 不是本讨论串的汇总分支（应为 panel/%d/<会议号或组名>）", ErrPanel, branch, th.No)
	}
	return name, nil
}

// panelGroups are the groups a panel branch of a meeting (the groups of the candidates in its
// refs) or of a group absorbs, checked to hold a code candidate.
func (s *Scheduler) panelGroups(ctx context.Context, tx *core.Tx, th core.Thread, name string) (string, []string, error) {
	meetingID, groups := "", []string{name}
	if meetingName.MatchString(name) {
		m, err := core.MeetingByID(ctx, tx, th.ID, name)
		if err != nil {
			return "", nil, fmt.Errorf("%w：本讨论串没有会议 %s", ErrPanel, name)
		}
		if m.Live() {
			return "", nil, fmt.Errorf("%w：会议 %s 还没结束（%s）", ErrPanel, name, m.State)
		}
		if groups, err = RefGroups(ctx, tx, m); err != nil {
			return "", nil, err
		}
		meetingID = m.ID
	}
	workers, err := core.GroupWorkers(ctx, tx, th.ID, groups)
	if err != nil {
		return "", nil, err
	}
	if len(groups) == 0 || len(workers) == 0 || !s.orch.HasRepo(ctx, th.ProjectID) {
		return "", nil, fmt.Errorf("%w：%s 没有代码候选；非代码结果用 publish_file 落地", ErrPanel, name)
	}
	return meetingID, groups, nil
}

// RefGroups are the groups of the candidates a meeting refers to.
func RefGroups(ctx context.Context, q core.DB, m core.Meeting) ([]string, error) {
	var out []string
	for _, r := range m.Refs {
		if r.Task == "" {
			continue
		}
		t, err := core.TaskByID(ctx, q, m.ConversationID, r.Task)
		if err != nil {
			return nil, ignoreMissing(err)
		}
		if core.GroupWork(t) && !slices.Contains(out, t.Group) {
			out = append(out, t.Group)
		}
	}
	return out, nil
}

// PanelBranchOf is the panel branch a meeting's landing lands on ("" when it has no code
// candidate: nothing to land on a branch).
func (s *Scheduler) PanelBranchOf(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) (string, error) {
	_, _, err := s.panelGroups(ctx, tx, th, m.ID)
	if errors.Is(err, ErrPanel) {
		return "", nil
	}
	return fmt.Sprintf("panel/%d/%s", th.No, m.ID), err
}

// DropPanel records the empty absorb of groups (drop_group, end_meeting synth=none): the open
// panel branch that absorbs them, else a new one named name, becomes dropped with its absorb
// pending. A branch that absorbs more groups than these is refused; groups without a code
// candidate need none (false).
func (s *Scheduler) DropPanel(ctx context.Context, tx *core.Tx, th core.Thread, name string, groups []string) (bool, error) {
	workers, err := core.GroupWorkers(ctx, tx, th.ID, groups)
	if err != nil || len(workers) == 0 || !s.orch.HasRepo(ctx, th.ProjectID) {
		return false, err
	}
	if err := core.LockPanels(ctx, tx, th.ID); err != nil {
		return false, err
	}
	p, ok, err := core.PanelOf(ctx, tx, th.ID, groups)
	if err != nil {
		return false, err
	}
	if !ok {
		branch := fmt.Sprintf("panel/%d/%s", th.No, name)
		meetingID := ""
		if meetingName.MatchString(name) {
			meetingID = name
		}
		if p, err = core.InsertPanel(ctx, tx, core.Panel{ConversationID: th.ID, Branch: branch, MeetingID: meetingID, Groups: groups}); err != nil {
			return false, err
		}
	}
	if extra := slices.DeleteFunc(slices.Clone(p.Groups), func(g string) bool { return slices.Contains(groups, g) }); len(extra) > 0 {
		return false, fmt.Errorf("%w：%s 还吸收 %s，请用 drop_group(meeting_id=…) 一起放弃", ErrPanel, p.Branch, strings.Join(extra, "、"))
	}
	if p.State == core.PanelOpen {
		if err := core.UpdatePanel(ctx, tx, p, map[string]any{"state": core.PanelDropped, "absorb": core.AbsorbPending}); err != nil {
			return false, err
		}
	}
	s.settleAfter(tx, th.ID)
	return true, nil
}

// settleAfter asks the delivery engine to do the remote side of the thread's panel branches once
// the transaction committed.
func (s *Scheduler) settleAfter(tx *core.Tx, threadID string) {
	tx.AfterCommit(func(ctx context.Context) { s.SettlePanels(ctx, threadID) })
}

// landOnPanel: a landing task's push was checked and mirrored onto its panel branch before
// complete (delivery.MirrorPanel, outside the transaction); its branch is the panel branch now, so
// the review and the merge queue take that.
func (s *Scheduler) landOnPanel(ctx context.Context, tx *core.Tx, task core.Task, _ Outcome) (core.Task, error) {
	return core.UpdateTask(ctx, tx, task, map[string]any{"branch": task.TargetBranch})
}

// panelTaskEnded tells the lead a landing task failed or was cancelled: the platform does not
// absorb on its own (§4.2 step 8).
func (s *Scheduler) panelTaskEnded(ctx context.Context, tx *core.Tx, task core.Task) error {
	if task.TargetBranch == "" || (task.Status != "failed" && task.Status != "cancelled") || task.CreatedBy == "platform" && task.Kind != "fix" {
		return nil
	}
	p, err := core.PanelByBranch(ctx, tx, task.ConversationID, task.TargetBranch)
	if err != nil || p.Ended() {
		return ignoreMissing(err)
	}
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return err
	}
	drop := "drop_group(group=" + strings.Join(p.Groups, ",") + ")"
	if p.MeetingID != "" {
		drop = "drop_group(meeting_id=" + p.MeetingID + ")"
	}
	return s.notifyLead(ctx, tx, th, fmt.Sprintf("[Task %s · %s] 落地任务%s，%s 的候选还没吸收：重新 assign_task(target_branch=%s)，或 %s。",
		task.ID, task.Status, finalWord[task.Status], p.Branch, p.Branch, drop))
}
