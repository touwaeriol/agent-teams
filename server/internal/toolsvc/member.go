package toolsvc

import (
	"context"
	"fmt"
	"sort"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/scheduler"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// workable states a member may complete a task from.
var workable = map[string]bool{"claimed": true, "running": true, "blocked": true}

// completeTask finishes the member's task; with a repository the platform pushes the branch first (§7.3, §8.1).
func (s *Service) completeTask(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.CompleteTaskInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	task, err := s.ownTask(ctx, tx, t, c, string(in.TaskID))
	if err != nil {
		return Result{}, err
	}
	if task.Kind == "meeting" {
		return Result{}, refuse("%s is your seat in meeting %s: the platform completes it when the meeting ends (the host calls end_meeting)", task.ID, task.MeetingID)
	}
	if in.Status == protocol.CompleteTaskInputStatusPlatformError {
		return s.platformError(ctx, tx, task, in.Summary)
	}
	ok := in.Status != "failed"
	if ok {
		if res, stop, err := s.takeHandoff(ctx, tx, task, deref(in.Handoff)); err != nil || stop {
			return res, err
		}
	}
	summary := withArtifacts(in.Summary, in.Artifacts)
	if !s.pushesFirst(ctx, t, task, ok) {
		return s.complete(ctx, tx, task, scheduler.Outcome{OK: ok, Summary: summary})
	}
	meta := map[string]any{"then": "complete", "session_id": c.sc.Session.ID, "call_id": c.callID, "task_id": task.ID,
		"thread_id": t.ID, "summary": summary, "failed": !ok, "target_branch": task.TargetBranch}
	if _, err := s.deliv.Push(ctx, tx, c.emp(), t, meta); err != nil {
		return Result{}, err
	}
	return Result{Wait: true}, nil
}

// platformError: a reviewer reports that the platform did not prepare what it was to check
// (its worktree is not the commit under review). Not a verdict: the review is prepared again.
func (s *Service) platformError(ctx context.Context, tx *core.Tx, task core.Task, summary string) (Result, error) {
	if !scheduler.IsGateTask(task) {
		return Result{}, refuse("status=platform_error is only for the review / decision tasks the platform assigns; if you cannot finish, use status=failed")
	}
	task, err := s.sched.ReviewPlatformError(ctx, tx, task, "审查员上报："+summary)
	if err != nil {
		return Result{}, err
	}
	res := protocol.CompleteTaskResult{TaskID: protocol.TaskID(task.ID), Status: protocol.TaskStatus(task.Status)}
	done := okJSON(fmt.Sprintf("platform error reported; task %s does not count as a rejection, and the platform prepares the review again (%s)", task.ID, task.Status), res)
	done.EndsTask = true
	return done, nil
}

// takeHandoff stores the hand-off note for the tasks that build on this one (shared-members.md
// §4.2). When some do and the note is missing, the first complete_task is refused with a
// reminder (stop); calling again without one goes through.
func (s *Service) takeHandoff(ctx context.Context, tx *core.Tx, task core.Task, handoff string) (Result, bool, error) {
	if handoff = strings.TrimSpace(handoff); handoff != "" {
		_, err := core.UpdateTask(ctx, tx, task, map[string]any{"handoff": handoff})
		return Result{}, false, err
	}
	if task.Handoff != "" || task.HandoffAsked || isReviewOnly(task) {
		return Result{}, false, nil
	}
	next, err := core.OpenDependents(ctx, tx, task.ConversationID, task.ID)
	if err != nil || len(next) == 0 {
		return Result{}, false, err
	}
	if _, err := core.UpdateTask(ctx, tx, task, map[string]any{"handoff_asked": true}); err != nil {
		return Result{}, false, err
	}
	return failText("%s depend on task %s: add handoff to complete_task, written for whoever takes over: what is not done yet, pitfalls to watch, the agreed interfaces and files. "+
		"If there really is nothing to hand over, just call complete_task again.", strings.Join(next, ", "), task.ID), true, nil
}

// isReviewOnly: review/decision tasks produce a verdict, not commits.
func isReviewOnly(t core.Task) bool { return t.Kind == "review" || t.Kind == "decision" }

func withArtifacts(summary string, artifacts []string) string {
	if len(artifacts) == 0 {
		return summary
	}
	return summary + "\n产出：" + strings.Join(artifacts, "、")
}

func (s *Service) ownTask(ctx context.Context, tx *core.Tx, t core.Thread, c *call, id string) (core.Task, error) {
	peek, err := core.TaskByID(ctx, tx, t.ID, id)
	if err != nil {
		return peek, refuse("no task %s in thread #%d%s", id, t.No, s.otherThreadHint(ctx, tx, t, c.emp(), id))
	}
	if peek.Status == "pending" && peek.ClaimedBy == "" && liveIn(c, t) {
		claimed, ok, err := s.sched.ClaimForComplete(ctx, tx, t, c.emp(), peek)
		if err != nil || ok {
			return claimed, err
		}
	}
	task, err := core.LockTask(ctx, tx, t.ID, id)
	if err != nil {
		return task, refuse("no task %s in thread #%d%s", id, t.No, s.otherThreadHint(ctx, tx, t, c.emp(), id))
	}
	owner, hasOwner := core.Employee{}, false
	if task.ClaimedBy != "" {
		if got, oerr := core.EmployeeByName(ctx, tx, t.ProjectID, &t.ID, task.ClaimedBy); oerr == nil {
			owner, hasOwner = got, true
		}
	}
	if task.ClaimedBy != c.emp().Name || (hasOwner && owner.ID != c.emp().ID) {
		return task, refuse("%s", s.notYoursText(ctx, tx, t, c.emp(), task, owner, hasOwner))
	}
	if !workable[task.Status] {
		return task, refuse("task %s is %s and cannot be completed%s", id, task.Status, s.otherThreadHint(ctx, tx, t, c.emp(), id))
	}
	return task, nil
}

// liveIn: the call comes from an open session working in thread t (a late call of a closed session,
// or a project member's session of no thread, must not claim a task: claiming would move it).
func liveIn(c *call, t core.Thread) bool {
	sess := c.sc.Session
	if sess.State == "closed" {
		return false
	}
	return !c.emp().ProjectMember() || (sess.ThreadID != nil && *sess.ThreadID == t.ID)
}

func (s *Service) notYoursText(ctx context.Context, tx *core.Tx, t core.Thread, emp core.Employee, task core.Task, owner core.Employee, hasOwner bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "task %s is not yours (status=%s, ", task.ID, task.Status)
	switch {
	case task.ClaimedBy != "" && hasOwner && owner.ID != emp.ID && owner.Name == emp.Name:
		fmt.Fprintf(&b, "claimed_by=%s [thread-scoped legacy member in #%d]", task.ClaimedBy, t.No)
	case task.ClaimedBy != "":
		fmt.Fprintf(&b, "claimed_by=%s", task.ClaimedBy)
	default:
		fmt.Fprintf(&b, "unclaimed, assignee=%s", orDash(task.Assignee))
		if task.ReservedFor != "" {
			fmt.Fprintf(&b, ", reserved_for=%s", task.ReservedFor)
		}
		if unmet := unmetDeps(ctx, tx, task); len(unmet) > 0 {
			fmt.Fprintf(&b, ", waiting on depends_on=%s", strings.Join(unmet, ","))
		}
	}
	fmt.Fprintf(&b, ", thread=#%d)", t.No)
	if cur, err := core.CurrentTaskOf(ctx, tx, emp); err == nil {
		if cur.ConversationID == t.ID {
			fmt.Fprintf(&b, "; your current task in this thread is %s (%s) — pass task_id=%q if completing your own task", cur.ID, cur.Status, cur.ID)
		} else if other, err := core.ThreadByID(ctx, tx, cur.ConversationID); err == nil {
			fmt.Fprintf(&b, "; your current task is %s (%s) in thread #%d", cur.ID, cur.Status, other.No)
		}
	} else {
		b.WriteString("; you currently hold no claimed/running task")
	}
	b.WriteString(s.otherThreadHint(ctx, tx, t, emp, task.ID))
	return b.String()
}

func (s *Service) otherThreadHint(ctx context.Context, q core.DB, t core.Thread, emp core.Employee, taskID string) string {
	var row struct {
		No        int
		Status    string
		Assignee  string
		ClaimedBy string
	}
	err := store.Raw(ctx, q, `SELECT th.no, x.status, x.assignee, x.claimed_by
		FROM at_tasks x JOIN at_threads th ON th.id = x.thread_id
		WHERE th.project_id = $1 AND th.id <> $2 AND th.status NOT IN ('done','failed','archived')
		AND x.id = $3 AND x.status NOT IN ('done','failed','cancelled')
		ORDER BY (x.claimed_by = $4 OR x.assignee = $4 OR x.reserved_for = $4) DESC, th.no DESC LIMIT 1`,
		t.ProjectID, t.ID, taskID, emp.Name).Scan(&row).Error
	if err != nil || row.No == 0 {
		return ""
	}
	return fmt.Sprintf("; note: thread #%d has task %s (status=%s, assignee=%s, claimed_by=%s) — your session is in thread #%d, so complete_task cannot submit thread #%d's task",
		row.No, taskID, row.Status, orDash(row.Assignee), orDash(row.ClaimedBy), t.No, row.No)
}

func unmetDeps(ctx context.Context, q core.DB, task core.Task) []string {
	if task.Status != "pending" || task.ReadyAt != nil || len(task.DependsOn) == 0 {
		return nil
	}
	var out []string
	for _, id := range task.DependsOn {
		if d, err := core.TaskByID(ctx, q, task.ConversationID, id); err == nil && !task.DepMet(d.Status) {
			out = append(out, fmt.Sprintf("%s[%s]", d.ID, d.Status))
		}
	}
	return out
}

func (s *Service) complete(ctx context.Context, tx *core.Tx, task core.Task, out scheduler.Outcome) (Result, error) {
	if len(out.Pushed) > 0 {
		// before the review gate's claim (the commit's kick comes after): its brief reads the scope
		tx.AfterCommit(func(ctx context.Context) {
			if err := s.deliv.RecordScope(ctx, task.ConversationID, task.ID); err != nil {
				s.log.Warn("record review scope", "task", task.ID, "err", err)
			}
		})
	}
	task, err := s.sched.Complete(ctx, tx, task, out)
	if err != nil {
		return Result{}, err
	}
	res := protocol.CompleteTaskResult{TaskID: protocol.TaskID(task.ID), Status: protocol.TaskStatus(task.Status)}
	if out.HeadSHA != "" {
		res.HeadSHA = &out.HeadSHA
	}
	if out.Pushed != nil {
		res.Pushed = pushedList(out.Pushed)
	}
	done := okJSON(fmt.Sprintf("task %s submitted (%s)", task.ID, task.Status), res)
	done.EndsTask = true
	return done, nil
}

// pushBranch pushes the member's worktree HEAD to its member branch (a run: its run branch;
// never a read-only run's).
func (s *Service) pushBranch(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	if !s.orch.HasRepo(ctx, t.ProjectID) {
		return Result{}, refuse("the project has no GitHub repository; nothing to push")
	}
	if e := c.emp(); e.IsRun() && e.Run.ReadOnly {
		return Result{}, refuse("you are a read-only agent: your local branch is never pushed; report what you found with report_result")
	}
	meta := map[string]any{"then": "push_branch", "session_id": c.sc.Session.ID, "call_id": c.callID, "thread_id": t.ID}
	s.recordFor(ctx, tx, t, c.emp(), meta)
	if _, err := s.deliv.Push(ctx, tx, c.emp(), t, meta); err != nil {
		return Result{}, err
	}
	return Result{Wait: true}, nil
}

// pushDone continues complete_task / push_branch once every repository's push job of the call
// reported back (jobs of one call share a push group; the tool call row serializes them).
func (s *Service) pushDone(ctx context.Context, tx *core.Tx, meta map[string]any, r *protocol.GitResult) error {
	if err := s.recordPushed(ctx, tx, meta, r); err != nil {
		return err
	}
	sessionID, callID := str(meta["session_id"]), str(meta["call_id"])
	if sessionID == "" || callID == "" {
		return nil
	}
	waiting, err := s.lockWaitingCall(ctx, tx, sessionID, callID)
	if err != nil || !waiting {
		return err
	}
	outcomes, done, err := s.pushOutcomes(ctx, tx, meta, r)
	if err != nil || !done {
		return err
	}
	if f, ok := firstFailure(outcomes); ok && !failedCandidate(meta) {
		return s.Complete(ctx, tx, sessionID, callID, failText("%s", pushFailText(f, len(outcomes))))
	}
	if str(meta["then"]) == "complete" {
		return s.completeAfterPush(ctx, tx, meta, outcomes)
	}
	return s.pushBranchDone(ctx, tx, meta, outcomes)
}

// lockWaitingCall locks the tool call row and reports whether it is still waiting for its result.
func (s *Service) lockWaitingCall(ctx context.Context, tx *core.Tx, sessionID, callID string) (bool, error) {
	var rows []struct{ Status string }
	if err := toolCall(ctx, tx, sessionID, callID).Select("status").Clauses(core.ForUpdate).Find(&rows).Error; err != nil {
		return false, err
	}
	return len(rows) == 1 && (rows[0].Status == "running" || rows[0].Status == "waiting"), nil
}

// pushOutcomes returns the call's push results once all are in (done=false while some are missing).
func (s *Service) pushOutcomes(ctx context.Context, tx *core.Tx, meta map[string]any, r *protocol.GitResult) ([]delivery.PushOutcome, bool, error) {
	group := str(meta["push_group"])
	if group == "" { // a push queued before multi-repository support: one job, no repository name
		return []delivery.PushOutcome{single(r)}, true, nil
	}
	outcomes, err := delivery.PushGroup(ctx, tx, str(meta["node_id"]), group)
	if err != nil {
		return nil, false, err
	}
	for _, o := range outcomes {
		if !o.Done {
			return outcomes, false, nil
		}
	}
	return outcomes, true, nil
}

func single(r *protocol.GitResult) delivery.PushOutcome {
	o := delivery.PushOutcome{Done: true, OK: r.Ok, Result: *r}
	if r.HeadSHA != nil {
		o.SHA = *r.HeadSHA
	}
	return o
}

func firstFailure(outcomes []delivery.PushOutcome) (delivery.PushOutcome, bool) {
	for _, o := range outcomes {
		if !o.OK {
			return o, true
		}
	}
	return delivery.PushOutcome{}, false
}

func pushFailText(o delivery.PushOutcome, n int) string {
	text := delivery.PushError(&o.Result)
	if n > 1 && o.Repo != "" {
		text = "repository " + o.Repo + ": " + text
	}
	return text
}

// pushedRepos are the repositories that had commits to deliver (repo → sha) and the first sha.
// A legacy single push without a repository name gives a nil map.
func pushedRepos(outcomes []delivery.PushOutcome) (map[string]string, string) {
	first := ""
	var out map[string]string
	for _, o := range outcomes {
		if o.Unchanged || o.SHA == "" {
			continue
		}
		if first == "" {
			first = o.SHA
		}
		if o.Repo != "" {
			if out == nil {
				out = map[string]string{}
			}
			out[o.Repo] = o.SHA
		}
	}
	if out == nil && len(outcomes) > 0 && outcomes[0].Repo != "" {
		out = map[string]string{}
	}
	return out, first
}

func pushedList(pushed map[string]string) []protocol.PushedRepo {
	out := make([]protocol.PushedRepo, 0, len(pushed))
	for repo, sha := range pushed {
		out = append(out, protocol.PushedRepo{Repo: repo, HeadSHA: sha})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Repo < out[j].Repo })
	return out
}

func (s *Service) pushBranchDone(ctx context.Context, tx *core.Tx, meta map[string]any, outcomes []delivery.PushOutcome) error {
	sessionID, callID := str(meta["session_id"]), str(meta["call_id"])
	sc, err := core.SessionContextOf(ctx, tx, sessionID)
	if err != nil {
		return ignoreMissing(err)
	}
	t, err := core.ThreadByID(ctx, tx, str(meta["thread_id"]))
	if err != nil {
		return ignoreMissing(err)
	}
	branch := workBranch(sc.Employee, t)
	pushed, sha := pushedRepos(outcomes)
	res := protocol.PushBranchResult{Branch: branch, HeadSHA: sha, Pushed: pushedList(pushed)}
	if sha == "" {
		return s.Complete(ctx, tx, sessionID, callID, okJSON("no new commits to push", res))
	}
	return s.Complete(ctx, tx, sessionID, callID, okJSON("pushed to "+branch+pushedText(pushed), res))
}

func pushedText(pushed map[string]string) string {
	if len(pushed) == 0 {
		return ""
	}
	repos := make([]string, 0, len(pushed))
	for r := range pushed {
		repos = append(repos, r)
	}
	sort.Strings(repos)
	return " (" + strings.Join(repos, ", ") + ")"
}

func (s *Service) completeAfterPush(ctx context.Context, tx *core.Tx, meta map[string]any, outcomes []delivery.PushOutcome) error {
	pushed, sha := pushedRepos(okOutcomes(outcomes))
	out := scheduler.Outcome{OK: !failedCandidate(meta), Summary: str(meta["summary"]), HeadSHA: sha, Pushed: pushed}
	if str(meta["target_branch"]) != "" && out.OK {
		tx.AfterCommit(func(ctx context.Context) { go s.landThenComplete(context.WithoutCancel(ctx), meta, out) })
		return nil // the panel branch is checked and moved outside the transaction first
	}
	return s.completeWith(ctx, tx, meta, out)
}

// completeWith completes the task of a complete_task call that pushed, and answers the call.
func (s *Service) completeWith(ctx context.Context, tx *core.Tx, meta map[string]any, out scheduler.Outcome) error {
	sessionID, callID := str(meta["session_id"]), str(meta["call_id"])
	task, err := core.LockTask(ctx, tx, str(meta["thread_id"]), str(meta["task_id"]))
	if err != nil {
		return s.Complete(ctx, tx, sessionID, callID, failText("the task no longer exists"))
	}
	if !workable[task.Status] {
		return s.Complete(ctx, tx, sessionID, callID, failText("task %s is already %s", task.ID, task.Status))
	}
	var res Result
	err = tx.Savepoint(ctx, func(sub *core.Tx) error {
		var cerr error
		res, cerr = s.complete(ctx, sub, task, out)
		return cerr
	})
	if err != nil {
		res = failure(err)
	}
	return s.Complete(ctx, tx, sessionID, callID, res)
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// listTeam lists the thread's team (lead, project members it can work with) and their current task.
func (s *Service) listTeam(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	emps, err := core.ThreadTeam(ctx, tx, t)
	if err != nil {
		return Result{}, err
	}
	out := protocol.ListTeamResult{Members: []protocol.TeamMember{}}
	var lines []string
	for _, e := range emps {
		m := s.member(ctx, tx, t, e)
		out.Members = append(out.Members, m)
		lines = append(lines, fmt.Sprintf("%s (%s) %s%s", e.Name, deref(m.Title), deref(m.Status), memberCommands(ctx, tx, e)))
	}
	return okJSON(strings.Join(lines, "\n"), out), nil
}

// memberCommands names a member's custom commands for list_team: a send_message that starts
// with one is expanded for that member.
func memberCommands(ctx context.Context, tx *core.Tx, e core.Employee) string {
	if e.Tier != "member" {
		return ""
	}
	cmds, err := composer.EmployeeCommands(ctx, tx, e, composer.RoleOf(ctx, tx, e))
	if err != nil || len(cmds) == 0 {
		return ""
	}
	return "; commands (start a send_message with one): " + composer.Names(cmds)
}

func (s *Service) member(ctx context.Context, tx *core.Tx, t core.Thread, e core.Employee) protocol.TeamMember {
	title := e.Spec.Title
	typ := protocol.TeamMemberType(runtimes.Of(e.Runtime).TeamType)
	m := protocol.TeamMember{Name: e.Name, Role: e.Role, Title: &title, Type: &typ}
	if a, ok := e.Agent(); ok {
		m.Agent = &a.ID
	}
	if task, err := core.CurrentTaskOf(ctx, tx, e); err == nil && task.ConversationID != t.ID {
		busy := "busy in another thread"
		m.Status = &busy
	} else if err == nil {
		st := "working on " + task.ID
		m.TaskID, m.Status = &task.ID, &st
	} else {
		idle := "idle"
		m.Status = &idle
	}
	if e.NodeID != nil {
		var n store.Node
		if tx.Gorm(ctx).Select("name").Where("id = ?", *e.NodeID).Take(&n).Error == nil {
			m.Node = &n.Name
		}
	}
	return m
}

// getTask shows one task of the thread.
func (s *Service) getTask(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.GetTaskInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	task, err := core.TaskByID(ctx, tx, t.ID, string(in.TaskID))
	if err != nil {
		return Result{}, refuse("no task %s", in.TaskID)
	}
	if err := s.groupTaskWall(ctx, tx, t, c.emp(), task); err != nil {
		return Result{}, err
	}
	kind := protocol.TaskKind(task.Kind)
	wait := protocol.DepWait(task.DepWait)
	out := protocol.GetTaskResult{TaskID: protocol.TaskID(task.ID), Status: protocol.TaskStatus(task.Status),
		Instruction: task.Instruction, Kind: &kind, Assignee: &task.Assignee, DependsOn: taskIDs(task.DependsOn), DepWait: &wait, Summary: &task.Summary}
	if task.ClaimedBy != "" {
		out.ClaimedBy = &task.ClaimedBy
	}
	if title := mainTitle(ctx, tx, task); title != "" {
		out.Main = &title
	}
	text := fmt.Sprintf("%s [%s] %s\n%s", task.ID, task.Status, orDash(task.ClaimedBy), task.Instruction)
	if task.Summary != "" {
		text += "\nResult: " + task.Summary
	}
	return okJSON(text, out), nil
}

// requestReview asks a teammate to review the current task and waits for the verdict.
func (s *Service) requestReview(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.RequestReviewInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if in.Reviewer == c.emp().Name {
		return Result{}, refuse("you cannot ask yourself for a review")
	}
	if err := s.groupWall(ctx, tx, t, c.emp(), in.Reviewer); err != nil {
		return Result{}, err
	}
	parent := ""
	branch := orchestrator.MemberBranch(t.No, c.emp().Name)
	if cur, err := core.CurrentTask(ctx, tx, t.ID, c.emp().Name); err == nil {
		parent = cur.ID
	}
	text := fmt.Sprintf("%s 请你审查分支 %s：\n%s\n通过用 complete_task(status=done) 写结论，有问题用 status=failed 说明。", c.emp().Name, branch, in.Summary)
	task, _, err := s.sched.Assign(ctx, tx, scheduler.Assignment{Thread: t, Assignee: in.Reviewer, Instruction: text,
		Kind: "review", Parent: parent, CreatedBy: c.emp().Name, Priority: 60})
	if err != nil {
		return Result{}, err
	}
	return Result{Wait: true, WaitMeta: map[string]any{"waiting_task": task.ID, "thread_id": t.ID}}, nil
}

// assignSubtask creates a subtask under the member's current task (can_delegate).
func (s *Service) assignSubtask(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.AssignSubtaskInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if in.Assignee == c.emp().Name {
		return Result{}, refuse("you cannot assign to yourself")
	}
	if err := s.groupWall(ctx, tx, t, c.emp(), in.Assignee); err != nil {
		return Result{}, err
	}
	parent, mainID := "", ""
	if cur, err := core.CurrentTask(ctx, tx, t.ID, c.emp().Name); err == nil {
		parent = cur.ID
		if cur.MainTaskID != nil {
			mainID = *cur.MainTaskID
		}
	}
	files, err := s.useAttachments(ctx, tx, c, in.Attachments)
	if err != nil {
		return Result{}, err
	}
	task, _, err := s.sched.Assign(ctx, tx, scheduler.Assignment{Thread: t, Assignee: in.Assignee, Instruction: in.Instruction,
		Main: mainID, Parent: parent, CreatedBy: c.emp().Name, Attachments: files})
	if err != nil {
		return Result{}, err
	}
	return okJSON("subtask "+task.ID+" created"+carried(files), protocol.AssignSubtaskResult{TaskID: protocol.TaskID(task.ID)}), nil
}

// waitTask blocks until a task finishes.
func (s *Service) waitTask(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.WaitTaskInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	task, err := core.TaskByID(ctx, tx, t.ID, string(in.TaskID))
	if err != nil {
		return Result{}, refuse("no task %s", in.TaskID)
	}
	if task.Finished() {
		return outcomeOf(task, protocol.ToolWaitTask), nil
	}
	return Result{Wait: true, WaitMeta: map[string]any{"waiting_task": task.ID, "thread_id": t.ID}}, nil
}

func outcomeOf(task core.Task, tool string) Result {
	text := fmt.Sprintf("%s %s: %s", task.ID, task.Status, task.Summary)
	if tool == protocol.ToolRequestReview {
		return okJSON(text, protocol.RequestReviewResult{TaskID: protocol.TaskID(task.ID), Status: protocol.TaskStatus(task.Status),
			Result: task.Summary})
	}
	return okJSON(text, protocol.WaitTaskResult{TaskID: protocol.TaskID(task.ID), Status: protocol.TaskStatus(task.Status),
		Result: task.Summary})
}

// taskFinished answers wait_task / request_review calls waiting on a task and closes the task's
// open cards (scheduler hook).
func (s *Service) taskFinished(ctx context.Context, tx *core.Tx, task core.Task) error {
	var ws []struct{ SessionID, CallID, Tool string }
	err := tx.Gorm(ctx).Table("at_tool_calls").Select("session_id, call_id, tool").
		Where("status = 'waiting' AND result->>'waiting_task' = ? AND result->>'thread_id' = ?", task.ID, task.ConversationID).
		Find(&ws).Error
	if err != nil {
		return err
	}
	for _, w := range ws {
		if err := s.Complete(ctx, tx, w.SessionID, w.CallID, outcomeOf(task, w.Tool)); err != nil {
			return err
		}
	}
	return s.closeTaskCards(ctx, tx, task)
}
