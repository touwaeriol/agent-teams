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

// A thread forgets its branch (branch_created false) when it is reopened after its pull request merged, and
// when finish finds its work in the base already. The branch stays on the host until new work comes. It is
// never deleted or moved back: a request that the host carries out late would take the new work with it,
// whatever was locked or checked before it was sent. It only moves forward (renewBranch), which the host
// refuses once the branch has moved on.

// leftBranch is what is on the host under the name of a thread branch the thread has no record of.
type leftBranch struct {
	head string    // "" = no such branch
	in   bool      // the base has its work: new work starts from the base (renewBranch)
	from *ghops.PR // the merged pull request that did not bring all of it to the base (keepBranch); nil = none
}

func (o *Orchestrator) leftBranch(ctx context.Context, t core.Thread, r ghops.Repo, base string) (leftBranch, error) {
	head, err := o.gh.RefSHA(ctx, r, t.Branch)
	if ghops.Status(err) == 404 {
		return leftBranch{}, nil
	}
	if err != nil || r.Standalone() {
		return leftBranch{head: head}, err
	}
	merged, err := o.gh.MergedPRs(ctx, r, t.Branch)
	if err != nil {
		return leftBranch{}, err
	}
	if slices.ContainsFunc(merged, func(pr ghops.PR) bool { return pr.Head.SHA == head && pr.Base.Ref == base }) {
		return leftBranch{head: head, in: true}, nil
	}
	in, err := o.gh.Absorbed(ctx, r, base, head) // also when head is an ancestor of the base
	if err != nil || in || len(merged) == 0 {
		return leftBranch{head: head, in: in}, err
	}
	from := &merged[0]
	if i := slices.IndexFunc(merged, func(pr ghops.PR) bool { return pr.Head.SHA == head }); i >= 0 {
		from = &merged[i]
	}
	return leftBranch{head: head, from: from}, nil
}

// renewBranch moves a thread branch whose work is in the base to the base's content: to the base itself when that is ahead of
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

// keepBranch records a thread branch with work the base lacks after a pull request merged (into another
// branch, or before the last commits) as the thread's again, so open_pr delivers it and finish does not
// leave it behind, and tells the lead.
func (o *Orchestrator) keepBranch(ctx context.Context, t core.Thread, repo, base string, left leftBranch) error {
	merged := fmt.Sprintf("%s 的 PR #%d 合并进了 %s", repo, left.from.Number, left.from.Base.Ref)
	if left.from.Head.SHA != left.head {
		merged += "，之后任务分支上又有新提交"
	}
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
		if err := o.NotifyLead(ctx, tx, cur, fmt.Sprintf("（平台）[Thread #%d · 任务分支有没合并的提交] %s。任务分支 %s（现在在 %s）的内容还没有全部进入这个任务的基准分支 %s。"+
			"分支已保留，后面的合并会接着它做。要交付到 %s 就再调用 open_pr，拿不准就问用户；有冲突时，先让子代理把 %s 合进来解决。",
			cur.No, merged, t.Branch, left.head, base, base, base)); err != nil {
			return err
		}
		return tx.EmitThread(ctx, t.ID)
	})
}

// mergedBranchArgs is a merged_branch_check job: after a reopen, look for work on the thread
// branch that its merged pull request did not bring to the base (keepBranch), so it is not forgotten when no
// new work comes.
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
	if err != nil || left.from == nil {
		return err
	}
	return o.keepBranch(ctx, t, r.Slug, base, left)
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
