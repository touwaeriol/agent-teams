package toolsvc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/scheduler"
)

// updatePlan replaces the plan (step ids kept by title).
func (s *Service) updatePlan(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.UpdatePlanInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	steps := make([]core.PlanStep, len(in.Steps))
	for i, st := range in.Steps {
		steps[i] = core.PlanStep{Title: strings.TrimSpace(st.Title), Status: string(st.Status)}
	}
	if err := core.ReplacePlan(ctx, tx, t.ID, steps); err != nil {
		return Result{}, err
	}
	if err := tx.EmitMainTasks(ctx, t); err != nil {
		return Result{}, err
	}
	return okText(fmt.Sprintf("plan updated (%d steps)", len(steps))), tx.EmitThread(ctx, t.ID)
}

// assignTask creates a task for a role (pool) or a named member.
func (s *Service) assignTask(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.AssignTaskInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	deps := make([]string, len(in.DependsOn))
	for i, d := range in.DependsOn {
		deps[i] = string(d)
	}
	kind := "work"
	if in.Kind != nil {
		kind = string(*in.Kind)
	}
	instruction, err := s.repoInstruction(ctx, tx, t, in.Instruction, deref(in.Repo), deref(in.Base))
	if err != nil {
		return Result{}, err
	}
	files, err := s.useAttachments(ctx, tx, c, in.Attachments)
	if err != nil {
		return Result{}, err
	}
	if err := s.checkTarget(ctx, tx, t, derefAs(in.TargetBranch), kind, derefAs(in.Group)); err != nil {
		return Result{}, err
	}
	task, pooled, err := s.sched.Assign(ctx, tx, scheduler.Assignment{Thread: t, Assignee: in.Assignee, Instruction: instruction,
		Main: in.Main, DependsOn: deps, DepWait: cmp.Or(string(in.DepWait), core.DepWaitSubmitted), Kind: kind, CreatedBy: "lead", Attachments: files,
		Bind: core.TaskBinding{Agent: deref(in.Agent), Model: deref(in.Model)}, Group: derefAs(in.Group),
		TargetBranch: derefAs(in.TargetBranch)})
	if err != nil {
		return Result{}, err
	}
	out := protocol.AssignTaskResult{TaskID: protocol.TaskID(task.ID), Status: protocol.TaskStatus(task.Status), Pooled: pooled}
	where := "is in the task pool; an idle " + task.Role + " will claim it"
	if !pooled {
		where = "is assigned to " + in.Assignee
	}
	return okJSON(fmt.Sprintf("task %s created and %s%s", task.ID, where, carried(files)), out), nil
}

// repoInstruction records an explicit base for the task's repository and names the repository
// (and base) in front of the instruction.
func (s *Service) repoInstruction(ctx context.Context, tx *core.Tx, t core.Thread, text, repo, base string) (string, error) {
	if repo == "" {
		if base != "" {
			return "", refuse("base needs repo too")
		}
		return text, nil
	}
	slug, err := s.orch.SetBase(ctx, tx, t, repo, base)
	if err != nil {
		return "", refuse("%s", err.Error())
	}
	prefix := fmt.Sprintf("[仓库 %s] ", slug)
	if base != "" {
		prefix = fmt.Sprintf("[仓库 %s · 基准分支 %s] ", slug, base)
	}
	return prefix + text, nil
}

// listTasks lists the thread's tasks.
func (s *Service) listTasks(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.ListTasksInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	f := core.TaskFilter{}
	if in.Status != nil {
		f.Status = []string{string(*in.Status)}
	}
	tasks, err := core.ThreadTasks(ctx, tx, t.ID, f)
	if err != nil {
		return Result{}, err
	}
	out := protocol.ListTasksResult{Tasks: []protocol.TaskSummary{}}
	var lines []string
	for _, task := range tasks {
		out.Tasks = append(out.Tasks, summaryOf(ctx, tx, task))
		lines = append(lines, fmt.Sprintf("%s [%s] %s → %s%s: %s", task.ID, task.Status, task.Role, orDash(task.ClaimedBy),
			depsText(task), clip(task.Instruction, 80)))
	}
	if len(lines) == 0 {
		return okJSON("no tasks yet", out), nil
	}
	return okJSON(strings.Join(lines, "\n"), out), nil
}

func summaryOf(ctx context.Context, q core.DB, t core.Task) protocol.TaskSummary {
	kind := protocol.TaskKind(t.Kind)
	sum := protocol.TaskSummary{TaskID: protocol.TaskID(t.ID), Status: protocol.TaskStatus(t.Status), Instruction: t.Instruction,
		Kind: &kind, Assignee: &t.Assignee}
	if t.ClaimedBy != "" {
		sum.ClaimedBy = &t.ClaimedBy
	}
	if title := mainTitle(ctx, q, t); title != "" {
		sum.Main = &title
	}
	if len(t.DependsOn) > 0 {
		wait := protocol.DepWait(t.DepWait)
		sum.DependsOn, sum.DepWait = taskIDs(t.DependsOn), &wait
	}
	sum.Agent, sum.Model, sum.Group = optional(t.Agent), optional(t.Model), optional(t.Group)
	sum.MeetingID, sum.TargetBranch = optional(t.MeetingID), optional(t.TargetBranch)
	return sum
}

// depsText is " after t1, t2 (submitted)" for a task with dependencies (soft or hard), else "".
func depsText(t core.Task) string {
	if len(t.DependsOn) == 0 {
		return ""
	}
	return " after " + strings.Join(t.DependsOn, ", ") + " (" + t.DepWait + ")"
}

// taskIDs is ids as protocol task ids.
func taskIDs(ids []string) []protocol.TaskID {
	out := make([]protocol.TaskID, len(ids))
	for i, id := range ids {
		out[i] = protocol.TaskID(id)
	}
	return out
}

// optional is v, or nil when it is empty (an absent field of a tool result).
func optional(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func mainTitle(ctx context.Context, q core.DB, t core.Task) string {
	if t.MainTaskID == nil {
		return ""
	}
	var m core.MainTask
	_ = q.Gorm(ctx).Select("title").Where("id = ?", *t.MainTaskID).Take(&m).Error
	return m.Title
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// cancelTask cancels a task.
func (s *Service) cancelTask(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.CancelTaskInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	task, err := core.LockTask(ctx, tx, t.ID, string(in.TaskID))
	if err != nil {
		return Result{}, refuse("no task %s", in.TaskID)
	}
	reason := ""
	if in.Reason != nil {
		reason = *in.Reason
	}
	if _, err := s.sched.Cancel(ctx, tx, task, reason); err != nil {
		return Result{}, err
	}
	return okText("cancelled " + task.ID), nil
}

// setTaskDeps replaces the dependencies of a pending task (only drops them on a started one).
func (s *Service) setTaskDeps(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.SetTaskDepsInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	task, err := core.LockTask(ctx, tx, t.ID, string(in.TaskID))
	if err != nil {
		return Result{}, refuse("no task %s", in.TaskID)
	}
	deps := make([]string, len(in.DependsOn))
	for i, d := range in.DependsOn {
		deps[i] = string(d)
	}
	if task, err = s.sched.SetDeps(ctx, tx, t, task, deps); err != nil {
		return Result{}, err
	}
	state := "waiting for its dependencies"
	switch {
	case task.Status != "pending":
		state = "it is " + task.Status + " (its branch no longer counts the dropped ones as upstreams)"
	case task.ReadyAt != nil:
		state = "claimable now"
	}
	return okText(fmt.Sprintf("%s depends on [%s]: %s", task.ID, strings.Join(deps, ", "), state)), nil
}

// enqueueMerge puts a member's task into the merge queue.
func (s *Service) enqueueMerge(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.EnqueueMergeInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	task, err := s.mergeTask(ctx, tx, t, in)
	if err != nil {
		return Result{}, err
	}
	if in.Base != nil && in.Repo == nil {
		return Result{}, refuse("base needs repo too")
	}
	suspects, err := s.sched.CheckMerge(ctx, tx, t, task)
	if err != nil {
		return Result{}, err
	}
	if len(suspects) == 0 {
		return s.enqueue(ctx, tx, t, task, in)
	}
	return Result{Later: func(ctx context.Context) Result {
		if err := s.deliv.CheckCandidates(ctx, t, task, suspects); err != nil {
			return failure(err)
		}
		var res Result
		err := s.core.InTx(ctx, func(tx *core.Tx) error {
			task, err := s.mergeTask(ctx, tx, t, in)
			if err == nil {
				res, err = s.enqueue(ctx, tx, t, task, in)
			}
			return err
		})
		if err != nil {
			return failure(err)
		}
		return res
	}}, nil
}

// enqueue queues the task's branch (enqueue_merge once its checks passed).
func (s *Service) enqueue(ctx context.Context, tx *core.Tx, t core.Thread, task core.Task, in protocol.EnqueueMergeInput) (Result, error) {
	entries, pos, err := s.deliv.Enqueue(ctx, tx, t, task, delivery.MergeRequest{Repo: deref(in.Repo), Base: deref(in.Base)})
	if err != nil {
		return Result{}, refuseMerge(err)
	}
	out := protocol.EnqueueMergeResult{EntryID: entries[0].ID, Position: pos, Entries: entryRefs(entries)}
	if pos == 0 {
		branched, err := delivery.HasThreadBranch(ctx, tx, t.ID)
		if err != nil {
			return Result{}, err
		}
		if !branched {
			return okJSON(fmt.Sprintf("任务 %s（%s）本次没有新提交，未生成讨论串分支，已直接记为 done（不会再有后续合并通知；如本讨论串无其他代码改动，请直接调用 finish(summary) 收尾，不要调用 open_pr）",
				task.ID, task.ClaimedBy), out), nil
		}
		return okJSON(fmt.Sprintf("任务 %s（%s）本次没有新提交，已直接记为 done（不会再有后续合并通知）",
			task.ID, task.ClaimedBy), out), nil
	}
	return okJSON(fmt.Sprintf("%s's branch is in the merge queue (position %d%s)", task.ClaimedBy, pos, reposOf(entries)), out), nil
}

func entryRefs(entries []core.MergeEntry) []protocol.MergeEntryRef {
	out := make([]protocol.MergeEntryRef, len(entries))
	for i, e := range entries {
		out[i] = protocol.MergeEntryRef{EntryID: e.ID, Repo: e.Repo}
	}
	return out
}

func reposOf(entries []core.MergeEntry) string {
	var repos []string
	for _, e := range entries {
		if e.Repo != "" {
			repos = append(repos, e.Repo)
		}
	}
	if len(repos) == 0 {
		return ""
	}
	return ", repositories " + strings.Join(repos, ", ")
}

// refuseMerge turns the merge request's own mistakes (unknown repository, nothing pushed there,
// fixed base) into tool refusals the lead can act on.
func refuseMerge(err error) error {
	if errors.Is(err, orchestrator.ErrUnknownRepo) || errors.Is(err, core.ErrBaseFixed) || errors.Is(err, delivery.ErrTaskNotReady) ||
		errors.Is(err, delivery.ErrNotPushed) || errors.Is(err, delivery.ErrUpstreamOpen) {
		return refuse("%s", err.Error())
	}
	return err
}

func (s *Service) mergeTask(ctx context.Context, tx *core.Tx, t core.Thread, in protocol.EnqueueMergeInput) (core.Task, error) {
	if in.TaskID != nil {
		task, err := core.LockTask(ctx, tx, t.ID, string(*in.TaskID))
		if err != nil {
			return task, refuse("no task %s", *in.TaskID)
		}
		return task, nil
	}
	if in.Member == nil {
		return core.Task{}, refuse("give task_id or member")
	}
	var task core.Task
	err := tx.Gorm(ctx).Select("id").Where("thread_id = ? AND claimed_by = ? AND status IN ('review','decision','running','blocked')",
		t.ID, *in.Member).Order("updated_at DESC").Take(&task).Error
	if err != nil {
		return core.Task{}, refuse("%s has no task to merge", *in.Member)
	}
	return core.LockTask(ctx, tx, t.ID, task.ID)
}

// openPR opens the pull request after the commit (GitHub call).
func (s *Service) openPR(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.OpenPRInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if err := questionsAnswered(ctx, tx, t, "open_pr"); err != nil {
		return Result{}, err
	}
	by := c.emp().Name
	req := delivery.PRRequest{Title: in.Title, Body: in.Body, By: by, Repo: deref(in.Repo), Base: deref(in.Base)}
	return Result{Later: func(ctx context.Context) Result {
		th, again, err := s.deliv.OpenOrResubmit(ctx, t.ID, req)
		if err != nil {
			return failure(err)
		}
		repos, err := core.ThreadRepos(ctx, s.core.Pool, th.ID)
		if err != nil {
			return failure(err)
		}
		out := protocol.OpenPRResult{PRNumber: deref0(th.PRNumber), PRURL: deref(th.PRURL), Prs: repoPRs(repos)}
		if again {
			return okJSON("the PR was already open; the thread is resubmitted for acceptance (review) and the checks are evaluated again: "+prLinks(out.Prs), out)
		}
		return okJSON("PR opened: "+prLinks(out.Prs), out)
	}}, nil
}

func repoPRs(rows []core.ThreadRepo) []protocol.RepoPR {
	out := []protocol.RepoPR{}
	for _, r := range rows {
		if r.PRNumber == nil {
			continue
		}
		base := r.BaseBranch
		out = append(out, protocol.RepoPR{Repo: r.Repo, PRNumber: *r.PRNumber, PRURL: deref(r.PRURL), Base: &base})
	}
	return out
}

func prLinks(prs []protocol.RepoPR) string {
	links := make([]string, len(prs))
	for i, p := range prs {
		links[i] = p.PRURL
	}
	return strings.Join(links, " ")
}

func deref0(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// finish writes the thread summary and files it under thread-summaries.md in project memory.
func (s *Service) finish(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.FinishInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if err := openSubthreadsRefusal(ctx, tx, t); err != nil {
		return Result{}, err
	}
	dropped, err := s.dropIdleTasks(ctx, tx, t)
	if err != nil {
		return Result{}, err
	}
	end, err := finishMode(ctx, tx, t)
	if err != nil {
		return Result{}, err
	}
	answer := ""
	if end == finishWithPR {
		// A thread back in running with its PRs open (failed checks, a reject) is resubmitted
		// for review; refused (nothing recorded) while work is still open.
		if answer, err = s.deliv.FinishWithPR(ctx, tx, t); err != nil {
			return Result{}, err
		}
	}
	summary := strings.TrimSpace(in.Summary)
	if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{"summary": summary}); err != nil {
		return Result{}, err
	}
	if err := s.rememberSummary(ctx, tx, t, summary); err != nil {
		return Result{}, err
	}
	if err := tx.EmitThread(ctx, t.ID); err != nil {
		return Result{}, err
	}
	note := ""
	if len(dropped) > 0 {
		note = "Cancelled the tasks nobody was working on: " + strings.Join(dropped, ", ") + ".\n"
	}
	note += "Summary recorded. "
	switch end {
	case finishNow:
		note += "This thread has no code changes and needs no PR. "
	case finishDelivered:
		note += "The changes are on the thread branch " + t.Branch + " of a standalone Git repository (no PRs there: pushing the thread branch delivers them); name the branch in the final report. "
	case finishNeedsPR:
		return Result{Later: func(ctx context.Context) Result { return s.finishAbsorbed(ctx, t.ID, note) }}, nil
	}
	if answer != "" {
		note += answer + " "
	}
	// After the commit, in its own transaction: the end waits for this turn (the lead's final
	// reply after finish is recorded first), so the tool result always goes out.
	return Result{Later: func(ctx context.Context) Result { return s.requestEnd(ctx, t.ID, note) }}, nil
}

// requestEnd asks the platform to end the thread now (FinishCalled) and says whether it ends
// after this turn or what still blocks it. Nothing ends a thread by itself afterwards: the lead
// is reminded once the conditions hold and calls finish again.
func (s *Service) requestEnd(ctx context.Context, threadID, note string) Result {
	blocker, err := s.deliv.FinishCalled(ctx, threadID)
	if err != nil {
		return failure(err)
	}
	if blocker == "" {
		res := okText(note + "The end conditions hold: write the final report to the user as the last reply of this turn; when this turn ends the thread ends (done) and your and the members' sessions close.")
		res.Then = func(ctx context.Context) {
			if err := s.deliv.EndIfIdle(ctx, threadID); err != nil {
				s.log.Warn("finish", "thread_id", threadID, "err", err)
			}
		}
		return res
	}
	if delivery.WaitsForUser(blocker) {
		return okText(note + "Write the final report to the user as the last reply of this turn.")
	}
	return okText(note + "The thread cannot end yet: " + blocker + ". The platform never ends it by itself: once the conditions hold it reminds you (\"可以收尾\"); then write the final report and call finish again.")
}

// finishAbsorbed runs after finish found thread branches without a PR: those whose changes are all
// in their base already (merged another way, such as a member branch's own PR) are forgotten, and
// when none is left the end is requested as for a thread without changes; otherwise the lead
// opens the PR.
func (s *Service) finishAbsorbed(ctx context.Context, threadID, note string) Result {
	left, err := s.deliv.ForgetAbsorbed(ctx, threadID)
	if err != nil {
		return failure(err)
	}
	if len(left) > 0 {
		return okText(note + "The thread has code changes and no PR yet (" + strings.Join(left, ", ") +
			"): call open_pr(title, body), wait for the checks (and the merge or acceptance, as the project is set up), and once you get the \"可以收尾\" reminder write the final report and call finish again.")
	}
	return s.requestEnd(ctx, threadID, note+"Everything on the thread branch is already in the base branch (merged another way), so no PR is needed. ")
}

// idleStatus are the unfinished task states nobody is working in: finish cancels them, since
// the lead calling finish decides the thread is done and they would only hold its end. Claimed
// and running tasks (a member is on them) and tasks in review or decision (work done, waiting
// for its gate or the merge queue) are left alone.
var idleStatus = map[string]bool{"pending": true, "blocked": true}

// dropIdleTasks cancels the thread's idle tasks (idleStatus) and names them.
func (s *Service) dropIdleTasks(ctx context.Context, tx *core.Tx, t core.Thread) ([]string, error) {
	tasks, err := core.ThreadTasks(ctx, tx, t.ID, core.TaskFilter{Status: []string{"pending", "blocked"}})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, task := range tasks {
		task, err := core.LockTask(ctx, tx, t.ID, task.ID)
		if err != nil || !idleStatus[task.Status] {
			continue // gone, or cancelled with an earlier one (a gate of a cancelled task)
		}
		if _, err := s.sched.Cancel(ctx, tx, task, "组长已调用 finish 结束讨论串"); err != nil {
			return nil, err
		}
		out = append(out, task.ID)
	}
	return out, nil
}

// What finish does besides recording the summary.
const (
	finishWithPR    = iota // the thread has PRs: resubmitted for review when back in running (FinishWithPR)
	finishNeedsPR          // changes are on a thread branch without a PR yet
	finishNow              // nothing was changed in any repository: the thread can end now
	finishDelivered        // changes only in standalone repositories (no PRs): can end now, on their thread branches
)

// finishMode decides how finish ends the thread. A thread without repository changes (no
// thread branch, no PR, nothing in the merge queue) ends right away; its plan and tasks must be
// finished first, which is refused with what is still open.
func finishMode(ctx context.Context, tx *core.Tx, t core.Thread) (int, error) {
	if err := questionsAnswered(ctx, tx, t, "finish"); err != nil {
		return 0, err
	}
	repos, err := core.ThreadRepos(ctx, tx, t.ID)
	if err != nil {
		return 0, err
	}
	for _, r := range repos {
		if r.PRNumber != nil {
			return finishWithPR, nil
		}
	}
	standalone, err := core.StandaloneRepos(ctx, tx, t.ProjectID)
	if err != nil {
		return 0, err
	}
	delivered := false
	for _, r := range repos {
		if r.NeedsPR(standalone) {
			return finishNeedsPR, nil
		}
		delivered = delivered || r.Delivered(standalone)
	}
	if t.Status != "running" && t.Status != "waiting" {
		return 0, refuse("the thread is %s and cannot end now", t.Status)
	}
	if queued, err := core.MergeQueue(ctx, tx, t.ID, true); err != nil || len(queued) > 0 {
		if err != nil {
			return 0, err
		}
		return 0, refuse("branches are still merging in the merge queue; open the PR (open_pr) once they are merged")
	}
	if delivered {
		return finishDelivered, openWork(ctx, tx, t)
	}
	return finishNow, openWork(ctx, tx, t)
}

// questionsAnswered refuses wrapping a thread up (open_pr, finish) while question cards still
// wait on the user: ending the thread would cancel them and the user's decisions would be lost.
func questionsAnswered(ctx context.Context, tx *core.Tx, t core.Thread, tool string) error {
	n, err := core.ThreadQuestionsWaiting(ctx, tx, t.ID)
	if err != nil || n == 0 {
		return err
	}
	return refuse("%s still waiting for the user, and ending the thread would cancel them. Wait for the answers, act on them, then call %s", plural(n, "question"), tool)
}

// openWork refuses finishing a thread whose main tasks or small tasks are still going.
func openWork(ctx context.Context, tx *core.Tx, t core.Thread) error {
	plan, err := core.MainTasks(ctx, tx, t.ID)
	if err != nil {
		return err
	}
	var open []string
	for _, m := range plan {
		if m.Status != "done" {
			open = append(open, m.Title)
		}
	}
	tasks, err := core.ThreadTasks(ctx, tx, t.ID, core.TaskFilter{})
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if !task.Finished() {
			open = append(open, fmt.Sprintf("%s (%s)", task.ID, task.Status))
		}
	}
	if len(open) > 0 {
		return refuse("work is still open: %s. Finish it (or wrap it up with update_plan / cancel_task) before calling finish", strings.Join(open, ", "))
	}
	return nil
}

// tellUser posts the lead's short message to the user in the thread conversation right away
// (role leader, as a final reply would be), without ending the turn.
func (s *Service) tellUser(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	if _, err := requireThread(c); err != nil {
		return Result{}, err
	}
	var in protocol.TellUserInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(in.Text) == "" {
		return Result{}, refuse("text must not be empty")
	}
	if err := s.orch.RecordReply(ctx, tx, c.emp(), in.Text); err != nil {
		return Result{}, err
	}
	return okText("sent to the user"), nil
}

// derefAs is the string a typed optional tool field holds ("" when absent).
func derefAs[T ~string](p *T) string {
	if p == nil {
		return ""
	}
	return string(*p)
}
