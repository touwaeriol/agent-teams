package titles

import (
	"context"
	"errors"
	"log/slog"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Notifier pushes the project event the sidebar and the session page follow.
type Notifier interface {
	User(ctx context.Context, userID, typ string, payload any)
}

// Namer names sessions from their employee's replies.
type Namer struct {
	Store  *store.Store
	Events Notifier
	Log    *slog.Logger
}

// FromReply makes the reply's first # heading the session's title while it still is the one taken
// from the first message (truncated) or the attachments one (fallback): a later reply with a
// heading can still name it; a title the user typed or one already taken from a reply stays.
// Taken names get (2), (3) … (store.TryNumbered).
func (n Namer) FromReply(ctx context.Context, projectID, reply string) {
	title := Heading(reply)
	if title == "" {
		return
	}
	var userID string
	err := store.TryNumbered(title, func(name string) (err error) {
		userID, err = n.Store.SetReplyTitle(ctx, projectID, name)
		return err
	})
	switch {
	case errors.Is(err, store.ErrTitleKept):
	case err != nil:
		n.Log.Warn("session title from reply", "project", projectID, "err", err)
	case n.Events != nil:
		n.Events.User(ctx, userID, "project", map[string]any{"project_id": projectID, "op": "update"})
	}
}
