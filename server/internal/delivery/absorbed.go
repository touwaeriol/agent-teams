package delivery

import (
	"context"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// ForgetAbsorbed looks at every repository where the thread has a thread branch and no pull
// request (core.ThreadRepo.NeedsPR) and forgets the thread branch of those whose changes are all
// in the base already (ghops.Absorbed): the work reached the base another way, for example a
// member branch's pull request merged straight into it, so there is nothing left to open a PR
// for and the thread can end. Their thread branches are deleted on the host (as for a reopened
// thread whose PR merged), so new work cuts them again from the updated base. It returns the
// repositories that still wait for a pull request. A repository it cannot judge (GitHub
// unreachable) is left waiting.
func (e *Engine) ForgetAbsorbed(ctx context.Context, threadID string) ([]string, error) {
	t, err := core.ThreadByID(ctx, e.core.Pool, threadID)
	if err != nil {
		return nil, err
	}
	rows, err := core.ThreadRepos(ctx, e.core.Pool, t.ID)
	if err != nil {
		return nil, err
	}
	standalone, err := core.StandaloneRepos(ctx, e.core.Pool, t.ProjectID)
	if err != nil {
		return nil, err
	}
	var left, absorbed []string
	for _, tr := range rows {
		if !tr.NeedsPR(standalone) {
			continue
		}
		if e.absorbed(ctx, t, tr.Repo) {
			absorbed = append(absorbed, tr.Repo)
		} else {
			left = append(left, tr.Repo)
		}
	}
	if len(absorbed) == 0 {
		return left, nil
	}
	merging := false
	err = e.core.InTx(ctx, func(tx *core.Tx) error {
		if _, err := core.LockThread(ctx, tx, t.ID); err != nil {
			return err
		}
		// A merge that started meanwhile writes to the thread branch: leave it all as it is.
		active, err := core.MergeQueue(ctx, tx, t.ID, true)
		if merging = len(active) > 0; err != nil || merging {
			return err
		}
		for _, slug := range absorbed {
			if err := core.UpdateThreadRepo(ctx, tx, t.ID, slug, map[string]any{"branch_created": false}); err != nil {
				return err
			}
		}
		return tx.EmitThread(ctx, t.ID)
	})
	if err != nil || merging {
		return append(left, absorbed...), err
	}
	e.orch.DeleteThreadBranches(ctx, t, absorbed)
	return left, nil
}

// absorbed reports a repository whose thread branch has nothing the base lacks.
func (e *Engine) absorbed(ctx context.Context, t core.Thread, slug string) bool {
	repo, err := e.repoIn(ctx, t.ProjectID, slug)
	if err != nil {
		return false
	}
	base := e.orch.BaseFor(ctx, e.core.Pool, t, repo)
	if base == "" {
		return false
	}
	ok, err := e.gh.Absorbed(ctx, repo, base, t.Branch)
	if err != nil {
		e.log.Warn("thread branch absorbed check", "thread_id", t.ID, "repo", slug, "err", err)
	}
	return ok && err == nil
}
