package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/riverqueue/river"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
)

// A reopened thread forgets its branch where its pull request was merged (branch_created false) and the
// branch stays on the host until new work comes. It is never deleted or moved back: a request that the
// host carries out late would take the new work with it, whatever was locked or checked before it was
// sent. It only moves forward (renewBranch), which the host refuses once the branch has moved on.

// leftBranch is what is on the host under the name of a thread branch the thread has no record of.
type leftBranch struct {
	head   string // "" = no such branch
	merged bool   // head is what a merged pull request took in: new work must not build on it
	extra  bool   // commits were pushed after the merge and are not in the base
}

func (o *Orchestrator) leftBranch(ctx context.Context, t core.Thread, r ghops.Repo, base string) (leftBranch, error) {
	head, err := o.gh.RefSHA(ctx, r, t.Branch)
	if ghops.Status(err) == 404 {
		return leftBranch{}, nil
	}
	if err != nil {
		return leftBranch{}, err
	}
	merged, err := o.gh.MergedHeads(ctx, r, t.Branch)
	if err != nil || len(merged) == 0 || slices.Contains(merged, head) {
		return leftBranch{head: head, merged: len(merged) > 0}, err
	}
	in, err := o.gh.Absorbed(ctx, r, base, head)
	return leftBranch{head: head, extra: !in}, err
}

// renewBranch moves a merged thread branch to the base's content: to the base itself when that is ahead of
// it, else (squashed, rebased) to a commit with the base's tree on top of both.
func (o *Orchestrator) renewBranch(ctx context.Context, t core.Thread, r ghops.Repo, base, head string) error {
	to, err := o.gh.RefSHA(ctx, r, base)
	if err != nil {
		return err
	}
	ahead, err := o.gh.IsAncestor(ctx, r, head, to)
	if err != nil {
		return err
	}
	if !ahead {
		if to, err = o.gh.CreateCommit(ctx, r, to, []string{to, head}, fmt.Sprintf("Start again from %s (#%d)", base, t.No)); err != nil {
			return err
		}
	}
	return o.gh.UpdateRef(ctx, r, t.Branch, to, false)
}

// keepBranch records a thread branch that got commits after its pull request merged as the thread's again,
// so open_pr delivers them and finish does not leave them behind, and tells the lead.
func (o *Orchestrator) keepBranch(ctx context.Context, t core.Thread, repo, base, head string) error {
	o.WarmProject(ctx, t.ProjectID) // telling the lead may open its session
	return o.inTxRetry(ctx, func(tx *core.Tx) error {
		cur, err := core.LockThread(ctx, tx, t.ID)
		if err != nil {
			return ignoreNotFound(err)
		}
		if tr, err := core.ThreadRepoOf(ctx, tx, t.ID, repo); err != nil || tr.BranchCreated {
			return ignoreNotFound(err)
		}
		if err := core.MarkThreadBranch(ctx, tx, t.ID, repo, base); err != nil {
			return err
		}
		if err := o.NotifyLead(ctx, tx, cur, fmt.Sprintf("（平台）[Thread #%d · 任务分支有没合并的提交] %s 的 PR 合并之后，任务分支 %s 上又有新提交（现在在 %s），还不在 %s 里。"+
			"分支已保留，后面的合并会接着它做。要交付就再调用 open_pr；和基准分支有冲突时，先让子代理把 %s 合进来解决。", cur.No, repo, t.Branch, head, base, base)); err != nil {
			return err
		}
		return tx.EmitThread(ctx, t.ID)
	})
}

// mergedBranchArgs is a merged_branch_check job: after a reopen, look for commits pushed to the thread
// branch after its pull request merged (keepBranch), so they are not forgotten when no new work comes.
type mergedBranchArgs struct {
	ThreadID string `json:"thread_id"`
	Repo     string `json:"repo"`
}

// Kind implements river.JobArgs.
func (mergedBranchArgs) Kind() string { return "merged_branch_check" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (mergedBranchArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: jobs.HostQueue, MaxAttempts: jobs.HostAttempts}
}

type mergedBranchWorker struct {
	river.WorkerDefaults[mergedBranchArgs]
	o *Orchestrator
}

func (w *mergedBranchWorker) Timeout(*river.Job[mergedBranchArgs]) time.Duration { return time.Minute }

func (w *mergedBranchWorker) Work(ctx context.Context, job *river.Job[mergedBranchArgs]) error {
	o, a := w.o, job.Args
	t, err := core.ThreadByID(ctx, o.core.Pool, a.ThreadID)
	if err != nil {
		return ignoreNotFound(err)
	}
	if tr, err := core.ThreadRepoOf(ctx, o.core.Pool, t.ID, a.Repo); err != nil || tr.BranchCreated {
		return ignoreNotFound(err)
	}
	p, err := o.Project(ctx, t.ProjectID)
	if err != nil {
		return err
	}
	repos, err := o.gh.ReposOf(ctx, p)
	r, ok := ghops.Find(repos, a.Repo)
	if err != nil || !ok {
		return ignoreNoRepo(err) // !ok: the project no longer has it
	}
	base := o.BaseFor(ctx, o.core.Pool, t, r)
	left, err := o.leftBranch(ctx, t, r, base)
	if err != nil || !left.extra {
		return err
	}
	return o.keepBranch(ctx, t, r.Slug, base, left.head)
}

func ignoreNotFound(err error) error {
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	return err
}

func ignoreNoRepo(err error) error {
	if errors.Is(err, ghops.ErrNoRepo) {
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
