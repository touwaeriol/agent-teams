package delivery

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
)

// The cleanup after a thread ended runs as River jobs inserted by the transaction that ends it: it is
// neither lost with the request or the process nor waited for. A thread going again by then keeps its
// checkouts and branches until it next ends.

// checkoutsArgs is a thread_checkouts_clean job: git.cleanup on the nodes the thread used.
type checkoutsArgs struct {
	ThreadID string `json:"thread_id"`
}

// Kind implements river.JobArgs.
func (checkoutsArgs) Kind() string { return "thread_checkouts_clean" }

// branchesArgs is a thread_branches_delete job: the branches of the thread's members and runs.
type branchesArgs struct {
	ThreadID string `json:"thread_id"`
}

// Kind implements river.JobArgs.
func (branchesArgs) Kind() string { return "thread_branches_delete" }

type checkoutsWorker struct {
	river.WorkerDefaults[checkoutsArgs]
	e *Engine
}

func (w *checkoutsWorker) Work(ctx context.Context, job *river.Job[checkoutsArgs]) error {
	t, clean, err := w.e.toClean(ctx, job.Args.ThreadID)
	if err != nil || !clean {
		return err
	}
	return w.e.core.InTx(ctx, func(tx *core.Tx) error { return w.e.queueCleanupTx(ctx, tx, t, true) })
}

type branchesWorker struct {
	river.WorkerDefaults[branchesArgs]
	e *Engine
}

func (w *branchesWorker) Timeout(*river.Job[branchesArgs]) time.Duration { return 10 * time.Minute }

func (w *branchesWorker) Work(ctx context.Context, job *river.Job[branchesArgs]) error {
	t, clean, err := w.e.toClean(ctx, job.Args.ThreadID)
	if err != nil || !clean {
		return err
	}
	w.e.deleteMemberBranches(ctx, t) // logs its failures; only a job cut short runs again
	return ctx.Err()
}

// UseJobs gives the engine the River client for its jobs (before the registry is built).
func (e *Engine) UseJobs(reg *jobs.Registry) {
	e.jobs = reg
	river.AddWorker(reg.Workers(), &checkoutsWorker{e: e})
	river.AddWorker(reg.Workers(), &branchesWorker{e: e})
}

// ThreadEnded queues the cleanup after done/archived/failed (§8.4) in the transaction that ends the
// thread: git.cleanup on every node it used (worktrees with unpushed work are kept and reported) and the
// branches of the members that worked there (core.ThreadWorkers: project members too; the members stay).
func (e *Engine) ThreadEnded(ctx context.Context, tx *core.Tx, threadID string) error {
	sqlTx, err := tx.SQLTx()
	if err != nil {
		return err
	}
	if err := e.jobs.InsertTx(ctx, sqlTx, checkoutsArgs{ThreadID: threadID}, &river.InsertOpts{MaxAttempts: 10}); err != nil {
		return err
	}
	return e.jobs.InsertTx(ctx, sqlTx, branchesArgs{ThreadID: threadID}, &river.InsertOpts{Queue: jobs.HostQueue, MaxAttempts: 5})
}

// toClean loads a thread that ended; false: it is gone (PurgeThread cleaned it) or going again, or it is
// a session whose local folder (and what was checked out in it) 已解决 keeps until it is deleted.
func (e *Engine) toClean(ctx context.Context, threadID string) (core.Thread, bool, error) {
	t, err := core.ThreadByID(ctx, e.core.Pool, threadID)
	if err != nil {
		return t, false, ignoreMissing(err)
	}
	return t, core.ThreadEnded(t.Status) && !localSession(ctx, e.core.Pool, t), nil
}
