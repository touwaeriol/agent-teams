package agentrun

import (
	"context"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// A paused thread's runs (subagents.md §7): Pause interrupts the turn of each working run and
// leaves it interrupted (no slot, no hand-in, its timeout stops); its session stays. Deliveries
// wait (orchestrator runHolds) and queued runs stay queued (core.QueuedRuns). When the thread runs
// again each one gets the resume note with a fresh timeout and the queue is kicked.

// pauseReason is the session.interrupt reason of a pause.
const pauseReason = "thread_paused"

// halted reports a run Pause left interrupted (a cut turn resumes within its own transaction).
func halted(run core.AgentRun) bool { return run.Status == core.RunInterrupted }

// Pause interrupts the thread's working runs (orchestrator.Pause, in its transaction).
func (e *Engine) Pause(ctx context.Context, tx *core.Tx, t core.Thread) error {
	runs, err := core.ListAgentRuns(ctx, tx, t.UserID, t.ID, core.RunFilter{Status: core.RunBusy})
	if err != nil {
		return err
	}
	for _, r := range runs {
		if r, err = core.LockAgentRun(ctx, tx, r.UserID, r.ID); err != nil {
			return err
		}
		if !working(r.Status) || halted(r) {
			continue
		}
		if err := e.orch.Interrupt(ctx, tx, r.Subject(), pauseReason); err != nil {
			return err
		}
		if _, err := e.set(ctx, tx, r, core.RunInterrupted, core.RunChange{}); err != nil {
			return err
		}
	}
	return nil
}

// Resume sends the thread's paused runs on (the thread runs again, in its transaction): the
// resume note reopens a lost session, a run no node takes now queues; then the queue is kicked.
func (e *Engine) Resume(ctx context.Context, tx *core.Tx, t core.Thread) error {
	runs, err := core.ListAgentRuns(ctx, tx, t.UserID, t.ID, core.RunFilter{Status: []string{core.RunInterrupted}})
	if err != nil {
		return err
	}
	for _, r := range runs {
		if r, err = core.LockAgentRun(ctx, tx, r.UserID, r.ID); err != nil {
			return err
		}
		if !halted(r) {
			continue
		}
		if err := e.resume(ctx, tx, r, core.RunChange{}); err != nil {
			return err
		}
	}
	tx.AfterCommit(func(ctx context.Context) { e.Kick(ctx, t.ProjectID) })
	return nil
}
