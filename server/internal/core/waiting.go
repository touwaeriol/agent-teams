package core

import (
	"context"
	"log/slog"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// EvProjectWaiting is the op of the user event "project" saying that a project's count of
// things waiting on the user (ProjectView.waiting) may have changed: the client refetches it.
const EvProjectWaiting = "waiting"

// NotifyProjectWaiting signals the project's owner, once the transaction has committed, that
// what waits on them in the project (store.UserCardOpen, store.ReviewAwaitsUser) may have
// changed: a user event "project" {project_id, op: "waiting"}. It carries no count: a refetch
// after the commit reads the right one, where counts taken by concurrent transactions could
// arrive in the wrong order. Once per project and transaction; written in its own transaction,
// so the owner's event row is not locked while this one runs. A failure is logged: the client
// still refetches on its own (focus, staleness).
func (tx *Tx) NotifyProjectWaiting(projectID string) {
	if projectID == "" || tx.waiting[projectID] {
		return
	}
	if tx.waiting == nil {
		tx.waiting = map[string]bool{}
	}
	tx.waiting[projectID] = true
	s := tx.store
	tx.AfterCommit(func(ctx context.Context) {
		ctx = context.WithoutCancel(ctx)
		err := s.InTx(ctx, func(tx *Tx) error {
			var owner string
			if err := store.QueryRow(ctx, tx, `SELECT user_id FROM at_projects WHERE id = $1`, projectID).Scan(&owner); err != nil {
				return MapErr(err)
			}
			_, err := tx.EmitUser(ctx, owner, "project", map[string]any{"project_id": projectID, "op": EvProjectWaiting})
			return err
		})
		if err != nil {
			slog.WarnContext(ctx, "notify project waiting", "project_id", projectID, "err", err)
		}
		if s.Waiting != nil {
			s.Waiting(ctx, projectID)
		}
	})
}

// UserRepliedIn runs when the user writes in conversation c: a notify_user request still open there
// is answered, so the project's waiting state is synced (NotifyProjectWaiting) and its system
// notification withdrawn.
func UserRepliedIn(ctx context.Context, tx *Tx, c Conversation) error {
	if c.ProjectID == nil {
		return nil
	}
	var open bool
	err := store.QueryRow(ctx, tx, `SELECT EXISTS (SELECT 1 FROM at_notification_items
		WHERE conversation_id = $1 AND kind = 'ai_request' AND status <> 'resolved')`, c.ID).Scan(&open)
	if open {
		tx.NotifyProjectWaiting(*c.ProjectID)
	}
	return MapErr(err)
}
