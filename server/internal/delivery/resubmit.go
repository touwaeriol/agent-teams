package delivery

import (
	"context"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// resubmitTx puts a thread that went back to running (failed checks, a reject) with its pull
// requests still open into review again (threads.md "结束"): pr_state open, merge_error cleared,
// the checks evaluated anew by the merge loop. Same preconditions as opening a pull request: an
// empty merge queue and every main task done (force skips it, as for open_pr). It reports false
// when there is nothing to resubmit (not going, or no open pull request).
// t must be locked.
func (e *Engine) resubmitTx(ctx context.Context, tx *core.Tx, t core.Thread, force bool) (bool, error) {
	if t.Status != "running" && t.Status != "waiting" {
		return false, nil
	}
	open, err := anyOpenPR(ctx, tx, t.ID)
	if err != nil || !open {
		return false, err
	}
	if err := e.prReadyIn(ctx, tx, t, force); err != nil {
		return false, err
	}
	// The checks count anew, so a reminder sent before does not: the lead is reminded again once they pass.
	if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{"pr_state": "open", "merge_error": nil, "done_pending_at": nil,
		"finish_nudged_at": nil, "finish_escalated_at": nil}); err != nil {
		return false, err
	}
	if err := core.SetThreadPRStates(ctx, tx, t.ID, "open"); err != nil {
		return false, err
	}
	if err := tx.EmitThread(ctx, t.ID); err != nil {
		return false, err
	}
	tx.AfterCommit(func(ctx context.Context) { e.Kick(ctx) })
	return true, e.orch.SetStatus(ctx, tx, t, "review", "")
}

// resubmit is resubmitTx in a transaction of its own (open_pr on a thread whose PRs exist).
func (e *Engine) resubmit(ctx context.Context, threadID string, force bool) (bool, error) {
	var done bool
	err := e.core.InTx(ctx, func(tx *core.Tx) error {
		t, err := core.LockThread(ctx, tx, threadID)
		if err != nil {
			return err
		}
		done, err = e.resubmitTx(ctx, tx, t, force)
		return err
	})
	return done, err
}

// ReviewWait says what a thread in review waits for by how it is delivered (and CI
// mode: in the background nothing waits for the checks).
func (e *Engine) ReviewWait(ctx context.Context, q core.DB, t core.Thread) string {
	when, after := "once the PR checks all pass", "once the checks pass"
	if e.ciInBackground(ctx, q, t.ProjectID) {
		when = "right away (GitHub CI runs in the background and holds nothing; a failure is reported to you)"
		after = "without waiting for GitHub CI"
	}
	switch deliveryOf(t) {
	case core.DeliverAuto:
		return when + " you get a \"可以合并\" reminder: merge the PR yourself with merge_pr (the platform does not), then call finish with your final report as the summary"
	case core.DeliverManual:
		return "waiting for the user's acceptance on the page (after acceptance the platform merges " + after + ", and that merge ends the thread)"
	}
	return when + " you get a \"可以收尾\" reminder: call finish with your final report as the summary (the PR is left for a person to merge on GitHub)"
}

// ciInBackground reports a project whose CI runs in the background (false when unreadable).
func (e *Engine) ciInBackground(ctx context.Context, q core.DB, projectID string) bool {
	d, err := core.DeliveryOf(ctx, q, projectID)
	return err == nil && d.CIInBackground()
}

// checksWhy is why open pull requests count as ready in the reminders: their checks passed, or
// (CI in the background) nothing waits for them.
func checksWhy(background bool) string {
	if background {
		return "PR 已开好，CI 在后台兜底，不挡合并"
	}
	return "PR 检查已通过"
}

// FinishWithPR runs inside finish for a thread that has pull requests: a thread back in running
// with open PRs is resubmitted for review (refused while work is open). It returns what the
// thread in review waits for ("" when it is not in review).
func (e *Engine) FinishWithPR(ctx context.Context, tx *core.Tx, t core.Thread) (string, error) {
	t, err := core.LockThread(ctx, tx, t.ID)
	if err != nil {
		return "", err
	}
	resubmitted, err := e.resubmitTx(ctx, tx, t, false)
	if err != nil {
		return "", err
	}
	if resubmitted {
		return "The thread is resubmitted for acceptance (review): " + e.ReviewWait(ctx, tx, t) + ".", nil
	}
	if open, err := anyOpenPR(ctx, tx, t.ID); err != nil || t.Status != "review" || !open {
		return "", err
	}
	return "The thread is in review: " + e.ReviewWait(ctx, tx, t) + ".", nil
}
