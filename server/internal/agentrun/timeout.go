package agentrun

import (
	"context"
	"fmt"
	"time"

	"github.com/riverqueue/river"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// A run's timeout is two one-shot River jobs, no polling: at timeout_at the lead is warned, and
// timeout_min/4 later the run is cancelled as timed_out. Each job checks it still concerns the run
// (still working, the same timeout_at): a run that went back to the queue, ended or started again
// got a new job, a paused one gets a fresh timeout when its thread resumes.

const (
	stageWarn   = "warn"
	stageCancel = "cancel"
)

// timeoutArgs is an agent_run_timeout job for the run's start whose timeout_at is Due.
type timeoutArgs struct {
	UserID string    `json:"user_id"`
	RunID  string    `json:"run_id"`
	Stage  string    `json:"stage"`
	Due    time.Time `json:"due"`
}

// Kind implements river.JobArgs.
func (timeoutArgs) Kind() string { return "agent_run_timeout" }

type timeoutWorker struct {
	river.WorkerDefaults[timeoutArgs]
	e *Engine
}

func (w *timeoutWorker) Work(ctx context.Context, job *river.Job[timeoutArgs]) error {
	return w.e.cs.InTx(ctx, func(tx *core.Tx) error { return w.e.timeout(ctx, tx, job.Args) })
}

// restart moves a run (back) to work with a fresh timeout: a start, a reopen, a rework. The
// timeout runs from there; microseconds, as stored, so the job recognizes its start.
func (e *Engine) restart(ctx context.Context, tx *core.Tx, run core.AgentRun, to string, ch core.RunChange) (core.AgentRun, error) {
	due := e.Now().Add(time.Duration(run.TimeoutMin) * e.Minute).Truncate(time.Microsecond)
	ch.TimeoutAt = &due
	run, err := e.set(ctx, tx, run, to, ch)
	if err != nil {
		return run, err
	}
	return run, e.queueTimeout(ctx, tx, run, stageWarn, due)
}

// queueTimeout inserts the stage's job for the start whose timeout_at is due.
func (e *Engine) queueTimeout(ctx context.Context, tx *core.Tx, run core.AgentRun, stage string, due time.Time) error {
	sqlTx, err := tx.SQLTx()
	if err != nil {
		return err
	}
	at := due
	if stage == stageCancel {
		at = e.Now().Add(e.grace(run))
	}
	return e.jobs.InsertTx(ctx, sqlTx, timeoutArgs{UserID: run.UserID, RunID: run.ID, Stage: stage, Due: due.UTC()},
		&river.InsertOpts{ScheduledAt: at, MaxAttempts: 5, UniqueOpts: river.UniqueOpts{ByArgs: true}})
}

// grace is how long after the warning a run is cancelled.
func (e *Engine) grace(run core.AgentRun) time.Duration {
	return time.Duration(run.TimeoutMin) * e.Minute / 4
}

func (e *Engine) timeout(ctx context.Context, tx *core.Tx, a timeoutArgs) error {
	run, err := core.LockAgentRun(ctx, tx, a.UserID, a.RunID)
	if err != nil || !working(run.Status) || halted(run) || run.TimeoutAt == nil || !run.TimeoutAt.Equal(a.Due) {
		return ignoreMissing(err)
	}
	if a.Stage == stageCancel {
		return e.timedOut(ctx, tx, run)
	}
	if run.WarnedAt != nil && !run.WarnedAt.Before(a.Due) {
		return nil // warned for this start already
	}
	if err := core.MarkRunWarned(ctx, tx, run); err != nil {
		return err
	}
	if _, err := tx.Emit(ctx, run.ProjectID, &run.ThreadID, core.EvAgentRun, "",
		map[string]any{"thread_id": run.ThreadID, "handle": run.Handle, "status": run.Status, "run_id": run.ID}); err != nil {
		return err
	}
	t, err := core.ThreadByID(ctx, tx, run.ThreadID)
	if err != nil {
		return err
	}
	text := fmt.Sprintf("[Agent %s · 超时提醒] 已运行 %d 分钟，%d 分钟后平台会自动取消（timed_out）。还在正常推进就不用管；不需要了就 cancel_agent(%q)。",
		run.Handle, run.TimeoutMin, run.TimeoutMin/4, run.Handle)
	if err := e.notifyLead(ctx, tx, t, run.ID, &core.SystemEventRef{Agent: run.Handle}, text); err != nil {
		return err
	}
	return e.queueTimeout(ctx, tx, run, stageCancel, *run.TimeoutAt)
}

// timedOut closes the run's session and ends it as timed_out.
func (e *Engine) timedOut(ctx context.Context, tx *core.Tx, run core.AgentRun) error {
	if err := e.sessions.CloseRunSession(ctx, tx, run, string(protocol.AgentErrorKindTimeout)); err != nil {
		return err
	}
	res := pendingResult(run)
	res.ErrorKind, res.Branch = ptr(protocol.AgentErrorKindTimeout), optional(run.Branch)
	e.salvage(ctx, tx, run, &res)
	_, err := e.finish(ctx, tx, run, core.RunTimedOut, res)
	return err
}

// notifyLead tells the thread's lead something about a run (runID; a platform note, not a result)
// or about a merge (runID "").
func (e *Engine) notifyLead(ctx context.Context, tx *core.Tx, t core.Thread, runID string, ref *core.SystemEventRef, text string) error {
	lead, err := core.Lead(ctx, tx, t.ID)
	if err != nil {
		return ignoreMissing(err)
	}
	meta := map[string]any{"to": lead.Name}
	if runID != "" {
		meta["run_id"] = runID
	}
	ev := core.SystemEvent{Type: core.EventAgent, Title: text, Ref: ref}
	_, err = e.orch.Deliver(ctx, tx, lead, orchestrator.Delivery{Text: text, Kind: "system", Priority: leadEventPriority,
		Record: core.EventRecord(t.ID, text, ev, meta)})
	return err
}
