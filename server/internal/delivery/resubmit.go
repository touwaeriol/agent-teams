package delivery

import (
	"context"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// resubmitTx puts a thread that went back to running (a conflict, a reject) with its pull
// requests still open into review again (threads.md "结束"): pr_state open, merge_error cleared. Same preconditions as opening a pull request: an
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
	// A reminder sent before does not count: the lead is reminded again.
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

// reviewWait says what comes of a thread in review, by how it is delivered; what its lead does about GitHub
// CI first is core.CISays.
var reviewWait = map[string]string{
	core.DeliverPR:     "when you are done with it call finish with your final report as the summary; the PR is left for a person to merge on GitHub",
	core.DeliverAuto:   "merge the PR yourself with merge_pr (the platform does not), then call finish with your final report as the summary",
	core.DeliverManual: "waiting for the user's acceptance on the page (after acceptance the platform merges, and that merge ends the thread)",
}

// ReviewWait is reviewWait for the thread.
func ReviewWait(t core.Thread) string { return reviewWait[deliveryOf(t)] }

// prOpenWhy says in the reminders where an open pull request stands and what the lead does about GitHub CI first,
// by CI mode.
var prOpenWhy = map[string]string{
	core.CIModeChecks:     "PR 已开好；平台不看 GitHub CI，流程要求你先自己确认 PR 的检查全部通过",
	core.CIModeBackground: "PR 已开好；平台不看 GitHub CI，流程要求不等，收尾前看一眼：已失败的先派修复，没跑完的写进汇报",
	core.CIModeOff:        "PR 已开好；流程不要求看 GitHub CI",
}

func openWhy(t core.Thread) string { return prOpenWhy[core.DeliveryOfThread(t).CI] }

// FinishWithPR runs inside finish for a thread that has pull requests: a thread back in running
// with open PRs is resubmitted for review (refused while work is open). It returns what is said of that
// ("" when it is not in review).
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
		return "The thread is resubmitted (review)" + acceptance(t) + ".", nil
	}
	if open, err := anyOpenPR(ctx, tx, t.ID); err != nil || t.Status != "review" || !open {
		return "", err
	}
	return "The thread is in review" + acceptance(t) + ".", nil
}

// acceptance is what a thread in review still waits for whatever its lead does: the user, under manual.
func acceptance(t core.Thread) string {
	if deliveryOf(t) != core.DeliverManual {
		return ""
	}
	return ": " + ReviewWait(t)
}
