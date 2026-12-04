package scheduler

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// The statuses of a soft dependent (core.SoftDependents) that decide who hears of a change of
// the task it started on (p9-soft-deps §3, §4): its member while it works, the lead once it is
// handed in.
var (
	workingStatuses  = []string{"claimed", "running"}
	handedInStatuses = []string{"review", "decision", "merging", "done"}
	startedStatuses  = []string{"claimed", "running", "review", "decision", "merging"}
)

// tellMember sends a platform message to a member of the thread (gone: nothing to tell).
func (s *Scheduler) tellMember(ctx context.Context, tx *core.Tx, th core.Thread, name, text, priority string) error {
	m, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, name)
	if err != nil {
		return ignoreMissing(err)
	}
	_, err = s.orch.Deliver(ctx, tx, m, orchestrator.Delivery{Text: text, Kind: "system", Priority: priority})
	return err
}

// warnRework tells the members working on soft dependents of a task sent back to rework that
// its code will change, and returns those dependents (for the lead's note, waitingNote).
func (s *Scheduler) warnRework(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task, reason string) ([]string, error) {
	deps, err := core.SoftDependents(ctx, tx, task.ConversationID, task.ID, workingStatuses...)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(deps))
	for _, d := range deps {
		text := fmt.Sprintf("[Task %s · 上游 %s 被打回] 上游 %s 被审查打回：%s\n它返工后会再通知你；在那之前先按现在的代码继续，涉及它的部分先留余地。",
			d.ID, task.ID, task.ID, clip(reason, 300))
		if err := s.tellMember(ctx, tx, th, d.ClaimedBy, text, "next"); err != nil {
			return nil, err
		}
		ids = append(ids, d.ID)
	}
	return ids, nil
}

// reworkSubmitted tells about a task handed in again with other commits than the time before
// (before: its pushed heads then): the members working on its soft dependents get the new commit
// to merge, the lead hears of the dependents already handed in on the old one. Any way back counts
// (a rejected review, a merge released to blocked and retried, a failed attempt retried): only a
// soft dependent can have started on the old commits, and only if it was handed in. A first
// hand-in has nothing before; the same commits again have nothing new to merge. Pending dependents
// need nothing: the hand-in unlocked them (core.MarkReady) and the pre-task sync merges the new
// commit.
func (s *Scheduler) reworkSubmitted(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task, before map[string]string) error {
	if len(before) == 0 || maps.Equal(before, task.Pushed) {
		return nil
	}
	working, err := core.SoftDependents(ctx, tx, task.ConversationID, task.ID, workingStatuses...)
	if err != nil {
		return err
	}
	for _, d := range working {
		text := fmt.Sprintf("[Task %s · 上游 %s 已返工] 上游 %s 已返工并重新提交。%s到能停下来的地方先提交自己的改动，再合并上面的新提交，解决冲突后继续。",
			d.ID, task.ID, task.ID, newCommitNote(task))
		if err := s.tellMember(ctx, tx, th, d.ClaimedBy, text, "next"); err != nil {
			return err
		}
	}
	handed, err := core.SoftDependents(ctx, tx, task.ConversationID, task.ID, handedInStatuses...)
	if err != nil || len(handed) == 0 {
		return err
	}
	return s.notifyLead(ctx, tx, th, fmt.Sprintf("[Task %s · 已返工重新提交] 下游 %s基于它返工前的旧提交交付，分支里没有这次返工（新提交在 origin/%s）。"+
		"要补的话用 assign_task(kind=fix, depends_on=[%s]) 派一个修补任务；判断不需要就不用管（合并时上游先合，返工会随它进讨论串分支）。",
		task.ID, taskStates(handed), task.Branch, task.ID))
}

// newCommitNote names a task's pushed commits and how to merge them, per repository.
func newCommitNote(task core.Task) string {
	shas := reviewedSHAs(task)
	repos := make([]string, 0, len(shas))
	for r := range shas {
		repos = append(repos, r)
	}
	sort.Strings(repos)
	var b strings.Builder
	for _, r := range repos {
		if r != "" {
			fmt.Fprintf(&b, "仓库 %s：", r)
		}
		fmt.Fprintf(&b, "新提交 %s（origin/%s），git fetch origin %s && git merge %s\n", short(shas[r]), task.Branch, task.Branch, shas[r])
	}
	return b.String()
}

// warnStarted finds the soft dependents already started on a failed or cancelled task and, as
// their branches carry its commits too, the ones started on those. None is stopped (p9 §4): each
// member working on one is asked to pause until the lead decides. found collects them all.
func (s *Scheduler) warnStarted(ctx context.Context, tx *core.Tx, th core.Thread, task, ended core.Task, found []core.Task) ([]core.Task, error) {
	deps, err := core.SoftDependents(ctx, tx, task.ConversationID, task.ID, startedStatuses...)
	if err != nil {
		return found, err
	}
	for _, d := range deps {
		if slices.ContainsFunc(found, func(f core.Task) bool { return f.ID == d.ID }) {
			continue
		}
		found = append(found, d)
		if slices.Contains(workingStatuses, d.Status) {
			text := fmt.Sprintf("[Task %s · 暂停] 上游 %s %s，你的任务带着它的提交。到能停下来的地方先提交已有改动，然后暂停，等组长的消息再继续。",
				d.ID, ended.ID, finalWord[ended.Status])
			if err := s.tellMember(ctx, tx, th, d.ClaimedBy, text, "next"); err != nil {
				return found, err
			}
		}
		if found, err = s.warnStarted(ctx, tx, th, d, ended, found); err != nil {
			return found, err
		}
	}
	return found, nil
}

// taskStates names tasks with their status and member: "t5（running · dev-3）".
func taskStates(tasks []core.Task) string {
	names := make([]string, len(tasks))
	for i, t := range tasks {
		names[i] = fmt.Sprintf("%s（%s）", t.ID, strings.Join(slices.DeleteFunc([]string{t.Status, t.ClaimedBy}, func(s string) bool { return s == "" }), " · "))
	}
	return strings.Join(names, "、")
}
