package delivery

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// DefaultFinishEscalate is how long a lead may stay idle after the "可以收尾" reminder before the
// coordinator is told (finish_escalated_at).
const DefaultFinishEscalate = 30 * time.Minute

// DefaultLeadWaitMax is how long after its last activity a lead still counts as waiting for the checks (leadWaits).
const DefaultLeadWaitMax = 2 * time.Hour

// readyNudge reminds a lead that its thread's end conditions hold. The platform never ends a
// thread by itself (#103): only the lead's finish, the user's page and the coordinator's
// close_thread do.
const readyNudge = "（平台）[Thread #%d · 可以收尾] 任务的结束条件已经满足（%s，没有未完成的工作，合并队列已清空）。" +
	"请把给用户的最终汇报写进 finish(summary)（结论、做了什么、PR/合并/部署、测试结果、遗留问题、需要用户做的事），" +
	"平台会把它作为组长的最终汇报显示在任务里；finish 之后本回合只需一句很短的结尾，不要重复汇报。" +
	"任务在你这一回合结束后结束。平台不会自己结束任务。"

// mergeNudge reminds the lead of a thread delivered as auto that its pull requests can be merged.
const mergeNudge = "（平台）[Thread #%d · 可以合并] %s。按流程图，这个任务的 PR 由你合并，平台不会自动合并：" +
	"请调用 merge_pr，合并后把给用户的最终汇报写进 finish(summary) 收尾。" +
	"用户要求先不合并的，不要合并，用 finish(summary, leave_pr_open=true) 收尾。"

// stalledMerge is stalledFinish for a lead that does not merge.
const stalledMerge = "任务 #%d 的 PR 已开好，按流程图由组长合并，平台已提醒，但组长 %d 分钟内没有合并收尾。" +
	"可以催组长（message_thread）；用 close_thread（子任务由父任务组长用 close_subthread）结束会留下没合并的 PR，先问清用户。"

// stalledFinish tells the coordinator (a subthread's parent lead) that a lead does not wrap up.
const stalledFinish = "任务 #%d 的结束条件已满足，平台已提醒组长收尾，但组长 %d 分钟内没有调用 finish。" +
	"是否结束由你决定：可以催组长（message_thread），或确认工作已完成后直接结束（close_thread；子任务由父任务组长用 close_subthread）。"

// endBlocker says why the thread (locked) cannot end now as far as its work goes ("" when it can):
// it must be going, with no sub-agent run or merge_branch still open, no question card waiting on
// the user, and
//   - with pull requests: all of them merged, or (delivered as pr, or as auto with leavePROpen) open
//     in review;
//   - with changes on a thread branch: a pull request opened for them, unless only a report is delivered;
//   - without changes: nothing more.
func (e *Engine) endBlocker(ctx context.Context, tx *core.Tx, t core.Thread, leavePROpen bool) (string, error) {
	if !t.Active() {
		return "the thread is " + t.Status, nil
	}
	if blocker, err := e.runBlocker(ctx, tx, t); err != nil || blocker != "" {
		return blocker, err
	}
	if active, err := core.MergeQueue(ctx, tx, t.ID, true); err != nil || len(active) > 0 {
		return "a merge_branch is still running", err
	}
	if n, err := core.ThreadQuestionsWaiting(ctx, tx, t.ID); err != nil || n > 0 {
		return fmt.Sprintf("%d question card(s) still wait for the user", n), err
	}
	repos, err := core.ThreadRepos(ctx, tx, t.ID)
	if err != nil {
		return "", err
	}
	standalone, err := core.StandaloneRepos(ctx, tx, t.ProjectID)
	if err != nil {
		return "", err
	}
	hasPR, open, branched := false, false, false
	for _, r := range repos {
		hasPR = hasPR || r.PRNumber != nil
		open = open || r.HasOpenPR()
		branched = branched || r.NeedsPR(standalone) // standalone repositories end on their thread branch
	}
	switch {
	case open:
		return openPRBlocker(t, leavePROpen), nil
	case hasPR && t.PRState != "merged":
		return "the PR is " + orDefault(t.PRState, "not merged"), nil
	case branched && !hasPR && !ReportOnly(t):
		return "the thread branch has changes without a PR: call open_pr first", nil
	}
	return "", nil
}

// runBlocker is the sub-agent runs' part of endBlocker: a thread with a run not final cannot end.
func (e *Engine) runBlocker(ctx context.Context, q core.DB, t core.Thread) (string, error) {
	if e.RunBlocker == nil {
		return "", nil
	}
	return e.RunBlocker(ctx, q, t)
}

// Blockers that wait on the user's acceptance: its merge ends the thread, no reminder follows.
const (
	blockAcceptance = "the PR waits for the user's acceptance"
	blockAccepting  = "the PR is being merged after the user's acceptance"
)

// BlockMerge is the blocker of a thread delivered as auto once its lead can merge the PR.
const BlockMerge = "its PR is not merged, and merging it is yours"

// WaitsForUser reports a blocker (FinishCalled) that only the user's acceptance clears; the merge
// after it ends the thread.
func WaitsForUser(blocker string) bool {
	return blocker == blockAcceptance || blocker == blockAccepting
}

// openPRBlocker says why a thread with open pull requests cannot end ("" in review
// when the PRs are left for a person to merge: delivered as pr, or as auto with leavePROpen).
func openPRBlocker(t core.Thread, leavePROpen bool) string {
	how := deliveryOf(t)
	switch {
	case t.Status != "review":
		return "the PR is open but the thread is not in review (a conflict or a rejection): fix it, then call finish to resubmit"
	case t.PRState == "accepting":
		return blockAccepting
	case how == core.DeliverManual:
		return blockAcceptance
	case how == core.DeliverAuto && !leavePROpen:
		return BlockMerge
	}
	return ""
}

// requestEnd is an explicit end (the lead's finish, a merge the user accepted) of the thread
// (locked): when its end conditions hold it is marked to end (done_pending_at) when the lead's
// current turn ends, so the final reply is kept (endIfIdle ends it at once when the lead is not in
// a turn). A thread with pull requests is also marked ready (finish_nudged_at: no reminder is due). It returns what still blocks the end
// ("" when the end is requested); what is blocked takes back a request made earlier in the turn.
func (e *Engine) requestEnd(ctx context.Context, tx *core.Tx, t core.Thread, leavePROpen bool) (string, error) {
	blocker, err := e.endBlocker(ctx, tx, t, leavePROpen)
	if err == nil && blocker != "" && t.DonePendingAt != nil {
		err = core.UpdateThread(ctx, tx, t.ID, map[string]any{"done_pending_at": nil})
	}
	if err != nil || blocker != "" {
		return blocker, err
	}
	if watched(t) && t.FinishNudgedAt == nil {
		if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{"finish_nudged_at": gorm.Expr("now()")}); err != nil {
			return "", err
		}
	}
	return "", e.markPending(ctx, tx, t)
}

// settleEnd ends a thread (locked) whose end was requested (done_pending_at), once the lead's turn
// is over, when the end conditions still hold. The request never outlives that turn: it is
// cleared either way (and with it the ready marks when it could not end, so the lead is reminded
// once the conditions hold again).
func (e *Engine) settleEnd(ctx context.Context, tx *core.Tx, t core.Thread) error {
	if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{"done_pending_at": nil}); err != nil {
		return err
	}
	// The end of an auto thread is only requested with its PR open when it is to be left open.
	blocker, err := e.endBlocker(ctx, tx, t, true)
	if err != nil {
		return err
	}
	if blocker != "" { // new work in the turn: remind again once the conditions hold
		return errors.Join(e.clearReady(ctx, tx, t), tx.EmitThread(ctx, t.ID))
	}
	return e.endThread(ctx, tx, t)
}

// endIfIdleTx settles a requested end right away when the thread's lead is not in a turn (no
// turn_ended is coming to do it).
func (e *Engine) endIfIdleTx(ctx context.Context, tx *core.Tx, threadID string) error {
	t, err := core.LockThread(ctx, tx, threadID)
	if err != nil || t.DonePendingAt == nil {
		return ignoreMissing(err)
	}
	if inTurn, err := e.leadInTurn(ctx, tx, t); err != nil || inTurn {
		return err
	}
	return e.settleEnd(ctx, tx, t)
}

// EndIfIdle is endIfIdleTx in a transaction of its own (after finish's result went out).
func (e *Engine) EndIfIdle(ctx context.Context, threadID string) error {
	return e.core.InTx(ctx, func(tx *core.Tx) error { return e.endIfIdleTx(ctx, tx, threadID) })
}

// endThread moves the thread to done. Only explicit ends reach it (settleEnd of a requestEnd).
func (e *Engine) endThread(ctx context.Context, tx *core.Tx, t core.Thread) error {
	return e.orch.SetStatus(ctx, tx, t, "done", "")
}

func (e *Engine) markPending(ctx context.Context, tx *core.Tx, t core.Thread) error {
	if t.DonePendingAt != nil {
		return nil
	}
	if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{"done_pending_at": gorm.Expr("now()")}); err != nil {
		return err
	}
	return tx.EmitThread(ctx, t.ID)
}

// leadInTurn reports whether the thread's lead is in the middle of a turn: a node reports a
// running turn as turn_running, an idle open session as active.
func (e *Engine) leadInTurn(ctx context.Context, q core.DB, t core.Thread) (bool, error) {
	s, err := e.leadSession(ctx, q, t)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	return err == nil && s.InTurn && (s.State == "active" || s.State == "turn_running"), err
}

// leadSession is the live session of the thread's lead (core.ErrNotFound: no lead or none open).
func (e *Engine) leadSession(ctx context.Context, q core.DB, t core.Thread) (core.AgentSession, error) {
	lead, err := core.Lead(ctx, q, t.ID)
	if err != nil {
		return core.AgentSession{}, err
	}
	return core.LiveSession(ctx, q, lead.ID)
}

func (e *Engine) finishEscalate() time.Duration {
	if e.FinishEscalate <= 0 {
		return DefaultFinishEscalate
	}
	return e.FinishEscalate
}

// LeadTurnEnded runs in the transaction of a lead's turn_ended (after its final reply was
// recorded): an end requested in this turn (done_pending_at) is settled (settleEnd); a stall the
// coordinator was told about is cleared (the lead was pushed, stallTx starts over); a reminder
// held back during the turn (nudgeEarly) is looked at again once it commits (Kick).
func (e *Engine) LeadTurnEnded(ctx context.Context, tx *core.Tx, threadID string) error {
	t, err := core.LockThread(ctx, tx, threadID)
	if err != nil {
		return ignoreMissing(err)
	}
	if t.DonePendingAt != nil {
		return e.settleEnd(ctx, tx, t)
	}
	if t.StalledAt != nil { // pushed by the user or the coordinator: a new stall reminds again
		if err := e.clearStall(ctx, tx, t); err != nil {
			return err
		}
	}
	if t.Active() && watched(t) && t.FinishNudgedAt == nil {
		tx.AfterCommit(e.Kick)
	}
	return nil
}

// FinishCalled requests the end after the lead called finish (in its own transaction, after the
// tool's; the lead is in the turn that called it): see requestEnd. leavePROpen: a thread delivered as
// auto ends with its PR open, as the user asked. The open pull requests are read first (outside the
// transaction), so one merged on GitHub counts and one that conflicts holds the end. It returns what still
// blocks the end ("" when the thread ends).
func (e *Engine) FinishCalled(ctx context.Context, threadID string, leavePROpen bool) (string, error) {
	e.recordDelivered(ctx, threadID)
	conflict := e.conflictNow(ctx, threadID)
	var blocker string
	err := e.core.InTx(ctx, func(tx *core.Tx) error {
		t, err := core.LockThread(ctx, tx, threadID)
		if err != nil {
			return err
		}
		if conflict != "" && t.Status == "review" {
			blocker = conflict
			return core.UpdateThread(ctx, tx, t.ID, map[string]any{"done_pending_at": nil, "finish_nudged_at": nil, "finish_escalated_at": nil})
		}
		blocker, err = e.requestEnd(ctx, tx, t, leavePROpen)
		return err
	})
	return blocker, err
}

// conflictNow says that open pull requests of a thread in review nobody has to accept conflict with their base
// ("" when none does, or they cannot be read).
func (e *Engine) conflictNow(ctx context.Context, threadID string) string {
	t, err := core.ThreadByID(ctx, e.core.Pool, threadID)
	if err != nil || t.Status != "review" || t.PRState != "open" || deliveryOf(t) == core.DeliverManual {
		return ""
	}
	heads, err := e.readHeads(ctx, t)
	if err != nil {
		e.log.Warn("finish: read pull requests", "thread_id", t.ID, "err", err)
	}
	return heads.conflictText()
}

// readyTick looks at the threads whose end conditions may hold without their lead having ended
// them (PRs merged, a finish that was blocked, or reminded before): it only reminds and
// escalates (readyTx), never ends.
func (e *Engine) readyTick(ctx context.Context) {
	var ids []string
	err := e.core.Pool.Gorm(ctx).Table("at_threads").Where(`status IN ('running','waiting','review')
		AND (finish_nudged_at IS NOT NULL OR (pr_state = 'merged' AND pr_number IS NOT NULL) OR (pr_number IS NULL AND summary <> ''))`).Pluck("id", &ids).Error
	if err != nil {
		e.log.Warn("ready tick", "err", err)
		return
	}
	for _, id := range ids {
		if err := e.checkReady(ctx, id); err != nil {
			e.log.Warn("ready step", "thread_id", id, "err", err)
		}
	}
}

// checkReady is readyTx in a transaction of its own.
func (e *Engine) checkReady(ctx context.Context, threadID string) error {
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		t, err := core.LockThread(ctx, tx, threadID)
		if err != nil {
			return ignoreMissing(err)
		}
		return e.readyTx(ctx, tx, t)
	})
}

// readyTx keeps the lead's wrap-up going for a watched thread (locked) whose end conditions hold, or
// lack only the lead's merge (BlockMerge): the lead is reminded once (finish_nudged_at) and, idle past FinishEscalate
// since that, its last activity and the end of its last wait, the coordinator is told once (finish_escalated_at). Neither happens while the lead waits for
// something that wakes it (leadWaits: the PR's checks, say). When the conditions stop
// holding both marks are cleared, so the next time they hold reminds again. It changes no status.
func (e *Engine) readyTx(ctx context.Context, tx *core.Tx, t core.Thread) error {
	blocker, err := e.endBlocker(ctx, tx, t, false)
	if err != nil {
		return err
	}
	toMerge := blocker == BlockMerge
	switch {
	case (blocker != "" && !toMerge) || !watched(t):
		return e.clearReady(ctx, tx, t)
	case t.FinishEscalatedAt != nil:
		return nil
	}
	a, err := core.LeadActivityOf(ctx, tx, t, e.now().Add(-e.leadWaitMax()))
	if err != nil {
		return err
	}
	if waits, err := e.leadWaits(ctx, tx, t, a); err != nil || waits {
		return err
	}
	switch {
	case t.FinishNudgedAt == nil:
		if early, err := e.nudgeEarly(ctx, tx, t); err != nil || early {
			return err // LeadTurnEnded looks again once the turn is over
		}
		if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{"finish_nudged_at": gorm.Expr("now()")}); err != nil {
			return err
		}
		if err := tx.EmitThread(ctx, t.ID); err != nil {
			return err
		}
		return e.orch.NotifyLead(ctx, tx, t, nudgeText(t, toMerge))
	case a.Coming || e.now().Sub(later(*t.FinishNudgedAt, a.Last)) < e.finishEscalate():
		return nil // something is on its way to the lead, or it was active since the reminder
	}
	if inTurn, err := e.leadInTurn(ctx, tx, t); err != nil || inTurn {
		return err
	}
	if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{"finish_escalated_at": gorm.Expr("now()")}); err != nil {
		return err
	}
	mins := max(int(e.finishEscalate()/time.Minute), 1)
	stalled := stalledFinish
	if toMerge {
		stalled = stalledMerge
	}
	return e.orch.ReportUp(ctx, tx, t, "等组长收尾", fmt.Sprintf(stalled, t.No, mins))
}

// nudgeText is the reminder of a ready thread: to merge its pull requests, or to wrap up.
func nudgeText(t core.Thread, toMerge bool) string {
	if toMerge {
		return fmt.Sprintf(mergeNudge, t.No, openWhy(t))
	}
	return fmt.Sprintf(readyNudge, t.No, readyWhy(t))
}

// nudgeEarly reports a reminder that would come too early: the lead is in a turn (it may still
// start work, and a message queued behind the turn reads stale), or a run's result has not reached
// it yet (its delivery wakes the lead).
func (e *Engine) nudgeEarly(ctx context.Context, tx *core.Tx, t core.Thread) (bool, error) {
	if inTurn, err := e.leadInTurn(ctx, tx, t); err != nil || inTurn {
		return inTurn, err
	}
	return core.RunsUndelivered(ctx, tx, t.UserID, t.ID)
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// leadWaits reports a lead that waits for the checks of its open pull request, as its workflow asks: a background
// task still runs in its session, or a one-off wake-up of its own is due. Anything else such a task may be (a dev
// server) and a recurring schedule wake nobody for the wrap-up, so nothing counts as a wait once the PR is merged,
// under another CI mode, or LeadWaitMax after the lead was last active.
func (e *Engine) leadWaits(ctx context.Context, tx *core.Tx, t core.Thread, a core.LeadActivity) (bool, error) {
	if t.PRState != "open" || core.DeliveryOfThread(t).CI != core.CIModeChecks || e.now().Sub(a.Last) >= e.leadWaitMax() {
		return false, nil
	}
	if a.WakeUps > 0 {
		return true, nil
	}
	v, err := e.core.ThreadViewOf(ctx, tx, t)
	return v.LeadBackgroundTasks > 0, err
}

func (e *Engine) leadWaitMax() time.Duration {
	if e.LeadWaitMax <= 0 {
		return DefaultLeadWaitMax
	}
	return e.LeadWaitMax
}

// watched reports a thread whose wrap-up the platform follows (reminders, escalation): one with
// pull requests, or without any whose lead already called finish (summary) — its finish was
// blocked (tasks still open) and was told it would be reminded. A session's (solo) user watches
// it directly.
func watched(t core.Thread) bool {
	return !t.Solo() && (t.PRNumber != nil || t.Summary != "")
}

// readyWhy names what made the end conditions hold in the reminder.
func readyWhy(t core.Thread) string {
	switch {
	case t.PRNumber == nil:
		return "你调用 finish 时还没结束的工作都已结束"
	case t.PRState == "merged":
		return "PR 已合并"
	}
	return openWhy(t) + "；PR 留给人合并"
}

// clearReady drops the reminder and escalation marks of a thread whose end conditions stopped
// holding (a new task, a conflict).
func (e *Engine) clearReady(ctx context.Context, tx *core.Tx, t core.Thread) error {
	if t.FinishNudgedAt == nil && t.FinishEscalatedAt == nil {
		return nil
	}
	if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{"finish_nudged_at": nil, "finish_escalated_at": nil}); err != nil {
		return err
	}
	return tx.EmitThread(ctx, t.ID)
}

// recordDelivered notes the thread branch head of every standalone repository the thread changed
// (delivered_sha): that branch is the thread's result there (git-repos.md §7). Best effort.
func (e *Engine) recordDelivered(ctx context.Context, threadID string) {
	t, err := core.ThreadByID(ctx, e.core.Pool, threadID)
	if err != nil {
		return
	}
	rows, err := core.ThreadRepos(ctx, e.core.Pool, t.ID)
	if err != nil {
		return
	}
	standalone, err := core.StandaloneRepos(ctx, e.core.Pool, t.ProjectID)
	if err != nil || len(standalone) == 0 {
		return
	}
	for _, tr := range rows {
		if !tr.Delivered(standalone) {
			continue
		}
		repo, err := e.repoIn(ctx, t.ProjectID, tr.Repo)
		if err != nil {
			continue
		}
		sha, err := e.gh.RefSHA(ctx, repo, t.Branch)
		if err != nil {
			e.log.Warn("delivered sha", "thread_id", t.ID, "repo", tr.Repo, "err", err)
			continue
		}
		_ = e.core.Pool.Gorm(ctx).Model(&core.ThreadRepo{}).Where("thread_id = ? AND repo = ?", t.ID, tr.Repo).
			Update("delivered_sha", sha).Error
	}
}
