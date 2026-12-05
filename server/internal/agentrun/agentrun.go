// Package agentrun runs sub-agents (docs/v2/subagents.md): every spawn_agent opens one
// independent run of an employee or role definition, queues it while the project or thread is
// at its limit, starts it through the orchestrator, stores its result and wakes the lead with it.
// The run, not an employee, owns its session, branch and credentials.
//
// This file is the contract (block 2 of #119 fills it in): signatures are final, bodies are not.
package agentrun

import (
	"context"
	"errors"
	"log/slog"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// ErrNotImplemented marks the contract stubs.
var ErrNotImplemented = errors.New("agentrun: not implemented")

// Errors the tools and REST map to an isError result / an HTTP status.
var (
	ErrDisabled     = errors.New("sub-agents are off for this project")      // 409
	ErrUnknownAgent = errors.New("no employee or role of that name")         // 404 / tool error
	ErrNoAgent      = errors.New("the definition has no such runtime agent") // tool error
	ErrFinal        = errors.New("the run has ended")                        // 409: message/cancel a final run
)

// Actor is who acts on a run: the lead (tools) or the user (REST).
type Actor struct {
	Kind string // lead | user
	Name string // the lead's employee name, or the user's display name
}

// Engine is the run lifecycle.
type Engine struct {
	cs   *core.Store
	orch *orchestrator.Orchestrator
	log  *slog.Logger
}

// New builds the engine (wired in engine.New next to the scheduler).
func New(cs *core.Store, orch *orchestrator.Orchestrator, log *slog.Logger) *Engine {
	return &Engine{cs: cs, orch: orch, log: log}
}

// Spawn validates the definition (employee name, else role name, of the thread's project),
// snapshots its spec, inserts the run (core.InsertAgentRun, branch RunBranch) and starts it when
// the project and thread have a free slot, else leaves it queued with the reason. Runs inside the
// tool's transaction; node work goes through the outbox.
func (e *Engine) Spawn(ctx context.Context, tx *core.Tx, t core.Thread, lead core.Employee, in protocol.SpawnAgentInput) (protocol.SpawnAgentResult, error) {
	return protocol.SpawnAgentResult{}, ErrNotImplemented
}

// Get returns one run (handle set: its result, progress and output tail) or the thread's list.
func (e *Engine) Get(ctx context.Context, q core.DB, t core.Thread, in protocol.GetAgentInput) (protocol.GetAgentResult, error) {
	return protocol.GetAgentResult{}, ErrNotImplemented
}

// Message delivers text to a run (orchestrator.DeliverToRun): rework of a completed run moves it
// back to running. A user's message is copied to the lead ("[用户 → aN] …").
func (e *Engine) Message(ctx context.Context, tx *core.Tx, t core.Thread, handle string, by Actor, text string, atts []core.AttachmentRef) (core.AgentRun, error) {
	return core.AgentRun{}, ErrNotImplemented
}

// Cancel interrupts and closes the run's session and marks it cancelled (error_kind
// cancelled_by_lead / cancelled_by_user); the lead gets the result event like any other.
func (e *Engine) Cancel(ctx context.Context, tx *core.Tx, t core.Thread, handle string, by Actor, reason string) (core.AgentRun, error) {
	return core.AgentRun{}, ErrNotImplemented
}

// Wait records a wait set: the lead gets one combined message once all of them are final.
func (e *Engine) Wait(ctx context.Context, tx *core.Tx, t core.Thread, in protocol.WaitAgentsInput) (protocol.WaitAgentsResult, error) {
	return protocol.WaitAgentsResult{}, ErrNotImplemented
}

// Report stores report_result as the run's pending result (validated against output_schema);
// the turn's end hands it in.
func (e *Engine) Report(ctx context.Context, tx *core.Tx, run core.AgentRun, in protocol.ReportResultInput) (protocol.ReportResultResult, error) {
	return protocol.ReportResultResult{}, ErrNotImplemented
}

// Progress stores a run's report_progress (shown on its card and in get_agent).
func (e *Engine) Progress(ctx context.Context, tx *core.Tx, run core.AgentRun, text string) error {
	return ErrNotImplemented
}

// Turn verdicts for TurnEnded (the router's judgeTurn).
const (
	TurnDone   = "done"   // ended normally: hand in unless something is still pending
	TurnFailed = "failed" // the runtime ended it with an error: interrupted, retried by §7
	TurnCut    = "cut"    // interrupted by the platform: nothing happens
)

// TurnEnded runs in the transaction of a run session's turn_ended (engine router, instead of the
// scheduler): with no wake-up, blocking card or resumable call pending it completes the run with
// its reported (or last-reply) result, pushes nothing itself (the push job's result fills
// commits), stores the result and queues the lead's result event.
func (e *Engine) TurnEnded(ctx context.Context, tx *core.Tx, sc core.SessionContext, verdict string) error {
	return ErrNotImplemented
}

// SessionLost moves a run whose session crashed, closed or lost its node to interrupted and
// reopens it (resume, else handoff with the original instruction), at most once per §7.
func (e *Engine) SessionLost(ctx context.Context, tx *core.Tx, run core.AgentRun, kind string) error {
	return ErrNotImplemented
}

// ThreadEnded cancels the thread's active runs (error_kind thread_ended).
func (e *Engine) ThreadEnded(ctx context.Context, tx *core.Tx, t core.Thread) error {
	return ErrNotImplemented
}

// Blocker is the finish check: "" when no run is active, else why the thread cannot end.
func (e *Engine) Blocker(ctx context.Context, q core.DB, t core.Thread) (string, error) {
	return "", nil
}

// Kick starts queued runs of the project while slots are free (after a commit: a run ended, a
// node came online, the switch or limits changed, control-plane start).
func (e *Engine) Kick(ctx context.Context, projectID string) {}
