package delivery

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
)

// CI in the background (ci.mode = background): merges and pull requests do not wait for the
// checks. The commits they leave are watched instead (at_ci_watch): the merge loop reads their
// checks on its own tick (webhooks kick it), records them like any CI run, and once they conclude
// stops watching; a failure is told once per commit — to the lead while the thread goes, to the
// coordinator once it ended or for a merged pull request's merge commit.

// What a watched commit is.
const (
	watchBranch = "branch" // the thread branch head (a merge, the head of a pull request)
	watchMerged = "merged" // the commit a merged pull request left on its base
)

type ciWatch struct {
	ID        int64
	ProjectID string
	ThreadID  string
	Repo      string
	SHA       string `gorm:"column:sha"`
	PRNumber  *int   `gorm:"column:pr_number"`
	Kind      string
	CreatedAt time.Time
}

// watchCI starts watching a commit (once: a commit watched before is not watched again). A new
// thread branch head replaces the older ones (smaller ids): its checks cover them. An old head
// seen again changes nothing, so it cannot drop a newer head.
func watchCI(ctx context.Context, tx *core.Tx, t core.Thread, repo, sha, kind string, pr *int) error {
	if err := core.LockProject(ctx, tx, t.ProjectID); err != nil {
		return err
	}
	var id int64
	res := tx.Gorm(ctx).Raw(`INSERT INTO at_ci_watch (project_id, thread_id, repo, sha, pr_number, kind)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (thread_id, repo, sha) DO NOTHING RETURNING id`, t.ProjectID, t.ID, repo, sha, pr, kind).Scan(&id)
	if res.Error != nil || res.RowsAffected == 0 || kind != watchBranch {
		return res.Error
	}
	return tx.Gorm(ctx).Exec(`UPDATE at_ci_watch SET settled_at = now()
		WHERE thread_id = ? AND repo = ? AND kind = 'branch' AND id < ? AND settled_at IS NULL`, t.ID, repo, id).Error
}

// watchInBackground is watchCI for a project whose CI runs in the background (nothing otherwise).
func watchInBackground(ctx context.Context, tx *core.Tx, t core.Thread, repo, sha, kind string, pr *int) error {
	d, err := core.DeliveryOf(ctx, tx, t.ProjectID)
	if err != nil || !d.CIInBackground() {
		return err
	}
	return watchCI(ctx, tx, t, repo, sha, kind, pr)
}

// watchMergedPRs watches the merge commits of the thread's merged pull requests (found on the
// next tick: GitHub is not called inside the transaction).
func watchMergedPRs(ctx context.Context, tx *core.Tx, t core.Thread) error {
	repos, err := core.ThreadRepos(ctx, tx, t.ID)
	if err != nil {
		return err
	}
	for _, r := range repos {
		if r.PRNumber == nil || r.PRState != "merged" {
			continue
		}
		if err := watchInBackground(ctx, tx, t, r.Repo, "", watchMerged, r.PRNumber); err != nil {
			return err
		}
	}
	return nil
}

// ciWatchTick reads the checks of every watched commit.
func (e *Engine) ciWatchTick(ctx context.Context) {
	var open []ciWatch
	if err := e.core.Pool.Gorm(ctx).Table("at_ci_watch").Where("settled_at IS NULL").Order("id").Find(&open).Error; err != nil {
		e.log.Warn("ci watch", "err", err)
		return
	}
	for _, w := range open {
		if err := e.watchStep(ctx, w); err != nil {
			e.log.Warn("ci watch step", "thread_id", w.ThreadID, "sha", w.SHA, "err", err)
		}
	}
}

func (e *Engine) watchStep(ctx context.Context, w ciWatch) error {
	t, err := core.ThreadByID(ctx, e.core.Pool, w.ThreadID)
	if err != nil {
		return ignoreMissing(err)
	}
	d, err := core.DeliveryOf(ctx, e.core.Pool, t.ProjectID)
	if err != nil {
		return err
	}
	rules, waited := e.effectiveCIRules(d), e.now().Sub(w.CreatedAt)
	repo, err := e.repoIn(ctx, t.ProjectID, w.Repo)
	if err != nil || !rules.Reads() {
		return errors.Join(err, e.settle(ctx, w)) // the repository is gone, or CI was turned off
	}
	if w.SHA == "" {
		return e.findMergeCommit(ctx, repo, w, waited >= rules.Timeout)
	}
	checks, err := e.gh.CheckRuns(ctx, repo, w.SHA)
	if errors.Is(err, ghops.ErrNoChecks) || (err != nil && (isPermanentMergeErr(err) || waited >= rules.Timeout)) {
		return e.settle(ctx, w) // nothing to read (no checks:read, a standalone repository) or no more trying
	}
	if err != nil {
		return err
	}
	if err := e.recordChecks(ctx, t, nil, w.SHA, checks); err != nil {
		return err
	}
	switch v, failed := Evaluate(checks, rules, waited); v {
	case CIPending:
		return nil
	case CIFail:
		return e.watchFailed(ctx, w, failed)
	}
	return e.settle(ctx, w)
}

// findMergeCommit fills in the merge commit of a merged pull request. A commit watched already
// (a fast-forward merge leaves the thread branch head) becomes the merged one instead.
func (e *Engine) findMergeCommit(ctx context.Context, repo ghops.Repo, w ciWatch, late bool) error {
	pr, err := e.gh.GetPR(ctx, repo, *w.PRNumber)
	if err == nil && pr.MergeCommitSHA == "" {
		err = fmt.Errorf("%s#%d has no merge commit yet", w.Repo, *w.PRNumber)
	}
	if err != nil {
		if late || isPermanentMergeErr(err) {
			return e.settle(ctx, w)
		}
		return err
	}
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		res := tx.Gorm(ctx).Table("at_ci_watch").Where("thread_id = ? AND repo = ? AND sha = ?", w.ThreadID, w.Repo, pr.MergeCommitSHA).
			Update("kind", watchMerged)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 { // the placeholder stays, settled, so the pull request is not watched again
			return tx.Gorm(ctx).Table("at_ci_watch").Where("id = ?", w.ID).Update("settled_at", e.now().UTC()).Error
		}
		return tx.Gorm(ctx).Table("at_ci_watch").Where("id = ?", w.ID).Update("sha", pr.MergeCommitSHA).Error
	})
}

func (e *Engine) settle(ctx context.Context, w ciWatch) error {
	return e.core.Pool.Gorm(ctx).Table("at_ci_watch").Where("id = ? AND settled_at IS NULL", w.ID).
		Update("settled_at", e.now().UTC()).Error
}

// watchFailed stops watching a failed commit and tells someone, in one transaction: once per commit.
func (e *Engine) watchFailed(ctx context.Context, w ciWatch, failed []core.CheckView) error {
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		res := tx.Gorm(ctx).Table("at_ci_watch").Where("id = ? AND settled_at IS NULL", w.ID).Update("settled_at", e.now().UTC())
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		t, err := core.ThreadByID(ctx, tx, w.ThreadID)
		if err != nil {
			return err
		}
		if w.Kind == watchMerged || core.ThreadEnded(t.Status) {
			what := fmt.Sprintf("%s 上 %s 的后台 CI 没有通过（任务已结束或 PR 已合并），请安排修复（比如开一个新任务）", w.Repo, commitOf(w))
			return e.orch.ReportUp(ctx, tx, t, "CI 失败", failedList(what, failed))
		}
		what := fmt.Sprintf("%s 上 %s 的后台 CI 没有通过（后台 CI 不挡合并），请安排修复", w.Repo, commitOf(w))
		return e.orch.NotifyLead(ctx, tx, t, ciFailedText(t, what, failed))
	})
}

func commitOf(w ciWatch) string {
	short := w.SHA[:min(len(w.SHA), 12)]
	if w.Kind == watchMerged && w.PRNumber != nil {
		return fmt.Sprintf("PR #%d 的合并提交 %s", *w.PRNumber, short)
	}
	if w.Kind == watchMerged {
		return "PR 的合并提交 " + short
	}
	return "任务分支的提交 " + short
}
