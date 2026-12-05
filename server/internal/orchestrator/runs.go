package orchestrator

import (
	"context"
	"errors"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// Sub-agent runs' sessions (docs/v2/subagents.md §3). A run's session runs as run.Subject(), an
// in-memory core.Employee whose ID is the run id: LiveSession, PathsOf and the session.open
// builders take it like an employee. Block 1 of #119 fills these in.

// FeatureAgentRuns is the hello feature of daemons that push a run's branch thread/<no>/agent/a<n>;
// only they are picked for a run that writes.
const FeatureAgentRuns = "agent_runs"

// NoNodeError: no node can run the run now; the caller keeps it queued with Reason.
type NoNodeError struct{ Reason string }

func (e *NoNodeError) Error() string { return "no node for the run: " + e.Reason }

var errRunsNotImplemented = errors.New("orchestrator: run sessions not implemented")

// OpenRunSession picks a node for the run's spec and opens its session with first as the first
// message (the brief), preparing its worktree (RunBranch from each repo's base; read-only: the
// base checked out detached). *NoNodeError when no node fits.
func (o *Orchestrator) OpenRunSession(ctx context.Context, tx *core.Tx, run core.AgentRun, first Delivery) (core.AgentSession, error) {
	return core.AgentSession{}, errRunsNotImplemented
}

// DeliverToRun records d in the thread conversation (meta.to = the handle, meta.run_id) and
// sends it to the run's session: queued in a turn, a new turn when idle, reopened when crashed.
func (o *Orchestrator) DeliverToRun(ctx context.Context, tx *core.Tx, run core.AgentRun, d Delivery) (core.Message, error) {
	return core.Message{}, errRunsNotImplemented
}

// CloseRunSession interrupts the run's turn and closes its session (cancel, timeout, thread end).
func (o *Orchestrator) CloseRunSession(ctx context.Context, tx *core.Tx, run core.AgentRun, reason string) error {
	return errRunsNotImplemented
}

// FlushRun sends the oldest message recorded for the run while it was in a turn (DeliverToRun
// queued it) as its next turn; false when none waits (agentrun.TurnEnded calls it first).
func (o *Orchestrator) FlushRun(ctx context.Context, tx *core.Tx, run core.AgentRun) (bool, error) {
	return false, nil
}
