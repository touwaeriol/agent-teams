package scheduler

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// ResendAfter is how long a task result note may stay undelivered to the lead before it counts as
// lost and is sent again: longer than a session.send lives in the outbox, so a note that is still
// on its way is not doubled.
var ResendAfter = 15 * time.Minute

// maxResends bounds how often one result is sent again.
const maxResends = 3

// resultsEvery throttles repairResults to one in this many sweeps (a minute at the default Interval).
const resultsEvery = 6

// busyStates are the session states in which a note may still be queued behind the current turn.
var busyStates = map[string]bool{"turn_running": true, "opening": true, "queued": true}

// repairResults is the sweep's safety net for task results: it finishes the reviewed tasks that
// have nothing to merge but still sit in review (passed before that was automatic), and sends
// again the result notes that never reached the lead (the send expired, the session was reopened
// or closed with the note still queued).
func (s *Scheduler) repairResults(ctx context.Context) {
	s.mu.Lock()
	due := time.Since(s.lastResults) >= resultsEvery*s.Interval
	if due {
		s.lastResults = time.Now()
	}
	s.mu.Unlock()
	if !due {
		return
	}
	if err := s.settleReviewed(ctx); err != nil {
		s.log.Warn("settle reviewed tasks", "err", err)
	}
	if err := s.resendResults(ctx); err != nil {
		s.log.Warn("resend task results", "err", err)
	}
}

// settleReviewed finishes the tasks of core.ReviewedUnchanged, one transaction each.
func (s *Scheduler) settleReviewed(ctx context.Context) error {
	stuck, err := core.ReviewedUnchanged(ctx, s.core.Pool)
	if err != nil {
		return err
	}
	for _, t := range stuck {
		s.warm(ctx, t.ConversationID)
		err := s.core.InTx(ctx, func(tx *core.Tx) error { return s.settleOne(ctx, tx, t) })
		if err != nil {
			s.log.Warn("settle reviewed task", "thread_id", t.ConversationID, "task_id", t.ID, "err", err)
		}
	}
	return nil
}

func (s *Scheduler) settleOne(ctx context.Context, tx *core.Tx, t core.Task) error {
	t, err := core.LockTask(ctx, tx, t.ConversationID, t.ID)
	if err != nil || t.Status != "review" || hasCommits(t) {
		return ignoreMissing(err)
	}
	gate, err := core.LastGate(ctx, tx, t.ConversationID, t.ID)
	if err != nil || gate.Status != "done" {
		return ignoreMissing(err)
	}
	th, err := liveThread(ctx, tx, t.ConversationID)
	if err != nil || th == nil {
		return err
	}
	return s.doneUnchanged(ctx, tx, *th, t, passedText(t, gate))
}

// resendResults sends the notes of core.LostResults again, one transaction each.
func (s *Scheduler) resendResults(ctx context.Context) error {
	lost, err := core.LostResults(ctx, s.core.Pool, ResendAfter, maxResends)
	if err != nil {
		return err
	}
	for _, m := range lost {
		s.warm(ctx, m.ConversationID)
		if err := s.core.InTx(ctx, func(tx *core.Tx) error { return s.resendOne(ctx, tx, m) }); err != nil {
			s.log.Warn("resend task result", "thread_id", m.ConversationID, "message_id", m.ID, "err", err)
		}
	}
	return nil
}

// resentEvent is the system event of a result note sent again: the original's.
func resentEvent(m core.Message) core.SystemEvent {
	if ev, ok := core.EventOf(m); ok {
		return ev
	}
	return core.EventFromText(strings.TrimPrefix(m.Content, resendPrefix))
}

// resendPrefix heads a result note sent again.
const resendPrefix = "[补发] "

// resendOne delivers a lost result note again as a new note (the old one counts as delivered
// by it), unless the note may still arrive (mayStillArrive). A note the task's progress made
// stale is only marked delivered.
func (s *Scheduler) resendOne(ctx context.Context, tx *core.Tx, m core.Message) error {
	th, err := liveThread(ctx, tx, m.ConversationID)
	if err != nil || th == nil {
		return err
	}
	lead, err := core.Lead(ctx, tx, th.ID)
	if err != nil {
		return ignoreMissing(err)
	}
	if waiting, err := s.mayStillArrive(ctx, tx, lead); err != nil || waiting {
		return err
	}
	msgID, _ := m.Meta["msg_id"].(string)
	if _, fresh, err := core.MarkDelivered(ctx, tx, msgID); err != nil || !fresh {
		return err // delivered meanwhile
	}
	taskID, _ := m.Meta[core.ResultMeta].(string)
	if stale, err := staleResult(ctx, tx, th.ID, taskID); err != nil || stale {
		return err
	}
	meta := map[string]any{"to": lead.Name, core.ResultMeta: taskID, "resends": resends(m) + 1}
	text := resendPrefix + strings.TrimPrefix(m.Content, resendPrefix)
	_, err = s.orch.Deliver(ctx, tx, lead, orchestrator.Delivery{Text: text, Kind: "system", Priority: "later",
		Record: core.EventRecord(m.ConversationID, text, resentEvent(m), meta)})
	return err
}

// mayStillArrive: the lead's session runs a turn or opens (the note may be queued behind it), its
// node is offline (a resend would expire the same way; the note goes once the node is back), or
// its messages are held for a node (they arrive with the session).
func (s *Scheduler) mayStillArrive(ctx context.Context, tx *core.Tx, lead core.Employee) (bool, error) {
	sess, err := core.LiveSession(ctx, tx, lead.ID)
	if err == nil && (busyStates[sess.State] || sess.InTurn || sess.NodeID == nil || !s.orch.NodeOnline(*sess.NodeID)) {
		return true, nil
	}
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return false, err
	}
	_, err = core.LockHold(ctx, tx, lead.ID)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// staleResult: the task went on since the note (cancelled, or its commits are merging or merged),
// so the note would only cost the lead a turn.
func staleResult(ctx context.Context, q core.DB, threadID, taskID string) (bool, error) {
	t, err := core.TaskByID(ctx, q, threadID, taskID)
	if errors.Is(err, core.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return t.Status == "cancelled" || (hasCommits(t) && (t.Status == "merging" || t.Status == "done")), nil
}

// liveThread loads the thread when it works now (core.ThreadLive), else nil.
func liveThread(ctx context.Context, q core.DB, threadID string) (*core.Thread, error) {
	live, err := core.ThreadLive(ctx, q, threadID)
	if err != nil || !live {
		return nil, err
	}
	th, err := core.ThreadByID(ctx, q, threadID)
	return &th, err
}

// warm fills the project's repository caches before a transaction that may open a session
// (no network call while the project row is locked).
func (s *Scheduler) warm(ctx context.Context, threadID string) {
	if th, err := core.ThreadByID(ctx, s.core.Pool, threadID); err == nil {
		s.orch.WarmProject(ctx, th.ProjectID)
	}
}

func resends(m core.Message) int {
	n, _ := m.Meta["resends"].(float64)
	return int(n)
}
