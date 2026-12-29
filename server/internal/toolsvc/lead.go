package toolsvc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
	"github.com/touwaeriol/agent-teams/server/internal/workflows"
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
	delivered := ""
	if in.Flows != nil {
		if delivered, err = s.recordFlows(ctx, tx, t, in.Flows); err != nil {
			return Result{}, err
		}
	}
	if err := tx.EmitMainTasks(ctx, t); err != nil {
		return Result{}, err
	}
	return okText(fmt.Sprintf("plan updated (%d steps)", len(steps)) + delivered), tx.EmitThread(ctx, t.ID)
}

// recordFlows stores the workflows update_plan names on the thread and says how it is delivered now.
func (s *Service) recordFlows(ctx context.Context, tx *core.Tx, t core.Thread, names []string) (string, error) {
	p, err := s.store.On(tx).ProjectOf(ctx, t.UserID, t.ProjectID)
	if err != nil {
		return "", err
	}
	if t, err = core.LockThread(ctx, tx, t.ID); err != nil {
		return "", err
	}
	followed, err := workflows.ForProject(ctx, tx, t.UserID, p.WorkflowsEnabled, p.WorkflowsDisabled)
	if err != nil {
		return "", err
	}
	flows, err := flowsNamed(names, t.Flows, followed)
	if err != nil {
		return "", err
	}
	if err = core.SetThreadFlows(ctx, tx, t, flows); errors.Is(err, core.ErrDeliveryLoosened) {
		return "", refuse("the plan was not saved: these flows would loosen how the thread is delivered (its last step, Delivery), which you cannot do once flows are recorded (they cannot be cleared either) or a PR is open. Omit flows or keep the recorded ones (%s). Editing a workflow's Delivery step counts only for threads that record it afterwards. This thread stays delivered as %s; when that does not suit the task, tell the user",
			cmp.Or(flowNames(t.Flows), "none"), core.DeliveredAs(t))
	}
	if err != nil {
		return "", err
	}
	t.Flows = flows
	return fmt.Sprintf(". This thread is delivered as %s. %s %s", core.DeliveredAs(t), core.DeliveryHow[core.DeliveryOfThread(t).Value], core.CISays(t)), nil
}

// flowsNamed resolves the names, each once. One recorded before stays as it was then, also when
// the workflow was edited, turned off or deleted since; a new one must be one the project follows.
func flowsNamed(names []string, recorded []core.ThreadFlow, followed []workflows.Flow) ([]core.ThreadFlow, error) {
	known := slices.Clone(recorded)
	for _, w := range followed {
		known = append(known, core.ThreadFlow{ID: w.ID, Name: w.Name, Delivery: w.Delivery, CI: w.CI, NoDelivery: w.NoDelivery})
	}
	flows := make([]core.ThreadFlow, 0, len(names))
	for _, name := range names {
		byName := func(f core.ThreadFlow) bool { return f.Name == strings.TrimSpace(name) }
		i := slices.IndexFunc(known, byName)
		if i < 0 {
			return nil, refuse("the plan was not saved: this project follows no workflow %q (it follows: %s). Without a recorded workflow the thread is delivered as pr (the PR is left for a person to merge), and nothing is asked about GitHub CI (off)", name, cmp.Or(flowNames(known), "none"))
		}
		if !slices.ContainsFunc(flows, byName) {
			flows = append(flows, known[i])
		}
	}
	return flows, nil
}

func flowNames(flows []core.ThreadFlow) string {
	names := []string{}
	for _, f := range flows {
		if !slices.Contains(names, f.Name) {
			names = append(names, f.Name)
		}
	}
	return strings.Join(names, ", ")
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
		next := fmt.Sprintf(". The thread is delivered as %s: %s. %s", core.DeliveredAs(th), delivery.ReviewWait(th), core.CISays(th))
		out := protocol.OpenPRResult{PRNumber: deref0(th.PRNumber), PRURL: deref(th.PRURL), Prs: repoPRs(repos)}
		if again {
			return okJSON("the PR was already open; the thread is resubmitted for acceptance (review): "+prLinks(out.Prs)+next, out)
		}
		return okJSON("PR opened: "+prLinks(out.Prs)+next, out)
	}}, nil
}

// mergePR merges the thread's pull requests after the commit (GitHub calls), when that is the lead's to do.
func (s *Service) mergePR(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	if err := questionsAnswered(ctx, tx, t, "merge_pr"); err != nil {
		return Result{}, err
	}
	return Result{Later: func(ctx context.Context) Result {
		said, err := s.deliv.MergeByLead(ctx, t.ID)
		if err != nil {
			return failure(err)
		}
		return okText(said)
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
	// Open runs are said first: the plan is ticked off after their results, so "work is still open" would mislead.
	blocker, err := s.runsBlocker(ctx, tx, t)
	if err != nil {
		return Result{}, err
	}
	if blocker != "" {
		return okText("The thread cannot end yet: " + blocker + ". Their results wake you; call finish again once they are in."), nil
	}
	end, err := finishMode(ctx, tx, t)
	if err != nil {
		return Result{}, err
	}
	report := end == finishNeedsPR && delivery.ReportOnly(t)
	if report {
		if err := openWork(ctx, tx, t); err != nil { // open_pr checks it otherwise
			return Result{}, err
		}
	}
	answer := ""
	if end == finishWithPR {
		// A thread back in running with its PRs open (a conflict, a reject) is resubmitted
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
	note := "Summary recorded. "
	switch end {
	case finishNow:
		note += "This thread has no code changes and needs no PR. "
	case finishDelivered:
		note += "The changes are on the thread branch " + t.Branch + " of a standalone Git repository (no PRs there: pushing the thread branch delivers them); name the branch in the final report. "
	case finishNeedsPR:
		return Result{Later: func(ctx context.Context) Result { return s.finishAbsorbed(ctx, c.emp(), t, summary, note, report) }}, nil
	}
	if answer != "" {
		note += answer + " "
	}
	leave := in.LeavePROpen != nil && *in.LeavePROpen && end == finishWithPR && t.PRState == "open" && core.DeliveryOfThread(t).Value == core.DeliverAuto
	// After the commit, in its own transaction: the end waits for this turn (the lead's final
	// reply after finish is recorded first), so the tool result always goes out.
	return Result{Later: func(ctx context.Context) Result { return s.requestEnd(ctx, c.emp(), t.ID, summary, note, leave) }}, nil
}

// requestEnd asks the platform to end the thread now (FinishCalled) and says whether it ends
// after this turn or what still blocks it. Nothing ends a thread by itself afterwards: the lead
// is reminded once the conditions hold and calls finish again. Unless blocked, the summary goes
// on the thread as the lead's final report before the result (so before the turn's end ends it).
func (s *Service) requestEnd(ctx context.Context, lead core.Employee, threadID, summary, note string, leavePROpen bool) Result {
	blocker, err := s.deliv.FinishCalled(ctx, threadID, leavePROpen)
	if err != nil {
		return failure(err)
	}
	if blocker == "" && leavePROpen {
		// Read again: FinishCalled may have found the PR merged on GitHub meanwhile.
		t, err := core.ThreadByID(ctx, s.core.Pool, threadID)
		if err != nil {
			return failure(err)
		}
		if t.PRState == "open" {
			summary += "\n\n（平台）PR 未合并，按要求留着。"
		}
	}
	if blocker == "" || delivery.WaitsForUser(blocker) {
		if err := s.core.InTx(ctx, func(tx *core.Tx) error { return s.orch.RecordFinalReport(ctx, tx, lead, summary) }); err != nil {
			return failure(err)
		}
	}
	if blocker == "" {
		res := okText(note + "The end conditions hold. " + reported + " When this turn ends the thread ends (done) and your and the members' sessions close.")
		res.Then = func(ctx context.Context) {
			if err := s.deliv.EndIfIdle(ctx, threadID); err != nil {
				s.log.Warn("finish", "thread_id", threadID, "err", err)
			}
		}
		return res
	}
	if delivery.WaitsForUser(blocker) {
		return okText(note + reported)
	}
	if blocker == delivery.BlockMerge {
		return okText(note + "The thread does not end: " + blocker + ". Call merge_pr, then " + finishAgain + ". Only when the user asked to keep the PR unmerged, call finish with leave_pr_open=true instead.")
	}
	return okText(note + "The thread cannot end yet: " + blocker + ". The platform never ends it by itself: once the conditions hold it reminds you (\"可以收尾\"); then " + finishAgain + ".")
}

// What a finish result tells the lead about its final report (the summary).
const (
	reported    = "Your summary is on the thread as your final report: end this turn with one short closing line, do not repeat the report."
	finishAgain = "call finish again with your final report as the summary (the conclusion, what was done, PRs / merges / deploys, test results, open issues, what the user needs to do)"
)

// finishAbsorbed runs after finish found thread branches without a PR: those whose changes are all
// in their base already (merged another way, such as a member branch's own PR) are forgotten, and
// when none is left the end is requested as for a thread without changes; otherwise the lead
// opens the PR, or (report) the changes stay on the thread branch and the final report says so.
func (s *Service) finishAbsorbed(ctx context.Context, lead core.Employee, t core.Thread, summary, note string, report bool) Result {
	left, err := s.deliv.ForgetAbsorbed(ctx, t.ID)
	if err != nil {
		return failure(err)
	}
	switch {
	case len(left) > 0 && report:
		kind, why := "这个任务只交付报告", "This thread delivers a report"
		if core.NoDeliveryStep(t) {
			kind, why = "这个任务的流程没有交付步骤", "This thread's workflow has no delivery step"
		}
		kept := fmt.Sprintf("（平台）%s，改动没有开 PR，留在任务分支 %s（%s）。", kind, t.Branch, strings.Join(left, "、"))
		return s.requestEnd(ctx, lead, t.ID, summary+"\n\n"+kept, note+why+", so no PR is needed: the changes stay on the thread branch "+t.Branch+", and your final report says so. ", false)
	case len(left) > 0:
		return okText(note + "The thread has code changes and no PR yet (" + strings.Join(left, ", ") +
			"): call open_pr(title, body), which says who merges it and what to do about GitHub CI, and then " + finishAgain + ".")
	}
	return s.requestEnd(ctx, lead, t.ID, summary, note+"Everything on the thread branch is already in the base branch (merged another way), so no PR is needed. ", false)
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

// questionsAnswered refuses wrapping a thread up (open_pr, merge_pr, finish) while question cards still
// wait on the user: ending the thread would cancel them and the user's decisions would be lost.
func questionsAnswered(ctx context.Context, tx *core.Tx, t core.Thread, tool string) error {
	n, err := core.ThreadQuestionsWaiting(ctx, tx, t.ID)
	if err != nil || n == 0 {
		return err
	}
	return refuse("%s still waiting for the user, whose answers may change the work (ending the thread would cancel them). Wait for the answers, act on them, then call %s", plural(n, "question"), tool)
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
		return refuse("work is still open: %s. Finish it (or wrap it up with update_plan) before calling finish", strings.Join(open, ", "))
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

// notifyUser posts the text in the caller's conversation (coordinator, lead or session) and
// raises a system notification asking the user to reply; their next message in the chat
// withdraws it.
func (s *Service) notifyUser(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.NotifyUserInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(in.Text) == "" {
		return Result{}, refuse("text must not be empty")
	}
	m, err := s.orch.PostReply(ctx, tx, c.emp(), in.Text)
	if err != nil {
		return Result{}, err
	}
	summary := ""
	if in.Summary != nil {
		summary = *in.Summary
	}
	if s.Notify != nil {
		if err := s.Notify.Request(ctx, tx, c.emp(), m, summary); err != nil {
			return Result{}, err
		}
	}
	return okText("sent to the user; they get a system notification and their reply arrives as a message"), nil
}
