package agentrun

import (
	"context"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// The observer's runs (docs/v2/redesign.md §5): started by its checks rather than by a lead, never
// queued, their result handed to Engine.Observed.

// Observe starts an observer's run (n without a thread). It never waits in the queue: with no node
// for it now the error is *orchestrator.NoNodeError and the caller rolls back.
func (e *Engine) Observe(ctx context.Context, tx *core.Tx, n core.NewAgentRun) (core.AgentRun, error) {
	run, err := core.InsertAgentRun(ctx, tx, n)
	if err != nil {
		return run, err
	}
	if run, err = e.start(ctx, tx, run, core.RunQueued); err != nil {
		return run, err
	}
	if run.Status == core.RunQueued {
		return run, &orchestrator.NoNodeError{Reason: run.QueueReason}
	}
	return run, nil
}

// CancelObserver ends an observer's run that should not go on (its project was archived, the
// observer switched off).
func (e *Engine) CancelObserver(ctx context.Context, tx *core.Tx, userID, runID, why string) error {
	run, err := core.LockAgentRun(ctx, tx, userID, runID)
	if err != nil || core.RunFinal(run.Status) {
		return ignoreMissing(err)
	}
	kind := protocol.AgentErrorKindCancelledByUser
	_, err = e.finish(ctx, tx, run, core.RunCancelled, failure(run, kind, why))
	return err
}

// resultHandle names a run in its result. A result only takes an a<n> (protocol AgentHandle), or it
// does not read back: the observer's is a0, which no thread's run has.
func resultHandle(run core.AgentRun) protocol.AgentHandle {
	if run.Observer() {
		return "a0"
	}
	return protocol.AgentHandle(run.Handle)
}
