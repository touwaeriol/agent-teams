// Package agentrun runs sub-agents (docs/v2/subagents.md): every spawn_agent opens one
// independent run of a role definition, queues it while the thread is at its limit or no node fits,
// starts it through the orchestrator, stores its result and wakes the lead with it.
// The run, not an employee, owns its session, branch and credentials.
//
// Everything is event driven (no polling loop): a run starts at spawn, when a slot frees (a run
// ends or a session frees a node slot), when a node comes online or reports fresh quota and once
// at control-plane start (Kick); its result is stored with a River job that hands it to the lead
// 2 s later together with the thread's other fresh results; its timeout is a River job at timeout_at.
package agentrun

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/riverqueue/river"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// Errors the tools and REST map to an isError result / an HTTP status.
var (
	ErrUnknownAgent = errors.New("no role of that name")                     // 404 / tool error
	ErrNoAgent      = errors.New("the definition has no such runtime agent") // tool error
	ErrFinal        = errors.New("the run has ended")                        // 409: message/cancel a final run
)

// Actor is who acts on a run: the lead (tools) or the user (REST).
type Actor struct {
	Kind string // lead | user
	Name string // the lead's employee name, or the user's display name
}

// Sessions is the session layer a run's lifecycle drives (orchestrator/runs.go; fakes in tests).
type Sessions interface {
	OpenRunSession(ctx context.Context, tx *core.Tx, run core.AgentRun, first orchestrator.Delivery) (core.AgentSession, error)
	DeliverToRun(ctx context.Context, tx *core.Tx, run core.AgentRun, d orchestrator.Delivery) (core.Message, error)
	CloseRunSession(ctx context.Context, tx *core.Tx, run core.AgentRun, reason string) error
	// ArchiveRun asks the node to archive the conversation of a run that ended with its session
	// still open (protocol.md §4.13); CloseRunSession does it itself before closing for an end.
	ArchiveRun(ctx context.Context, tx *core.Tx, run core.AgentRun) error
	// FlushRun sends the oldest message DeliverToRun held back while the run was in a turn;
	// false when none waits.
	FlushRun(ctx context.Context, tx *core.Tx, run core.AgentRun) (bool, error)
}

// PushFunc queues the push of a run's branch (delivery.Engine.Push with the run's subject) and
// returns the push group; its results come back through Engine.PushDone.
type PushFunc func(ctx context.Context, tx *core.Tx, emp core.Employee, t core.Thread, meta map[string]any) (string, error)

// Engine is the run lifecycle.
type Engine struct {
	cs       *core.Store
	orch     *orchestrator.Orchestrator
	jobs     *jobs.Registry
	log      *slog.Logger
	sessions Sessions
	// Push pushes a run's branch when its turn hands in (nil: results carry no commits).
	Push PushFunc
	// DropTrials deletes the trial branches of a merge_branch the restart cut off (nil: they stay).
	DropTrials func(ctx context.Context, m core.BranchMerge)
	// Observed takes the result of an observer's run in the transaction that ends it (observer.Engine).
	Observed func(ctx context.Context, tx *core.Tx, run core.AgentRun, res protocol.AgentResult) error
	// Batch is how long a result waits for the thread's other results before it goes out.
	Batch time.Duration
	// Minute is the unit of timeout_min (tests shorten it).
	Minute time.Duration
	Now    func() time.Time
}

// New builds the engine (engine.New, next to the scheduler); its River workers join reg (before
// reg.Build).
func New(cs *core.Store, orch *orchestrator.Orchestrator, reg *jobs.Registry, log *slog.Logger) *Engine {
	e := &Engine{cs: cs, orch: orch, jobs: reg, log: log, sessions: orch, Batch: 2 * time.Second, Minute: time.Minute, Now: func() time.Time { return cs.Now() }}
	river.AddWorker(reg.Workers(), &deliverWorker{e: e})
	river.AddWorker(reg.Workers(), &timeoutWorker{e: e})
	return e
}

// UseSessions replaces the session layer (tests).
func (e *Engine) UseSessions(s Sessions) { e.sessions = s }

// Turn verdicts for TurnEnded (the router's judgeTurn).
const (
	TurnDone   = "done"   // ended normally: hand in unless something is still pending
	TurnFailed = "failed" // the runtime ended it with an error: interrupted, retried by §7
	TurnCut    = "cut"    // interrupted by the platform: nothing happens
)

// set moves a run (core.SetAgentRunStatus) and tells the pages (agent_run event; the thread view
// too when the run opens or ends, its counts.runs_open moved). A run that ends gets its
// conversation archived from the session it still has (one closed for the end was archived first).
func (e *Engine) set(ctx context.Context, tx *core.Tx, run core.AgentRun, to string, ch core.RunChange) (core.AgentRun, error) {
	wasFinal := core.RunFinal(run.Status)
	if run.Status == core.RunStarting && to == core.RunCompleted {
		// starting has no direct way to completed: the turn that hands in ran, so it was running.
		var err error
		if run, err = core.SetAgentRunStatus(ctx, tx, run, core.RunRunning, core.RunChange{}); err != nil {
			return run, err
		}
	}
	run, err := core.SetAgentRunStatus(ctx, tx, run, to, ch)
	if err != nil {
		return run, err
	}
	err = tx.EmitAgentRun(ctx, run)
	if err != nil || wasFinal == core.RunFinal(run.Status) {
		return run, err
	}
	if !wasFinal {
		if err := e.sessions.ArchiveRun(ctx, tx, run); err != nil {
			return run, err
		}
	}
	if run.Observer() {
		return run, nil
	}
	return run, tx.EmitThread(ctx, run.ThreadID)
}

// working reports a run whose session works (a turn's end concerns it).
func working(status string) bool {
	return status == core.RunStarting || status == core.RunRunning || status == core.RunInterrupted
}

// Opened moves a starting run to running once its session is up (block 1's HandleOpened).
func (e *Engine) Opened(ctx context.Context, tx *core.Tx, run core.AgentRun) error {
	run, err := core.LockAgentRun(ctx, tx, run.UserID, run.ID)
	if err != nil || run.Status != core.RunStarting {
		return ignoreMissing(err)
	}
	_, err = e.set(ctx, tx, run, core.RunRunning, core.RunChange{})
	return err
}

// Blocker is the finish check: "" when no run is open and no merge_branch merging or in CI, else
// why the thread cannot end.
func (e *Engine) Blocker(ctx context.Context, q core.DB, t core.Thread) (string, error) {
	runs, err := core.ListAgentRuns(ctx, q, t.UserID, t.ID, core.RunFilter{Status: core.RunOpen})
	if err != nil {
		return "", err
	}
	if len(runs) > 0 {
		return "sub-agents are still running: " + handles(runs) + " (wait for their results, or cancel_agent the ones you no longer need)", nil
	}
	merges, err := core.OpenBranchMerges(ctx, q, t.ID)
	if err != nil || len(merges) == 0 {
		return "", err
	}
	return "merge_branch is still merging: " + strings.Join(merges, ", ") + " (wait for its result)", nil
}

func ignoreMissing(err error) error {
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	return err
}
