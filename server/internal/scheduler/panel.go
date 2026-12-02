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
	if err := unfinishedWork(ctx, tx, th, groups); err != nil {
		return p, err
	}
	p, err = core.InsertPanel(ctx, tx, core.Panel{ConversationID: th.ID, Branch: branch, MeetingID: meetingID, Groups: groups})
	if err == nil {
		s.settleAfter(tx, th.ID)
	}
	return p, err
}

// panelRetry refuses to retry a task of a group that has a panel branch (it would escape the
// absorption) or a task on a panel branch that ended.
func panelRetry(ctx context.Context, tx *core.Tx, task core.Task) error {
	if task.Group != "" {
		if err := core.LockPanels(ctx, tx, task.ConversationID); err != nil { // as checkGroup: EnsurePanel waits
			return err
		}
		ps, err := core.PanelsWith(ctx, tx, task.ConversationID, []string{task.Group})
		if err := groupInPanel(task.Group, ps, err); err != nil {
			return err
		}
	}
	if task.TargetBranch == "" {
		return nil
	}
	p, err := core.PanelByBranch(ctx, tx, task.ConversationID, task.TargetBranch)
	if err == nil && p.Ended() {
		return endedPanel(p, p.Branch)
	}
	return ignoreMissing(err)
}

// groupInPanel refuses a task of a group absorbed by a panel branch (the latest of ps, oldest
// first), or passes on the error of reading them.
func groupInPanel(group string, ps []core.Panel, err error) error {
	if err != nil || len(ps) == 0 {
		return err
	}
	return inPanel(group, ps[len(ps)-1])
}

// unfinishedWork refuses a panel branch while a candidate of its groups is still at work: what it
// pushes later would escape the absorption.
func unfinishedWork(ctx context.Context, tx *core.Tx, th core.Thread, groups []string) error {
	ts, err := core.GroupTasks(ctx, tx, th.ID, groups)
	if err != nil {
		return err
	}
	var open []string
	for _, t := range ts {
		if core.GroupWork(t) && !t.Finished() {
			open = append(open, t.ID)
		}
	}
	if len(open) > 0 {
		return fmt.Errorf("%w：候选 %s 还没结束，等它们完成或先 cancel_task", ErrPanel, strings.Join(open, "、"))
	}
	return nil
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

// errNoCode refuses a panel branch for groups without a code candidate (no candidate pushed).
var errNoCode = fmt.Errorf("%w：没有代码候选；非代码结果用 publish_file 落地", ErrPanel)

// panelGroups are the groups a panel branch of a meeting (the groups of its candidates) or of a
// group absorbs, checked to hold a code candidate: a project with repositories and a candidate
// that pushed.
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
	code, err := s.hasCode(ctx, tx, th, groups)
	if err == nil && !code {
		err = fmt.Errorf("%w（%s）", errNoCode, name)
	}
	return meetingID, groups, err
}

// hasCode: the groups' candidates delivered code to a repository of the project.
func (s *Scheduler) hasCode(ctx context.Context, q core.DB, th core.Thread, groups []string) (bool, error) {
	if len(groups) == 0 || !s.orch.HasRepo(ctx, th.ProjectID) {
		return false, nil
	}
	return core.GroupPushed(ctx, q, th.ID, groups)
}

// RefGroups are the groups of the candidates a meeting refers to, and of those it left out when it
// became ready.
func RefGroups(ctx context.Context, q core.DB, m core.Meeting) ([]string, error) {
	ids := make([]string, 0, len(m.Refs)+len(m.Dropped))
	for _, r := range m.Refs {
		ids = append(ids, r.Task)
	}
	for _, d := range m.Dropped {
		ids = append(ids, d.Task)
	}
	var out []string
	for _, id := range ids {
		if id == "" {
			continue
		}
		t, err := core.TaskByID(ctx, q, m.ConversationID, id)
		if err != nil {
			return nil, ignoreMissing(err)
		}
		if core.GroupWork(t) && !slices.Contains(out, t.Group) {
			out = append(out, t.Group)
		}
	}
	return out, nil
}

// LandingPanel is the panel branch a meeting's landing lands on, recorded before the landing task
// is assigned (its group rules see the branch); "" when the meeting has no code candidate.
func (s *Scheduler) LandingPanel(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) (string, error) {
	branch := fmt.Sprintf("panel/%d/%s", th.No, m.ID)
	_, err := s.EnsurePanel(ctx, tx, th, branch)
	if errors.Is(err, errNoCode) {
		return "", nil
	}
	return branch, err
}

// DropPanel records the empty absorb of groups (drop_group, end_meeting synth=none), groups whose
// panel branch merged aside: their one unfinished panel branch, which must absorb exactly these
// groups, else a new one named name, becomes dropped with its absorb pending. Nothing to absorb
// (no code candidate, no push on its way) needs no branch (false).
func (s *Scheduler) DropPanel(ctx context.Context, tx *core.Tx, th core.Thread, name string, groups []string) (bool, error) {
	if err := core.LockPanels(ctx, tx, th.ID); err != nil {
		return false, err
	}
	rows, err := core.PanelsWith(ctx, tx, th.ID, groups)
	if err != nil {
		return false, err
	}
	var live []core.Panel
	for _, p := range rows {
		if p.State == core.PanelMerged {
			groups = slices.DeleteFunc(slices.Clone(groups), func(g string) bool { return slices.Contains(p.Groups, g) })
		} else {
			live = append(live, p)
		}
	}
	switch {
	case len(groups) == 0:
		return false, nil
	case len(live) > 1 || len(live) == 1 && !sameSet(live[0].Groups, groups):
		return false, fmt.Errorf("%w：%s 分属不同的汇总分支（%s），请按分支分别 drop_group", ErrPanel, strings.Join(groups, "、"), branchesOf(live))
	case len(live) == 1:
		return true, s.dropLive(ctx, tx, th, live[0])
	}
	if ok, err := s.toAbsorb(ctx, tx, th, groups); err != nil || !ok {
		return false, err
	}
	meetingID := ""
	if meetingName.MatchString(name) {
		meetingID = name
	}
	p, err := core.InsertPanel(ctx, tx, core.Panel{ConversationID: th.ID, Branch: fmt.Sprintf("panel/%d/%s", th.No, name), MeetingID: meetingID, Groups: groups})
	if err != nil {
		return false, err
	}
	return true, s.dropLive(ctx, tx, th, p)
}

// toAbsorb: the groups have something to absorb, a candidate that pushed or a push on its way.
func (s *Scheduler) toAbsorb(ctx context.Context, tx *core.Tx, th core.Thread, groups []string) (bool, error) {
	if code, err := s.hasCode(ctx, tx, th, groups); err != nil || code {
		return code, err
	}
	n, err := core.PendingPushes(ctx, tx, th.ID, groups)
	return n > 0 && s.orch.HasRepo(ctx, th.ProjectID), err
}

// dropLive marks an unfinished panel branch dropped with its absorb pending, and cancels the tasks
// left on it (a landing, its review, rework and fixes: what they mirrored never merges); a
// dropped one whose absorb task left the merge queue without merging (cancelled, or blocked by a
// conflict or failed CI) is absorbed again.
func (s *Scheduler) dropLive(ctx context.Context, tx *core.Tx, th core.Thread, p core.Panel) error {
	if p.Ended() && p.Absorb != core.AbsorbQueued {
		s.settleAfter(tx, th.ID)
		return nil
	}
	if p.Ended() {
		queued, err := core.AbsorbInQueue(ctx, tx, th.ID, p.Branch)
		if err != nil || queued {
			return err
		}
	}
	if err := s.mayDrop(ctx, tx, th, p); err != nil {
		return err
	}
	if err := core.UpdatePanel(ctx, tx, p, map[string]any{"state": core.PanelDropped, "absorb": core.AbsorbPending}); err != nil {
		return err
	}
	reason := "汇总分支 " + p.Branch + " 已放弃（drop_group）"
	if err := s.cancelMerges(ctx, tx, th, p.Branch, reason); err != nil {
		return err
	}
	on := func(t core.Task) bool { return t.TargetBranch == p.Branch }
	if _, err := s.CancelWith(ctx, tx, th, on, reason); err != nil {
		return err
	}
	s.settleAfter(tx, th.ID)
	return nil
}

// mayDrop refuses to drop an open panel branch a member's merge already put into the thread
// branch in some repository: the rest must merge too.
func (s *Scheduler) mayDrop(ctx context.Context, tx *core.Tx, th core.Thread, p core.Panel) error {
	if p.Ended() {
		return nil
	}
	partly, err := core.BranchPartlyMerged(ctx, tx, th.ID, p.Branch)
	if err == nil && partly {
		err = fmt.Errorf("%w：%s 已在部分仓库合进讨论串分支，不能放弃；请把其余仓库也合并（enqueue_merge 它的落地或 fix 任务）", ErrPanel, p.Branch)
	}
	return err
}

// cancelMerges takes a dropped branch's entries out of the merge queue (the absorb pass deletes the
// trial branch of one that was in CI).
func (s *Scheduler) cancelMerges(ctx context.Context, tx *core.Tx, th core.Thread, branch, reason string) error {
	entries, err := core.CancelBranchMerges(ctx, tx, th.ID, branch, reason)
	for _, m := range entries {
		if err == nil {
			err = tx.EmitMerge(ctx, th, m)
		}
	}
	return err
}

// CancelWith cancels a thread's unfinished tasks that match and, transitively, the unfinished
// tasks waiting on one cancelled here (a review of it); it returns their ids.
func (s *Scheduler) CancelWith(ctx context.Context, tx *core.Tx, th core.Thread, match func(core.Task) bool, reason string) ([]string, error) {
	all, err := core.ThreadTasks(ctx, tx, th.ID, core.TaskFilter{})
	if err != nil {
		return nil, err
	}
	var done []string
	for changed := true; changed; {
		changed = false
		for _, x := range all {
			if x.Finished() || slices.Contains(done, x.ID) || (!match(x) && !dependsOnAny(x, done)) {
				continue
			}
			task, err := core.LockTask(ctx, tx, th.ID, x.ID)
			if err != nil {
				return done, err
			}
			if !task.Finished() {
				if _, err := s.Cancel(ctx, tx, task, reason); err != nil {
					return done, err
				}
			}
			done, changed = append(done, x.ID), true
		}
	}
	return done, nil
}

func dependsOnAny(t core.Task, ids []string) bool {
	return slices.ContainsFunc(t.DependsOn, func(d string) bool { return slices.Contains(ids, d) })
}

func sameSet(a, b []string) bool {
	return !slices.ContainsFunc(a, func(x string) bool { return !slices.Contains(b, x) }) &&
		!slices.ContainsFunc(b, func(x string) bool { return !slices.Contains(a, x) })
}

func branchesOf(ps []core.Panel) string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Branch
	}
	return strings.Join(out, "、")
}

// panelReady: a task with target_branch is claimable once its panel branch exists (as in
// core.ClaimableTasks).
func panelReady(ctx context.Context, q core.DB, task core.Task) (bool, error) {
	if task.TargetBranch == "" {
		return true, nil
	}
	p, err := core.PanelByBranch(ctx, q, task.ConversationID, task.TargetBranch)
	return err == nil && p.Ready, ignoreMissing(err)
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

// panelTaskEnded settles the panel branch of a task that ended (§4.2 step 8, §4.4): once no task
// is left on it and a merge of it went through, it is merged (its workers are free); a landing
// that failed or was cancelled before tells the lead, the platform does not absorb on its own.
func (s *Scheduler) panelTaskEnded(ctx context.Context, tx *core.Tx, task core.Task) error {
	if task.TargetBranch == "" {
		return nil
	}
	if err := core.LockPanels(ctx, tx, task.ConversationID); err != nil {
		return err
	}
	p, err := core.PanelByBranch(ctx, tx, task.ConversationID, task.TargetBranch)
	if err != nil || p.State == core.PanelMerged {
		return ignoreMissing(err)
	}
	if n, err := core.OpenOnBranch(ctx, tx, task.ConversationID, p.Branch, task.ID); err != nil || n > 0 {
		return err
	}
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return err
	}
	merged, err := core.BranchMerged(ctx, tx, th.ID, p.Branch, p.State == core.PanelDropped)
	switch {
	case err != nil:
		return err
	case merged:
		tx.AfterCommit(func(ctx context.Context) { s.Kick(ctx, th.ProjectID) })
		return core.UpdatePanel(ctx, tx, p, map[string]any{"state": core.PanelMerged, "absorb": ""})
	case p.Ended() || task.Status == "done" || task.CreatedBy == "platform" && task.Kind != "fix":
		return nil
	}
	drop := "drop_group(group=" + strings.Join(p.Groups, ",") + ")"
	if p.MeetingID != "" {
		drop = "drop_group(meeting_id=" + p.MeetingID + ")"
	}
	return s.notifyLead(ctx, tx, th, fmt.Sprintf("[Task %s · %s] 落地任务%s，%s 的候选还没吸收：重新 assign_task(target_branch=%s)，或 %s。",
		task.ID, task.Status, finalWord[task.Status], p.Branch, p.Branch, drop))
}
