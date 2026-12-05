package orchestrator

import (
	"context"
	"errors"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// NotifyLead delivers a platform note (merges, CI, acceptance) to the thread's lead as a system
// event parsed from the text. A failed worktree refresh only costs the refresh: it must not roll
// back what the note reports.
func (o *Orchestrator) NotifyLead(ctx context.Context, tx *core.Tx, th core.Thread, text string) error {
	lead, err := core.Lead(ctx, tx, th.ID)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := tx.Savepoint(ctx, func(sub *core.Tx) error { return o.RefreshWorktree(ctx, sub, lead) }); err != nil {
		o.log.Warn("refresh lead worktree", "thread_id", th.ID, "err", err)
	}
	ev := core.EventFromText(text)
	_, err = o.Deliver(ctx, tx, lead, Delivery{Text: text, Kind: "system", Priority: "later", Event: &ev})
	return err
}
