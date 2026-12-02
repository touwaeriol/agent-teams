package scheduler

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// Independent execution groups (#93 §3.1, §4.4): tasks of one group go to different members, end
// without a platform gate, are never requeued (their commits stay their author's), and a member
// whose candidate is not absorbed yet takes no writable work in the thread.

// ErrGroupRule refuses what the group rules forbid (a ErrTaskState: tools and REST explain it).
var ErrGroupRule = msg.Wrap(ErrTaskState, "独立执行组的规则不允许")

var (
	groupName   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	meetingName = regexp.MustCompile(`^[mM][0-9]+$`)
)

// checkGroupName refuses a group name that cannot be a branch name part or looks like a meeting id.
func checkGroupName(name string) error {
	switch {
	case name == "":
		return nil
	case !groupName.MatchString(name):
		return fmt.Errorf("%w：组名 %q 只能用字母、数字、_ 和 -，最长 40 个字符", ErrGroupRule, name)
	case meetingName.MatchString(name):
		return fmt.Errorf("%w：m<数字> 留给会议号，请换个组名（%s）", ErrGroupRule, name)
	}
	return nil
}

// groupSide is what the group rules look at for a task.
type groupSide struct {
	ID, Kind    string
	Group       string
	Writable    bool                      // work / fix in a project with a repository
	Panel       string                    // the panel branch it works on (target_branch)
	PanelGroups []string                  // the groups that branch absorbs
	Takers      []core.GroupRef           // tasks of its group taken or named, by member
	Holds       map[string]core.GroupHold // the thread's members whose branch holds writable work
}

func sideOf(t core.Task, writable bool, f core.GroupFacts) groupSide {
	return groupSide{ID: t.ID, Kind: t.Kind, Group: t.Group, Writable: writable && (t.Kind == "work" || t.Kind == "fix"), Panel: t.TargetBranch,
		PanelGroups: f.Panels[core.GroupKey(t.ConversationID, t.TargetBranch)], Takers: f.Takers[core.GroupKey(t.ConversationID, t.Group)],
		Holds: f.Holds[t.ConversationID]}
}

// groupRefusal says why member may not take job j ("" when it may). Never relaxed by StarveAfter.
func groupRefusal(member string, j job) string {
	g := j.G
	switch {
	case g.Group != "" && slices.ContainsFunc(g.Takers, g.other(member)):
		return fmt.Sprintf("%s 已经做过组 %s 的另一份任务（同组任务交给不同的人）", member, g.Group)
	case g.Kind == "review" && !j.Gate && slices.Contains(j.DepWorkers, member):
		return fmt.Sprintf("%s 是被审任务的执行者，审核者不能是作者", member)
	case !g.Writable:
		return ""
	}
	h := g.Holds[member]
	landing := len(h.Groups) > 0 && !slices.ContainsFunc(h.Groups, func(x string) bool { return !slices.Contains(g.PanelGroups, x) })
	switch {
	case landing:
		return ""
	case len(h.Groups) > 0:
		return fmt.Sprintf("%s 在本讨论串有未吸收的候选（组 %s），汇总分支合并前不能领可写任务", member, strings.Join(h.Groups, "、"))
	case g.Group == "" && g.Panel == "":
		return ""
	}
	if i := slices.IndexFunc(h.Busy, g.elsewhere); i >= 0 {
		return fmt.Sprintf("%s 的分支上还有没结束的任务 %s（已推送、预留返工或在合并队列里），分支不干净", member, orMerge(h.Busy[i].Task))
	}
	return ""
}

// other matches a task of member's in the group other than this one.
func (g groupSide) other(member string) func(core.GroupRef) bool {
	return func(r core.GroupRef) bool { return r.Member == member && r.Task != g.ID }
}

// elsewhere matches a busy task that is not this one nor on its panel branch (its own rework and
// fixes do not hold it back).
func (g groupSide) elsewhere(r core.GroupRef) bool {
	return r.Task != g.ID && (g.Panel == "" || r.Branch != g.Panel)
}

func orMerge(task string) string {
	if task == "" {
		return "（合并队列条目）"
	}
	return task
}

// withGroups fills the group side of the jobs (facts only from threads that use groups).
func (s *Scheduler) withGroups(ctx context.Context, q core.DB, projectID string, queue []core.QueuedTask, jobs []job) error {
	f, err := core.LoadGroupFacts(ctx, q, projectID, "")
	if err != nil {
		return err
	}
	repo := len(f.Holds) > 0 && s.orch.HasRepo(ctx, projectID)
	for i, t := range queue {
		jobs[i].G = sideOf(t.Task, repo, f)
	}
	return nil
}

// checkGroup refuses a group name of the wrong form or of a group that has a panel branch (its
// candidates are being or were absorbed: a new one would escape it), and a task named to a member
// the group rules keep from it (assign_task).
func (s *Scheduler) checkGroup(ctx context.Context, tx *core.Tx, a Assignment, e core.Employee, named bool) error {
	if err := checkGroupName(a.Group); err != nil || (!named && a.Group == "") {
		return err
	}
	if a.Group != "" {
		if err := core.LockPanels(ctx, tx, a.Thread.ID); err != nil {
			return err
		}
	}
	f, err := core.LoadGroupFacts(ctx, tx, a.Thread.ProjectID, a.Thread.ID)
	if err != nil {
		return err
	}
	if p, ok := f.InPanel[core.GroupKey(a.Thread.ID, a.Group)]; ok && a.Group != "" {
		return inPanel(a.Group, p)
	}
	if !named {
		return nil
	}
	kind := cmp.Or(a.Kind, "work")
	t := core.Task{ConversationID: a.Thread.ID, Kind: kind, Group: a.Group, TargetBranch: a.TargetBranch}
	j := job{G: sideOf(t, s.orch.HasRepo(ctx, a.Thread.ProjectID), f), Gate: a.CreatedBy == "platform",
		DepWorkers: depWorkers(ctx, tx, a.Thread.ID, a.DependsOn)}
	if why := groupRefusal(e.Name, j); why != "" {
		return fmt.Errorf("%w：%s", ErrGroupRule, why)
	}
	return nil
}

// depWorkers are the members who did the dependencies.
func depWorkers(ctx context.Context, q core.DB, threadID string, deps []string) []string {
	var out []string
	for _, d := range deps {
		if dep, err := core.TaskByID(ctx, q, threadID, d); err == nil {
			out = append(out, dep.ClaimedBy)
		}
	}
	return out
}

// groupUnclaimedWhy is why the group rules keep every member who could take a pending task from it
// ("" when one of them may): the unclaimed reminder tells the lead.
func (s *Scheduler) groupUnclaimedWhy(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task) string {
	f, err := core.LoadGroupFacts(ctx, tx, th.ProjectID, th.ID)
	if err != nil {
		return ""
	}
	j := job{G: sideOf(task, s.orch.HasRepo(ctx, th.ProjectID), f), Gate: task.CreatedBy == "platform",
		DepWorkers: depWorkers(ctx, tx, th.ID, task.DependsOn)}
	members := s.candidates(ctx, tx, th, task)
	var why []string
	for _, m := range members {
		r := groupRefusal(m, j)
		if r == "" {
			return ""
		}
		why = append(why, r)
	}
	if len(why) == 0 {
		return ""
	}
	if outnumbered(task, j.G, members) {
		why = append([]string{fmt.Sprintf("组 %s 的份数多于 %s 岗位能领的人数（%d 人），同组任务要交给不同的人", task.Group, task.Role, len(members))}, why...)
	}
	return strings.Join(why, "；")
}

// outnumbered: a pooled group task every member of its role is kept from because each already took
// (or is named for) another task of the group: the group has more tasks than the role has members.
func outnumbered(task core.Task, g groupSide, members []string) bool {
	if task.Group == "" || Named(task) {
		return false
	}
	return !slices.ContainsFunc(members, func(m string) bool { return !slices.ContainsFunc(g.Takers, g.other(m)) })
}

// candidates are the members who could take the task: the one it names, else the role's members.
func (s *Scheduler) candidates(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task) []string {
	if Named(task) {
		return []string{task.Assignee}
	}
	every := th
	every.OnlyRoles = nil
	team, err := core.ThreadTeam(ctx, tx, every)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range team {
		if e.Tier == "member" && e.Role == task.Role {
			out = append(out, e.Name)
		}
	}
	return out
}

// completeGroup ends a group task without a gate and without a retry: a review is done with its
// verdict (a failed one too: the reviewer still attends the meeting), a candidate done or failed.
func (s *Scheduler) completeGroup(ctx context.Context, tx *core.Tx, task core.Task, out Outcome) (core.Task, error) {
	final, set := "done", map[string]any{}
	switch {
	case task.Kind == "review" && out.OK:
		set["verdict"] = ParseVerdict(out.Summary)
	case task.Kind == "review":
		set["verdict"] = "failed"
	case !out.OK:
		final, set["attempt"] = "failed", task.Attempt+1
	}
	task, err := core.UpdateTask(ctx, tx, task, set)
	if err != nil {
		return task, err
	}
	return s.endGroupTask(ctx, tx, task, final, out.Summary)
}

// endGroupTask finishes a group task (claimed_by kept) and tells the lead.
func (s *Scheduler) endGroupTask(ctx context.Context, tx *core.Tx, task core.Task, final, text string) (core.Task, error) {
	task, err := s.finish(ctx, tx, task, final)
	if err != nil {
		return task, err
	}
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return task, err
	}
	tag := "group " + task.Group
	if task.Verdict != "" {
		tag += ", verdict " + task.Verdict
	}
	return task, s.notifyResult(ctx, tx, th, task, fmt.Sprintf("[Task %s · %s · %s] (%s) %s", task.ID, task.ClaimedBy, final, tag, text))
}

// loseGroupWork fails a candidate whose session crashed instead of requeueing it: its commits stay
// its author's (the absorption counts them by claimed_by).
func (s *Scheduler) loseGroupWork(ctx context.Context, tx *core.Tx, task core.Task, who string) error {
	task, err := core.UpdateTask(ctx, tx, task, map[string]any{"attempt": task.Attempt + 1})
	if err != nil {
		return err
	}
	_, err = s.endGroupTask(ctx, tx, task, "failed", fmt.Sprintf("%s 的会话崩溃，已按 failed 结束；要重做就新派一份（同 group），或者 drop_group。%s",
		who, residueNote(who)))
	return err
}

func residueNote(who string) string {
	return who + " 的工作区可能有未推送的候选提交。"
}

// checkGroupRetry refuses to retry a candidate someone took: its commits count as its author's.
func checkGroupRetry(task core.Task) error {
	if core.GroupWork(task) && task.ClaimedBy != "" {
		return fmt.Errorf("%w：组内执行任务不能重试：它的提交算在原执行者名下。要再来一份请新派（同 group），或者 drop_group", ErrGroupRule)
	}
	return nil
}

// pushCandidate pushes a cancelled candidate's work once, best effort, before its member is told
// to stop: what reaches the member branch is absorbed later. False when it could not be tried.
func (s *Scheduler) pushCandidate(ctx context.Context, tx *core.Tx, task core.Task, m core.Employee) bool {
	if !core.GroupWork(task) || m.NodeID == nil || !s.orch.NodeOnline(*m.NodeID) || !s.orch.HasRepo(ctx, m.ProjectID) {
		return false
	}
	t, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return false
	}
	if err := tx.Savepoint(ctx, func(sub *core.Tx) error { return s.PushTask(ctx, sub, m, t, task) }); err != nil {
		s.log.Warn("push cancelled candidate", "task", task.ID, "employee", m.Name, "err", err)
		return false
	}
	return true
}

// pushWork pushes a member's work at the end of a turn; a candidate's push records what it
// delivered as its pushed, so the absorption sees it however the task ends.
func (s *Scheduler) pushWork(ctx context.Context, tx *core.Tx, e core.Employee, t core.Thread, task core.Task) error {
	if core.GroupWork(task) {
		return s.PushTask(ctx, tx, e, t, task)
	}
	return s.PushWork(ctx, tx, e, t)
}

// cancelGroupWork is Cancel's extra step for a candidate: push it (best effort), or warn the lead
// that its member's worktree may keep commits nobody will absorb.
func (s *Scheduler) cancelGroupWork(ctx context.Context, tx *core.Tx, task core.Task, worker string) error {
	if !core.GroupWork(task) || worker == "" {
		return nil
	}
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return err
	}
	m, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, worker)
	if err == nil && s.pushCandidate(ctx, tx, task, m) {
		return nil
	}
	if !s.orch.HasRepo(ctx, th.ProjectID) {
		return nil
	}
	return s.notifyLead(ctx, tx, th, fmt.Sprintf("[Task %s · cancelled] (group %s) %s", task.ID, task.Group, residueNote(worker)))
}

// CheckMerge refuses to queue a candidate. The groups it returns are those whose candidates the
// task's member took and its branch (a landing task's panel branch aside) has not absorbed: whether
// the branch head really carries one is a remote question (delivery.CheckCandidates).
func (s *Scheduler) CheckMerge(ctx context.Context, q core.DB, th core.Thread, task core.Task) ([]string, error) {
	if core.GroupWork(task) {
		return nil, fmt.Errorf("%w：组任务 %s 是候选，请先会审，再派落地任务（target_branch）", ErrGroupRule, task.ID)
	}
	if task.TargetBranch != "" && task.Branch != task.TargetBranch { // still on the member branch: not checked nor mirrored
		return nil, fmt.Errorf("%w：%s 还没有 complete_task（吸收检查、镜像到 %s），完成后再入队", ErrGroupRule, task.ID, task.TargetBranch)
	}
	if task.ClaimedBy == "" {
		return nil, nil
	}
	f, err := core.LoadGroupFacts(ctx, q, th.ProjectID, th.ID)
	if err != nil {
		return nil, err
	}
	panel := f.Panels[core.GroupKey(th.ID, task.TargetBranch)]
	return slices.DeleteFunc(slices.Clone(f.Holds[th.ID][task.ClaimedBy].Groups), func(g string) bool { return slices.Contains(panel, g) }), nil
}

// inPanel refuses a new task of a group that has a panel branch.
func inPanel(group string, p core.Panel) error {
	if p.State == core.PanelOpen {
		return fmt.Errorf("%w：组 %s 已有汇总分支 %s，不能再加候选；补充改动请派 target_branch=%s 的任务", ErrGroupRule, group, p.Branch, p.Branch)
	}
	return fmt.Errorf("%w：组 %s 的汇总分支 %s 已合并或已放弃，请换个组名", ErrGroupRule, group, p.Branch)
}

// verdictLine reads "结论：…" / "Verdict: …" (either colon, any case).
var verdictLine = regexp.MustCompile(`(?i)^\s*(?:结论|verdict)\**\s*[:：]\s*\**\s*(.*)$`)

// ParseVerdict reads a group review's verdict from the first line of its summary: pass, reject or
// unmarked.
func ParseVerdict(summary string) string {
	first, _, _ := strings.Cut(strings.TrimLeft(summary, "#* \t\r\n"), "\n")
	m := verdictLine.FindStringSubmatch(first)
	if m == nil {
		return "unmarked"
	}
	v := strings.ToLower(strings.TrimSpace(m[1]))
	for _, w := range []struct{ prefix, verdict string }{{"建议驳回", "reject"}, {"驳回", "reject"}, {"reject", "reject"},
		{"通过", "pass"}, {"pass", "pass"}, {"approve", "pass"}} {
		if strings.HasPrefix(v, w.prefix) {
			return w.verdict
		}
	}
	return "unmarked"
}
