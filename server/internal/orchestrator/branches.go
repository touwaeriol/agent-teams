package orchestrator

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// mergedBranchArgs is a merged_branch_delete job: a reopened thread's branch goes in the repository
// where its PR was merged, so the next delivery cuts it again from the updated base.
type mergedBranchArgs struct {
	ThreadID string `json:"thread_id"`
	Repo     string `json:"repo"`
}

const mergedBranchKind = "merged_branch_delete"

// Kind implements river.JobArgs.
func (mergedBranchArgs) Kind() string { return mergedBranchKind }

// InsertOpts implements river.JobArgsWithInsertOpts: a job is only run again when it was cut short.
func (mergedBranchArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: jobs.HostQueue, MaxAttempts: 5}
}

type mergedBranchWorker struct {
	river.WorkerDefaults[mergedBranchArgs]
	o *Orchestrator
}

func (w *mergedBranchWorker) Timeout(*river.Job[mergedBranchArgs]) time.Duration { return time.Minute }

func (w *mergedBranchWorker) Work(ctx context.Context, job *river.Job[mergedBranchArgs]) error {
	a := job.Args
	t, err := core.ThreadByID(ctx, w.o.core.Pool, a.ThreadID)
	if err != nil {
		return ignoreNotFound(err)
	}
	if tr, err := core.ThreadRepoOf(ctx, w.o.core.Pool, t.ID, a.Repo); err != nil || tr.BranchCreated {
		return ignoreNotFound(err) // cut again already (EnsureThreadBranch): it holds new work
	}
	w.o.DeleteThreadBranches(ctx, t, []string{a.Repo}) // logs a failure
	return ctx.Err()
}

func ignoreNotFound(err error) error {
	if err == core.ErrNotFound {
		return nil
	}
	return err
}

// UseJobs gives the orchestrator the River client for its jobs (before the registry is built).
func (o *Orchestrator) UseJobs(reg *jobs.Registry) {
	o.jobs = reg
	river.AddWorker(reg.Workers(), &mergedBranchWorker{o: o})
}

func (o *Orchestrator) queueMergedBranches(ctx context.Context, tx *core.Tx, threadID string, repos []string) error {
	if len(repos) == 0 {
		return nil
	}
	sqlTx, err := tx.SQLTx()
	if err != nil {
		return err
	}
	for _, repo := range repos {
		if err := o.jobs.InsertTx(ctx, sqlTx, mergedBranchArgs{ThreadID: threadID, Repo: repo}, nil); err != nil {
			return err
		}
	}
	return nil
}

// mergedBranchLeft reports whether the thread's merged branch still waits to be deleted in the repository.
func (o *Orchestrator) mergedBranchLeft(ctx context.Context, threadID, repo string) (bool, error) {
	var left bool
	err := store.QueryRow(ctx, o.core.Pool, `SELECT EXISTS (SELECT 1 FROM river_job WHERE kind = $1
		AND state IN ('available', 'pending', 'retryable', 'running', 'scheduled')
		AND args->>'thread_id' = $2 AND args->>'repo' = $3)`, mergedBranchKind, threadID, repo).Scan(&left)
	return left, err
}
