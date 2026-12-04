package scheduler

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// Outcome is what a member reports with complete_task.
type Outcome struct {
	OK      bool
	Summary string
	HeadSHA string
	Pushed  map[string]string // repo → pushed head sha (nil: leave the task's record alone)
}

// Complete applies complete_task (after the platform pushed the branch) and returns the task.
func (s *Scheduler) Complete(ctx context.Context, tx *core.Tx, task core.Task, out Outcome) (core.Task, error) {
	before := task.Pushed // the commits of an earlier hand-in (reworkSubmitted)
	set := map[string]any{"summary": out.Summary, "head_sha": out.HeadSHA, "nudges": 0}
	if out.Pushed != nil {
		set["pushed"] = out.Pushed
	}
	task, err := core.UpdateTask(ctx, tx, task, set)
	if err != nil {
		return task, err
	}
	switch {
	case isGateTask(task):
		return s.gateResult(ctx, tx, task, out)
	case task.Group != "":
		return s.completeGroup(ctx, tx, task, out)
	case !out.OK:
		return s.failOrRetry(ctx, tx, task, out.Summary)
	case isSubtask(task):
		return s.finish(ctx, tx, task, "done")
	case task.TargetBranch != "":
		if task, err = s.landOnPanel(ctx, tx, task, out); err != nil {
			return task, err
		}
	}
	return s.completeWork(ctx, tx, task, before)
}

// IsGateTask exposes isGateTask.
func IsGateTask(t core.Task) bool { return isGateTask(t) }

func isGateTask(t core.Task) bool {
	return (t.Kind == "review" || t.Kind == "decision") && t.CreatedBy == "platform"
}

// completeWork: without a repository the task is done; with one it waits for review and the merge
// queue. before is what the task had pushed when it was handed in earlier (nil: never).
func (s *Scheduler) completeWork(ctx context.Context, tx *core.Tx, task core.Task, before map[string]string) (core.Task, error) {
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return task, err
	}
	if !s.orch.HasRepo(ctx, th.ProjectID) {
		task, err = s.finish(ctx, tx, task, "done")
		if err != nil {
			return task, err
		}
		return task, s.notifyResult(ctx, tx, th, task, fmt.Sprintf("[Task %s · %s · done] %s", task.ID, task.ClaimedBy, task.Summary))
	}
	task, err = s.setStatus(ctx, tx, task, "review")
	if err != nil {
		return task, err
	}
	if err := s.reworkSubmitted(ctx, tx, th, task, before); err != nil {
		return task, err
	}
	return task, s.afterWork(ctx, tx, th, task)
}

// afterWork opens the review gate when a reviewer exists, else tells the lead.
func (s *Scheduler) afterWork(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task) error {
	d, err := core.DeliveryOf(ctx, tx, th.ProjectID)
	if err != nil {
		return err
	}
	role, err := gateRole(ctx, tx, th, "review")
	if err != nil {
		return err
	}
	if d.Gates.Review && role != "" {
		return s.openGate(ctx, tx, th, task, "review", role)
	}
	if !hasCommits(task) {
		return s.doneUnchanged(ctx, tx, th, task, fmt.Sprintf("[Task %s · %s · done] %s", task.ID, task.ClaimedBy, task.Summary))
	}
	return s.notifyResult(ctx, tx, th, task, fmt.Sprintf("[Task %s · %s · done] %s\n分支：%s%s", task.ID, task.ClaimedBy, task.Summary, task.Branch, pushedNote(task)))
}

// gateRole is the role of the member responsible for a gate: a project member's, else one of
// the thread's legacy members ("" when none).
func gateRole(ctx context.Context, q core.DB, th core.Thread, gate string) (string, error) {
	staff, err := core.ProjectMembers(ctx, q, th.ProjectID)
	if err != nil {
		return "", err
	}
	legacy, err := core.ThreadEmployees(ctx, q, th.ID)
	for _, e := range append(staff, legacy...) {
		if e.Tier == "member" && e.Spec.Gate == gate {
			return e.Role, err
		}
	}
	return "", err
}

func (s *Scheduler) openGate(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task, kind, role string) error {
	verb := map[string]string{"review": "审查", "decision": "决策"}[kind]
	text := fmt.Sprintf("%s %s 的任务 %s（分支 %s）。\n原任务：%s\n成员总结：%s\n%s"+
		"通过用 complete_task(status=done) 写结论；驳回用 status=failed 写原因。"+
		"工作目录不是被审提交（平台没准备好）时不要审、不要驳回，用 status=platform_error 上报。",
		verb, task.ClaimedBy, task.ID, task.Branch, task.Instruction, task.Summary, reviewedNote(task))
	gate, err := core.InsertTask(ctx, tx, core.NewTask{Thread: th, MainTaskID: task.MainTaskID, Assignee: role, Role: role,
		Kind: kind, Instruction: text, Parent: task.ID, Priority: 50, CreatedBy: "platform"})
	if err != nil {
		return err
	}
	if err := tx.EmitTask(ctx, gate); err != nil {
		return err
	}
	if kind == "decision" {
		if _, err := s.setStatus(ctx, tx, task, "decision"); err != nil {
			return err
		}
	}
	s.kickAfter(tx, th.ProjectID)
	return nil
}

// gateResult handles the reviewer's or decider's verdict on the parent task.
func (s *Scheduler) gateResult(ctx context.Context, tx *core.Tx, gate core.Task, out Outcome) (core.Task, error) {
	final := "done"
	if !out.OK {
		final = "failed"
	}
	gate, err := s.finish(ctx, tx, gate, final)
	if err != nil {
		return gate, err
	}
	parent, err := core.LockTask(ctx, tx, gate.ConversationID, gate.Parent)
	if err != nil {
		return gate, ignoreMissing(err)
	}
	th, err := core.ThreadByID(ctx, tx, gate.ConversationID)
	if err != nil {
		return gate, err
	}
	if !out.OK {
		return gate, s.rejected(ctx, tx, th, parent, gate)
	}
	return gate, s.passed(ctx, tx, th, parent, gate)
}

func (s *Scheduler) passed(ctx context.Context, tx *core.Tx, th core.Thread, parent, gate core.Task) error {
	d, err := core.DeliveryOf(ctx, tx, th.ProjectID)
	if err != nil {
		return err
	}
	role, err := gateRole(ctx, tx, th, "decision")
	if err != nil {
		return err
	}
	if gate.Kind == "review" && d.Gates.Decision && role != "" {
		return s.openGate(ctx, tx, th, parent, "decision", role)
	}
	if !hasCommits(parent) {
		return s.doneUnchanged(ctx, tx, th, parent, passedText(parent, gate))
	}
	if parent.Status == "decision" {
		if parent, err = s.setStatus(ctx, tx, parent, "review"); err != nil {
			return err
		}
	}
	text := passedText(parent, gate) + "\n分支：" + parent.Branch
	if parent.MergeFix() {
		text += s.enqueueFix(ctx, tx, th, parent)
	}
	return s.notifyResult(ctx, tx, th, parent, text)
}

// enqueueFix queues a merge fix that passed its gates at once: queueing it is all the lead would
// do. A refusal is left to the lead.
func (s *Scheduler) enqueueFix(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task) string {
	if err := tx.Savepoint(ctx, func(sub *core.Tx) error { return s.EnqueueFix(ctx, sub, th, task) }); err != nil {
		return fmt.Sprintf("\n平台建的合并修复任务自动入队失败（%v），请 enqueue_merge(task_id=%s)。", err, task.ID)
	}
	return "\n平台建的合并修复任务，已自动进合并队列，不用再 enqueue_merge。"
}

// doneUnchanged: a task that passed its gates (or has none) without pushing a commit (research,
// read-only work) has nothing to merge, so it is done at once and the tasks waiting on it start.
// head opens the note to the lead.
func (s *Scheduler) doneUnchanged(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task, head string) error {
	task, err := s.finish(ctx, tx, task, "done")
	if err != nil {
		return err
	}
	return s.notifyResult(ctx, tx, th, task, head+"\n无代码提交，已直接完成（不进合并队列）。")
}

func passedText(parent, gate core.Task) string {
	return fmt.Sprintf("[Task %s · %s · done] %s\n%s（%s）：通过。%s",
		parent.ID, parent.ClaimedBy, parent.Summary, gateName(gate), gate.ClaimedBy, gate.Summary)
}

// hasCommits reports whether the task pushed work to merge.
func hasCommits(t core.Task) bool { return len(reviewedSHAs(t)) > 0 }

func gateName(t core.Task) string {
	if t.Kind == "decision" {
		return msg.K("决策")
	}
	return msg.K("审查")
}

// rejected puts a reviewed task back into the queue as rework reserved for its member for
// ReserveFor (shared-members.md §4.1): it claims it again when free, with the verdict in the
// brief; after that another member of the role may take it over. The lead is informed.
func (s *Scheduler) rejected(ctx context.Context, tx *core.Tx, th core.Thread, parent, gate core.Task) error {
	text := fmt.Sprintf("[%s %s · %s · rejected] %s", gateName(gate), gate.ID, gate.ClaimedBy, gate.Summary)
	if gate.Kind == "decision" {
		return s.notifyResult(ctx, tx, th, parent, text+fmt.Sprintf("\n任务 %s 等你决定。", parent.ID))
	}
	parent, err := core.RequeueTask(ctx, tx, parent, reworkOf(parent.ClaimedBy))
	if err != nil {
		return err
	}
	if err := tx.EmitTask(ctx, parent); err != nil {
		return err
	}
	s.kickAfter(tx, th.ProjectID)
	notified, err := s.warnRework(ctx, tx, th, parent, gate.Summary)
	if err != nil {
		return err
	}
	waiting, err := waitingNote(ctx, tx, parent, notified)
	if err != nil {
		return err
	}
	return s.notifyResult(ctx, tx, th, parent, text+fmt.Sprintf("\n任务 %s 已退回队列，预留给 %s 返工。", parent.ID, parent.ReservedFor)+waiting)
}

// waitingNote names the unfinished tasks that wait on a task sent back to rework (directly or
// through others) by what they do meanwhile, so the lead sees what the rework holds up ("" for
// none): pending ones wait, the notified ones (warnRework) go on from the old commit, a blocked
// one never resumes by itself.
func waitingNote(ctx context.Context, tx *core.Tx, task core.Task, notified []string) (string, error) {
	down, err := core.OpenDownstream(ctx, tx, task.ConversationID, task.ID)
	if err != nil {
		return "", err
	}
	groups := map[string][]core.Task{}
	for _, d := range down {
		g := waitingGroup(d, notified)
		groups[g] = append(groups[g], d)
	}
	note := ""
	for _, l := range waitingLines {
		if len(groups[l.group]) > 0 {
			note += fmt.Sprintf(l.format, l.names(groups[l.group]))
		}
	}
	return note, nil
}

func waitingGroup(d core.Task, notified []string) string {
	switch {
	case d.Status == "blocked":
		return "blocked"
	case slices.Contains(notified, d.ID):
		return "notified"
	case d.Status == "pending":
		return "pending"
	}
	return "other"
}

// waitingLines are waitingNote's lines, one per group of tasks.
var waitingLines = []struct {
	group, format string
	names         func([]core.Task) string
}{
	{"pending", "\n下游 %s继续等它返工完成；其中不必等它的，可以用 set_task_deps 改掉依赖。", withStatus},
	{"notified", "\n下游 %s 已基于它的旧提交在做，已通知成员先继续、返工后合并新提交。", idsOf},
	{"other", "\n下游 %s已基于它的旧提交推进。", withStatus},
	{"blocked", "\n下游 %s 已卡住（blocked），不会自动恢复，需要你处理。", idsOf},
}

func idsOf(tasks []core.Task) string {
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	return strings.Join(ids, "、")
}

func withStatus(tasks []core.Task) string {
	names := make([]string, len(tasks))
	for i, t := range tasks {
		names[i] = fmt.Sprintf("%s（%s）", t.ID, t.Status)
	}
	return strings.Join(names, "、")
}

// reworkOf is the change that returns a task to the queue reserved for member.
func reworkOf(member string) map[string]any {
	return map[string]any{"claimed_by": "", "claimed_at": nil, "nudges": 0,
		"reserved_for": member, "reserved_until": time.Now().Add(ReserveFor).UTC()}
}

// Reserve reserves a new task (a merge conflict or CI fix) for the member whose work it fixes.
func (s *Scheduler) Reserve(ctx context.Context, tx *core.Tx, task core.Task, member string) (core.Task, error) {
	return core.UpdateTask(ctx, tx, task, map[string]any{"reserved_for": member,
		"reserved_until": time.Now().Add(ReserveFor).UTC()})
}

// failOrRetry returns a failed task to the pool until MaxAttempts, then fails it and tells the lead.
func (s *Scheduler) failOrRetry(ctx context.Context, tx *core.Tx, task core.Task, reason string) (core.Task, error) {
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return task, err
	}
	who := task.ClaimedBy
	if task.Attempt+1 < MaxAttempts {
		task, err = core.RequeueTask(ctx, tx, task, map[string]any{"claimed_by": "", "attempt": task.Attempt + 1, "claimed_at": nil})
		if err != nil {
			return task, err
		}
		s.kickAfter(tx, th.ProjectID)
		return task, tx.EmitTask(ctx, task)
	}
	task, err = core.UpdateTask(ctx, tx, task, map[string]any{"attempt": task.Attempt + 1})
	if err != nil {
		return task, err
	}
	task, err = s.finish(ctx, tx, task, "failed")
	if err != nil {
		return task, err
	}
	return task, s.notifyResult(ctx, tx, th, task, fmt.Sprintf("[Task %s · %s · failed] %s", task.ID, who, reason))
}

// setStatus changes a task's status and emits it.
func (s *Scheduler) setStatus(ctx context.Context, tx *core.Tx, task core.Task, st string) (core.Task, error) {
	task, err := core.SetTaskStatus(ctx, tx, task, st)
	if err != nil {
		return task, err
	}
	s.touchMember(ctx, tx, task)
	return task, tx.EmitTask(ctx, task)
}

// finish moves a task to a final state: plan step auto-tick, waiters, a new pass of the pool
// (core.SetTaskStatus makes the dependents of a done task ready).
func (s *Scheduler) finish(ctx context.Context, tx *core.Tx, task core.Task, final string) (core.Task, error) {
	task, err := s.setStatus(ctx, tx, task, final)
	if err != nil {
		return task, err
	}
	if err := s.tickMain(ctx, tx, task); err != nil {
		return task, err
	}
	if err := s.TaskFinished(ctx, tx, task); err != nil {
		return task, err
	}
	if err := s.panelTaskEnded(ctx, tx, task); err != nil {
		return task, err
	}
	if final == "failed" || final == "cancelled" {
		if err := s.cancelGates(ctx, tx, task); err != nil {
			return task, err
		}
		if err := s.blockDependents(ctx, tx, task); err != nil {
			return task, err
		}
	}
	if err := s.AfterFinish(ctx, tx, task); err != nil {
		return task, err
	}
	if final == "done" {
		if err := s.CheckParallel(ctx, tx, task.ConversationID); err != nil {
			return task, err
		}
	}
	return task, s.kickTaskAfter(ctx, tx, task)
}

var finalWord = map[string]string{"failed": "失败了", "cancelled": "被取消了"}

// cancelGates cancels the review / decision tasks still open on a task that failed or was
// cancelled: there is nothing left to review, and an open gate would hold the thread's end
// (every task must be finished) with nobody to close it.
func (s *Scheduler) cancelGates(ctx context.Context, tx *core.Tx, task core.Task) error {
	gates, err := core.OpenGates(ctx, tx, task.ConversationID, task.ID)
	if err != nil {
		return err
	}
	for _, g := range gates {
		if _, err := s.Cancel(ctx, tx, g, fmt.Sprintf("所%s的任务 %s %s。", gateName(g), task.ID, finalWord[task.Status])); err != nil {
			return err
		}
	}
	return nil
}

// blockDependents marks blocked the pending tasks that wait on a failed or cancelled task, and
// the ones waiting on those: they could never start (a dependency must be done), so instead of
// sitting in the pool unseen they show as blocked and the lead decides what happens to them.
// The soft dependents already started on it are not stopped (warnStarted); the lead hears of
// both in one note.
func (s *Scheduler) blockDependents(ctx context.Context, tx *core.Tx, task core.Task) error {
	ids, err := s.blockChain(ctx, tx, task, nil)
	if err != nil {
		return err
	}
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return err
	}
	started, err := s.warnStarted(ctx, tx, th, task, task, nil)
	if err != nil || len(ids)+len(started) == 0 {
		return err
	}
	note := fmt.Sprintf("[Task %s · %s]", task.ID, finalWord[task.Status])
	if len(ids) > 0 {
		note += fmt.Sprintf(" 依赖它的 %s 已标为 blocked，不会自动开始。"+
			"需要的话 cancel_task 掉它们，再用 assign_task 重新拆（depends_on 写新任务）；也可以让用户在任务页重试。", strings.Join(ids, "、"))
	}
	if len(started) > 0 {
		note += fmt.Sprintf("\n已基于它的提交开工的 %s没有停，在做的成员已收到暂停消息。"+
			"由你决定：cancel_task 掉，让它们把上游的改动一并做掉，或者回退掉上游的改动。", taskStates(started))
	}
	return s.notifyLead(ctx, tx, th, note)
}

func (s *Scheduler) blockChain(ctx context.Context, tx *core.Tx, task core.Task, ids []string) ([]string, error) {
	deps, err := core.PendingDependents(ctx, tx, task.ConversationID, task.ID)
	if err != nil {
		return ids, err
	}
	for _, d := range deps {
		if d, err = s.setStatus(ctx, tx, d, "blocked"); err != nil {
			return ids, err
		}
		if ids, err = s.blockChain(ctx, tx, d, append(ids, d.ID)); err != nil {
			return ids, err
		}
	}
	return ids, nil
}

// Finish exposes finish (merge queue: merged task → done).
func (s *Scheduler) Finish(ctx context.Context, tx *core.Tx, task core.Task, final string) (core.Task, error) {
	return s.finish(ctx, tx, task, final)
}

// SetStatus exposes setStatus (merge queue: merging, conflict fix).
func (s *Scheduler) SetStatus(ctx context.Context, tx *core.Tx, task core.Task, st string) (core.Task, error) {
	return s.setStatus(ctx, tx, task, st)
}

// tickMain ticks the plan step when all its tasks are done.
func (s *Scheduler) tickMain(ctx context.Context, tx *core.Tx, task core.Task) error {
	if task.MainTaskID == nil {
		return nil
	}
	changed, err := core.AutoCompleteMain(ctx, tx, task.ConversationID, *task.MainTaskID)
	if err != nil || !changed {
		return err
	}
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return err
	}
	if err := tx.EmitMainTasks(ctx, th); err != nil {
		return err
	}
	return tx.EmitThread(ctx, th.ID)
}

// TickMain exposes tickMain (a task assigned under a step moves it to doing).
func (s *Scheduler) TickMain(ctx context.Context, tx *core.Tx, task core.Task) error {
	return s.tickMain(ctx, tx, task)
}

func (s *Scheduler) touchMember(ctx context.Context, tx *core.Tx, task core.Task) {
	if task.ClaimedBy == "" {
		return
	}
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return
	}
	e, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, task.ClaimedBy)
	if err != nil {
		return
	}
	s.orch.Touch(tx, e.ID, "task:"+task.ID)
	if e.ProjectMember() && task.Status != "claimed" && task.Status != "running" {
		tx.AfterCommit(func(ctx context.Context) { s.orch.Released(ctx, e) })
	}
}

// kickAfter asks for a pass over the project's queue after the commit.
func (s *Scheduler) kickAfter(tx *core.Tx, projectID string) {
	tx.AfterCommit(func(ctx context.Context) { s.Kick(ctx, projectID) })
}

// kickTaskAfter asks for a pass over the queue of the task's project after the commit.
func (s *Scheduler) kickTaskAfter(ctx context.Context, tx *core.Tx, task core.Task) error {
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return err
	}
	s.kickAfter(tx, th.ProjectID)
	return nil
}

// notifyLead sends a platform note to the thread's lead (priority later), refreshing its worktree first.
func (s *Scheduler) notifyLead(ctx context.Context, tx *core.Tx, th core.Thread, text string) error {
	return s.leadNote(ctx, tx, th, text, nil, core.EventFromText(text))
}

// notifyResult tells the lead the result of a task with a note marked core.ResultMeta: one that
// does not reach the lead's session is sent again (resendResults).
func (s *Scheduler) notifyResult(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task, text string) error {
	return s.leadNote(ctx, tx, th, text, map[string]any{core.ResultMeta: task.ID}, resultEvent(task, text))
}

// resultEvent is the system event of a task result: a task event linking the task, also for a
// gate's verdict ("[审查 t4 · reviewer-1 · rejected] …" about the parent).
func resultEvent(task core.Task, text string) core.SystemEvent {
	ev := core.EventFromText(text)
	if ev.Type != core.EventTask {
		ev = core.SystemEvent{Type: core.EventTask, Title: ev.Title}
		if title, ok := strings.CutSuffix(ev.Title, " · rejected"); ok {
			ev.Title, ev.Status = title, "rejected"
		}
	}
	ev.Ref = &core.SystemEventRef{TaskID: task.ID}
	return ev
}

// leadNote delivers a platform note (the system event ev) to the thread's lead, recorded with meta
// when given. A failed worktree refresh only costs the refresh: it must not roll back the result
// the note reports.
func (s *Scheduler) leadNote(ctx context.Context, tx *core.Tx, th core.Thread, text string, meta map[string]any, ev core.SystemEvent) error {
	lead, err := core.Lead(ctx, tx, th.ID)
	if err != nil {
		return ignoreMissing(err)
	}
	if err := tx.Savepoint(ctx, func(sub *core.Tx) error { return s.orch.RefreshWorktree(ctx, sub, lead) }); err != nil {
		s.log.Warn("refresh lead worktree", "thread_id", th.ID, "err", err)
	}
	d := orchestrator.Delivery{Text: text, Kind: "system", Priority: "later", Event: &ev}
	if meta != nil {
		meta["to"] = lead.Name
		d.Record = core.EventRecord(th.ID, text, ev, meta)
	}
	_, err = s.orch.Deliver(ctx, tx, lead, d)
	return err
}

// NotifyLead exposes notifyLead.
func (s *Scheduler) NotifyLead(ctx context.Context, tx *core.Tx, th core.Thread, text string) error {
	return s.notifyLead(ctx, tx, th, text)
}

// isSubtask reports a task a member created for another (assign_subtask, request_review):
// its result goes back to that member, not to the lead or the merge queue.
func isSubtask(t core.Task) bool {
	return t.Parent != "" && t.CreatedBy != "" && t.CreatedBy != "lead" && t.CreatedBy != "platform"
}

// pushedNote names the repositories a task pushed ("" when it pushed none).
func pushedNote(t core.Task) string {
	if len(t.Pushed) == 0 {
		return ""
	}
	repos := make([]string, 0, len(t.Pushed))
	for r := range t.Pushed {
		repos = append(repos, r)
	}
	sort.Strings(repos)
	return "（改动的仓库：" + strings.Join(repos, "、") + "）"
}

// reviewedNote names the commits under review (what the task pushed, per repository).
func reviewedNote(t core.Task) string {
	shas := reviewedSHAs(t)
	if len(shas) == 0 {
		return ""
	}
	repos := make([]string, 0, len(shas))
	for r := range shas {
		repos = append(repos, r)
	}
	sort.Strings(repos)
	var b strings.Builder
	b.WriteString("被审提交：")
	for i, r := range repos {
		if i > 0 {
			b.WriteString("、")
		}
		if r != "" {
			b.WriteString(r + " ")
		}
		b.WriteString(shas[r])
	}
	b.WriteString("\n")
	return b.String()
}
