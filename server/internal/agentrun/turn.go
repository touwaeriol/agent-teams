package agentrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// maxRetries is how often the platform reopens or nudges a run on its own (§7: once). The observer's
// starts over a little more often: a daemon upgrade alone may cut it twice (the turn, then an open
// the draining daemon refuses).
const (
	maxRetries         = 1
	maxObserverRetries = 3
)

// retried reports a run the platform does not reopen or nudge again.
func retried(run core.AgentRun) bool {
	if run.Observer() {
		return run.Attempts >= maxObserverRetries
	}
	return run.Attempts >= maxRetries
}

// summaryLimit cuts a result's summary (characters).
const summaryLimit = 4000

// replyTTL keeps a run's last reply for its result.
const replyTTL = 48 * time.Hour

func replyKey(runID string) string { return "runreply:" + runID }

// Reply keeps a run's latest final reply: the summary of a result without report_result.
func (e *Engine) Reply(ctx context.Context, run core.AgentRun, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if err := e.orch.KV.Set(ctx, replyKey(run.ID), text, replyTTL); err != nil {
		e.log.Warn("keep sub-agent reply", "run_id", run.ID, "err", err)
	}
}

func (e *Engine) lastReply(ctx context.Context, runID string) string {
	text, _, _ := e.orch.KV.Get(ctx, replyKey(runID))
	return text
}

// TurnEnded runs in the transaction of a run session's turn_ended (engine router, instead of the
// scheduler): with no held-back message, wake-up, blocking card or waiting call pending, a run
// that called report_result is handed in: its branch is pushed first (PushDone completes it with
// the pushed commits), a read-only run completes at once. One that did not keeps running and is
// reminded (remind), unless it waits in a background task. A failed turn is nudged once, then
// the run fails.
func (e *Engine) TurnEnded(ctx context.Context, tx *core.Tx, sc core.SessionContext, verdict string) error {
	if !sc.Employee.IsRun() {
		return nil
	}
	run, err := core.LockAgentRun(ctx, tx, sc.Employee.Run.UserID, sc.Employee.Run.ID)
	if err != nil || !working(run.Status) || halted(run) { // paused: Resume sends it on
		return ignoreMissing(err)
	}
	if verdict == TurnFailed {
		return e.turnFailed(ctx, tx, run)
	}
	if sent, err := e.sessions.FlushRun(ctx, tx, run); err != nil || sent || verdict == TurnCut {
		return err // a cut turn (the platform interrupted it) is no hand-in, but what it held goes out
	}
	if waiting, err := core.RunWaiting(ctx, tx, run, sc.Session.ID); err != nil || waiting {
		return err
	}
	switch {
	case reported(run):
		return e.handIn(ctx, tx, run)
	case sc.Session.BackgroundTasks > 0:
		return nil // waits in a background task: its end opens the next turn by itself
	}
	return e.remind(ctx, tx, run)
}

// maxReminders is how often in a row a run whose turn ended without report_result is reminded
// before the lead is told; its timeout ends it after that.
const maxReminders = 2

const reminderNote = "（平台）你的回合结束了，但还没调用 report_result，run 不会因此结束。没做完就继续做；" +
	"做完了先 git commit + push，再调用 report_result 交付。需要等待就用后台命令（run_in_background，结束时会自动叫醒你），或先 schedule_create 设唤醒再结束回合。"

// The count lives in the KV (like the last reply: short-lived, no column for it), written after
// commit so a retried transaction counts once; report_result and a message reset it.
func reminderKey(runID string) string { return "runremind:" + runID }

// remind answers a turn that ended without report_result: the run keeps running and gets the
// reminder maxReminders times in a row, then the lead is told once.
func (e *Engine) remind(ctx context.Context, tx *core.Tx, run core.AgentRun) error {
	raw, _, _ := e.orch.KV.Get(ctx, reminderKey(run.ID))
	n, _ := strconv.Atoi(raw)
	var err error
	switch {
	case n > maxReminders:
		return nil
	case n == maxReminders && run.Observer():
		_, err = e.fail(ctx, tx, run, protocol.AgentErrorKindAgentFailed, "没有交出检查结果")
	case n == maxReminders:
		err = e.leadUnreported(ctx, tx, run)
	default:
		_, err = e.send(ctx, tx, run, orchestrator.Delivery{Text: reminderNote, Kind: "system", Priority: "now"})
		if noNode(err) {
			_, err = e.requeue(ctx, tx, run, core.RunChange{}, beforeStart+reminderNote, err)
		}
	}
	if err != nil {
		return err
	}
	tx.AfterCommit(func(ctx context.Context) {
		if err := e.orch.KV.Set(ctx, reminderKey(run.ID), strconv.Itoa(n+1), replyTTL); err != nil {
			e.log.Warn("count sub-agent reminder", "run_id", run.ID, "err", err)
		}
	})
	return nil
}

func (e *Engine) leadUnreported(ctx context.Context, tx *core.Tx, run core.AgentRun) error {
	t, err := core.ThreadByID(ctx, tx, run.ThreadID)
	if err != nil {
		return err
	}
	text := fmt.Sprintf("%s 回合结束但没有调用 report_result，已提醒 %d 次仍未汇报；可以 message_agent 让它继续，或 cancel_agent(%q)。",
		run.Handle, maxReminders, run.Handle)
	return e.notifyLead(ctx, tx, t, run.ID, &core.SystemEventRef{Agent: run.Handle}, text)
}

// resetReminders starts a run's reminder count again once tx commits.
func (e *Engine) resetReminders(tx *core.Tx, runID string) {
	tx.AfterCommit(func(ctx context.Context) {
		if err := e.orch.KV.Del(ctx, reminderKey(runID)); err != nil {
			e.log.Warn("reset sub-agent reminders", "run_id", runID, "err", err)
		}
	})
}

// reported says whether the run holds a result: report_result's while it works, its final one after.
func reported(run core.AgentRun) bool {
	return len(run.Result) > 0 && string(run.Result) != "null"
}

// turnFailed: the runtime ended the turn with an error (API, quota): nudged with the resume note
// once, then failed(agent_failed).
func (e *Engine) turnFailed(ctx context.Context, tx *core.Tx, run core.AgentRun) error {
	if retried(run) {
		_, err := e.fail(ctx, tx, run, protocol.AgentErrorKindAgentFailed, e.lastReply(ctx, run.ID))
		return err
	}
	return e.resume(ctx, tx, run, core.RunChange{Attempt: true})
}

// SessionLost moves a run whose session crashed, closed or lost its node to interrupted and
// reopens it (resume, else handoff with the original instruction), at most once per §7. A run out
// of quota is handed off to another node with quota (leaveNode).
func (e *Engine) SessionLost(ctx context.Context, tx *core.Tx, run core.AgentRun, kind string) error {
	run, err := core.LockAgentRun(ctx, tx, run.UserID, run.ID)
	if err != nil || !working(run.Status) || halted(run) { // paused: Resume reopens it
		return ignoreMissing(err)
	}
	ek := lostKind(kind)
	if retried(run) {
		_, err := e.fail(ctx, tx, run, ek, e.lastReply(ctx, run.ID))
		return err
	}
	if run, err = e.set(ctx, tx, run, core.RunInterrupted, core.RunChange{Attempt: true}); err != nil {
		return err
	}
	if ek == protocol.AgentErrorKindQuota {
		return e.leaveNode(ctx, tx, run)
	}
	return e.resume(ctx, tx, run, core.RunChange{})
}

// PrepareFailed ends a run whose worktree could not be prepared on its node: failed(agent_failed)
// with why at once (another try would fail the same way), its session closed first so that what
// the node still reports about it is ignored. A result from a node the run has left, or about a
// run that has ended, changes nothing.
func (e *Engine) PrepareFailed(ctx context.Context, tx *core.Tx, run core.AgentRun, nodeID string, why msg.Text) error {
	run, err := core.LockAgentRun(ctx, tx, run.UserID, run.ID)
	if err != nil || !working(run.Status) || deref(run.NodeID) != nodeID {
		return ignoreMissing(err)
	}
	if err := e.orch.PostError(ctx, tx, run.Subject(), why); err != nil {
		return err
	}
	worked, err := core.RunWorkedOn(ctx, tx, run.ID, nodeID)
	if err != nil {
		return err
	}
	if err := e.sessions.CloseRunSession(ctx, tx, run, string(protocol.AgentErrorKindAgentFailed)); err != nil {
		return err
	}
	res := failure(run, protocol.AgentErrorKindAgentFailed, why.String())
	if worked { // a reopen failed: the worktree of its earlier turns is still there
		e.salvage(ctx, tx, run, &res)
	}
	_, err = e.finish(ctx, tx, run, core.RunFailed, res)
	return err
}

// resume sends the resume note (the session layer reopens a lost session) and restarts the run's
// timeout; with no node for it now the run is queued and starts again with the handoff brief.
func (e *Engine) resume(ctx context.Context, tx *core.Tx, run core.AgentRun, ch core.RunChange) error {
	_, err := e.send(ctx, tx, run, orchestrator.Delivery{Text: resumeNote, Kind: "system", Priority: "now"})
	if noNode(err) {
		_, err = e.requeue(ctx, tx, run, ch, "", err)
		return err
	}
	if err == nil {
		_, err = e.restart(ctx, tx, run, core.RunRunning, ch)
	}
	return err
}

// leaveNode hands a run whose node ran out of quota off to another node (a fresh session with the
// original instruction: its last one stays where it ran); with none it fails(quota) (§7).
func (e *Engine) leaveNode(ctx context.Context, tx *core.Tx, run core.AgentRun) error {
	if err := e.sessions.CloseRunSession(ctx, tx, run, string(protocol.AgentErrorKindQuota)); err != nil {
		return err
	}
	run.AvoidNode = deref(run.NodeID)
	_, err := e.send(ctx, tx, run, orchestrator.Delivery{Text: resumeNote, Kind: "system", Priority: "now"})
	if noNode(err) {
		_, err = e.fail(ctx, tx, run, protocol.AgentErrorKindQuota, e.lastReply(ctx, run.ID))
		return err
	}
	if err == nil {
		_, err = e.restart(ctx, tx, run, core.RunRunning, core.RunChange{})
	}
	return err
}

// send delivers d to the run in a savepoint: the session layer reopens a session the run lost
// (resume, else handoff); *NoNodeError, rolled back, when no node can take it now.
func (e *Engine) send(ctx context.Context, tx *core.Tx, run core.AgentRun, d orchestrator.Delivery) (core.Message, error) {
	var m core.Message
	err := tx.Savepoint(ctx, func(sub *core.Tx) error {
		var err error
		m, err = e.sessions.DeliverToRun(ctx, sub, run, d)
		return err
	})
	return m, err
}

// toQueue is the way back to queued from each status a run is resent in (the state machine has
// queued only after starting).
var toQueue = map[string][]string{
	core.RunRunning:     {core.RunInterrupted, core.RunStarting, core.RunQueued},
	core.RunInterrupted: {core.RunStarting, core.RunQueued},
	core.RunCompleted:   {core.RunStarting, core.RunQueued},
	core.RunStarting:    {core.RunQueued},
}

// requeue puts a run no node can take now back in the queue (ch on its way out, note appended to
// its instruction: a message it would have lost; cause: why no node takes it), closing what is left
// of its session; Kick starts it again with the handoff brief.
func (e *Engine) requeue(ctx context.Context, tx *core.Tx, run core.AgentRun, ch core.RunChange, note string, cause error) (core.AgentRun, error) {
	if run.Observer() { // its check is tried again later, by itself
		return e.fail(ctx, tx, run, protocol.AgentErrorKindNodeLost, "")
	}
	if note != "" {
		if err := core.AppendRunInstruction(ctx, tx, run, note); err != nil {
			return run, err
		}
	}
	if err := e.sessions.CloseRunSession(ctx, tx, run, string(protocol.AgentErrorKindNodeLost)); err != nil {
		return run, err
	}
	reason := requeueReason(cause)
	var err error
	for _, to := range toQueue[run.Status] {
		next := ch
		if to == core.RunQueued {
			next = core.RunChange{QueueReason: &reason}
		}
		if run, err = e.set(ctx, tx, run, to, next); err != nil {
			return run, err
		}
		ch = core.RunChange{}
	}
	return run, nil
}

// requeueReason is the queue reason of a run put back in the queue by cause, a *NoNodeError.
func requeueReason(cause error) string {
	var none *orchestrator.NoNodeError
	if !errors.As(cause, &none) || none.Reason == "" {
		return "没有可用节点，等节点恢复后重开"
	}
	return none.Reason + "。节点恢复后会重开"
}

// lostKind maps SessionLost's kind to the error a failed run reports (subagents.md §4 point 10).
func lostKind(kind string) protocol.AgentErrorKind {
	if kind == "quota" {
		return protocol.AgentErrorKindQuota
	}
	return protocol.AgentErrorKindNodeLost // crashed, node_lost
}

// pushThen marks a push whose results hand the run in (PushDone).
const pushThen = "run_deliver"

// handIn delivers a run whose turn ended for good: a run with a branch on a node pushes it first.
func (e *Engine) handIn(ctx context.Context, tx *core.Tx, run core.AgentRun) error {
	if !e.pushes(run) {
		return e.complete(ctx, tx, run, nil)
	}
	t, err := core.ThreadByID(ctx, tx, run.ThreadID)
	if err != nil {
		return err
	}
	subject := run.Subject() // NodeID: where the run's worktree is
	meta := map[string]any{"run_id": run.ID, "user_id": run.UserID, "then": pushThen}
	if _, err := e.Push(ctx, tx, subject, t, meta); err != nil {
		e.log.Warn("push sub-agent branch", "run_id", run.ID, "err", err)
		return e.complete(ctx, tx, run, nil)
	}
	return nil
}

// HandsIn reports a push job queued by handIn (the engine routes its results to PushDone).
func HandsIn(meta map[string]any) bool { return meta["then"] == pushThen && meta["run_id"] != nil }

// PushDone runs in the transaction of a handIn push's git.result: once every repository reported,
// the run completes with the pushed commits. A run that started another turn meanwhile (a message
// came in) hands in again when that one ends.
func (e *Engine) PushDone(ctx context.Context, tx *core.Tx, meta map[string]any, r *protocol.GitResult) error {
	outcomes, err := delivery.PushGroup(ctx, tx, str(meta["node_id"]), str(meta["push_group"]))
	if err != nil {
		return err
	}
	for _, o := range outcomes {
		if !o.Done {
			return nil
		}
	}
	run, err := core.LockAgentRun(ctx, tx, str(meta["user_id"]), str(meta["run_id"]))
	if err != nil || !working(run.Status) || halted(run) { // paused: it hands in after Resume
		return ignoreMissing(err)
	}
	if live, err := core.LiveSession(ctx, tx, run.ID); err == nil && live.InTurn {
		return nil
	}
	return e.complete(ctx, tx, run, outcomes)
}

// complete stores the run's result: report_result's (pending in run.Result) or its last reply,
// with the commits the platform saw pushed.
func (e *Engine) complete(ctx context.Context, tx *core.Tx, run core.AgentRun, pushed []delivery.PushOutcome) error {
	res := pendingResult(run)
	if deref(res.Summary) == "" {
		res.Summary = optional(clip(e.lastReply(ctx, run.ID), summaryLimit))
	}
	res.Branch = optional(run.Branch)
	commits, failed := pushedCommits(pushed)
	if commits != nil {
		res.Commits = commits // the platform's record, never the run's own
	}
	if n := autosaved(pushed); n > 0 {
		addNote(&res, fmt.Sprintf("（平台）已把 %d 个未提交的文件自动提交到 run 分支 %s", n, run.Branch))
	}
	if len(failed) > 0 {
		addNote(&res, "（平台）推送失败："+strings.Join(failed, "；"))
	}
	status := core.RunCompleted
	if res.Status == protocol.AgentFinalStatusFailed {
		status = core.RunFailed
		res.ErrorKind = ptr(protocol.AgentErrorKindAgentFailed)
	}
	_, err := e.finish(ctx, tx, run, status, res)
	return err
}

// pushedCommits folds a hand-in push's outcomes: the head sha each changed repository was pushed
// at, and the repositories whose push failed (with why).
func pushedCommits(pushed []delivery.PushOutcome) (protocol.AgentResultCommits, []string) {
	var commits protocol.AgentResultCommits
	var failed []string
	for _, o := range pushed {
		switch {
		case !o.OK:
			failed = append(failed, o.Repo+"（"+delivery.PushError(&o.Result)+"）")
		case !o.Unchanged && o.SHA != "":
			if commits == nil {
				commits = protocol.AgentResultCommits{}
			}
			commits[o.Repo] = o.SHA
		}
	}
	return commits, failed
}

// autosaved counts the uncommitted files a hand-in push committed (commit_dirty) in every repository.
func autosaved(pushed []delivery.PushOutcome) int {
	n := 0
	for _, o := range pushed {
		n += o.Autosaved
	}
	return n
}

// addNote appends a platform note to the result's summary.
func addNote(res *protocol.AgentResult, note string) {
	if s := deref(res.Summary); s != "" {
		note = s + "\n\n" + note
	}
	res.Summary = optional(note)
}

// salvageThen marks the last push of a run that ended without handing in: nothing waits for it.
const salvageThen = "run_salvage"

// salvage queues a last push of a run that ends without handing in (cancelled, timed out,
// failed), uncommitted changes included (commit_dirty), and notes it in the result. The push
// runs on the run's node without its session; the worktree stays there either way (git.cleanup
// keeps unpushed work).
func (e *Engine) salvage(ctx context.Context, tx *core.Tx, run core.AgentRun, res *protocol.AgentResult) {
	if run.Status == core.RunQueued || !e.pushes(run) {
		return
	}
	err := tx.Savepoint(ctx, func(sub *core.Tx) error {
		t, err := core.ThreadByID(ctx, sub, run.ThreadID)
		if err == nil {
			_, err = e.Push(ctx, sub, run.Subject(), t, map[string]any{"run_id": run.ID, "user_id": run.UserID, "then": salvageThen})
		}
		return err
	})
	if err != nil {
		e.log.Warn("salvage push of sub-agent branch", "run_id", run.ID, "err", err)
		return
	}
	addNote(res, "（平台）已尝试把 run 分支 "+run.Branch+" 保底推送到远端（未提交的改动会先自动提交）；推送结果不再另行通知，工作目录保留在节点上。")
}

// pushes reports a run with a branch checked out on a node (its push delivers it).
func (e *Engine) pushes(run core.AgentRun) bool {
	return run.Branch != "" && run.NodeID != nil && e.Push != nil && len(run.Repos) > 0
}

// pendingResult is what report_result stored on a running run (an empty result without one).
func pendingResult(run core.AgentRun) protocol.AgentResult {
	var res protocol.AgentResult
	if len(run.Result) > 0 {
		_ = json.Unmarshal(run.Result, &res)
	}
	res.Handle = resultHandle(run)
	return res
}

// fail ends a run as failed with why and the text it had (a failed turn's reply).
func (e *Engine) fail(ctx context.Context, tx *core.Tx, run core.AgentRun, kind protocol.AgentErrorKind, text string) (core.AgentRun, error) {
	res := failure(run, kind, text)
	e.salvage(ctx, tx, run, &res)
	return e.finish(ctx, tx, run, core.RunFailed, res)
}

// failure is a failed run's result: why and the text it had ("" keeps the summary it reported).
func failure(run core.AgentRun, kind protocol.AgentErrorKind, text string) protocol.AgentResult {
	res := pendingResult(run)
	res.ErrorKind, res.Branch = &kind, optional(run.Branch)
	if text != "" {
		res.Summary = optional(clip(text, summaryLimit))
	}
	return res
}

func noNode(err error) bool {
	var nn *orchestrator.NoNodeError
	return errors.As(err, &nn)
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func ptr[T any](v T) *T { return &v }
