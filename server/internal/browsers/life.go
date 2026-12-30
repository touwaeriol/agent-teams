package browsers

import (
	"context"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The rows as the hub (internal/browserhub) moves them through their life. Its callers checked whose
// they are.

// ByID loads any user's open browser.
func ByID(ctx context.Context, db store.DB, id string) (Browser, error) {
	return scan(store.QueryRow(ctx, db, `SELECT `+cols+` FROM at_browsers WHERE id = $1 AND closed_at IS NULL`, id))
}

// Queue makes an open browser wait for a slot; since is its place in the queue (last_used_at).
func Queue(ctx context.Context, db store.DB, id string, since time.Time, why string) error {
	return store.Affected(store.Exec(ctx, db, `UPDATE at_browsers SET phase = 'queued', error = $3, last_used_at = $2
		WHERE id = $1 AND closed_at IS NULL`, id, since, why))
}

// Queued lists the browsers waiting for a slot, the next one first.
func Queued(ctx context.Context, db store.DB) ([]Browser, error) {
	rows, err := store.Query(ctx, db, `SELECT `+cols+` FROM at_browsers WHERE closed_at IS NULL AND phase = 'queued' ORDER BY last_used_at, id`)
	return store.Collect(rows, err, scan)
}

// Used records when a browser was last used, never moving it back.
func Used(ctx context.Context, db store.DB, id string, at time.Time) error {
	_, err := store.Exec(ctx, db, `UPDATE at_browsers SET last_used_at = $2 WHERE id = $1 AND closed_at IS NULL AND last_used_at < $2`, id, at)
	return err
}

// SetExternalUse records whether the project's browser runs at its own address or in a container.
func SetExternalUse(ctx context.Context, db store.DB, id string, external bool) error {
	return store.Affected(store.Exec(ctx, db, `UPDATE at_browsers SET external = $2 WHERE id = $1 AND closed_at IS NULL`, id, external))
}

// Asked lists the browsers an open request_browser_help waits in.
func Asked(ctx context.Context, db store.DB) ([]string, error) {
	return store.Strings(ctx, db, `SELECT DISTINCT detail->'browser'->>'browser_id' FROM at_questions
		WHERE status = 'open' AND detail->'browser'->>'browser_id' IS NOT NULL`)
}

// OwnOfConversation lists a conversation's own browsers (not its project's).
func OwnOfConversation(ctx context.Context, db store.DB, conversationID string) ([]Browser, error) {
	return list(ctx, db, `conversation_id = $1`, conversationID)
}

// Up lists the user's browsers whose containers run.
func Up(ctx context.Context, db store.DB, userID string) ([]string, error) {
	return store.Strings(ctx, db, `SELECT id FROM at_browsers WHERE user_id = $1 AND closed_at IS NULL AND NOT external AND phase = 'live'`, userID)
}

// LeftProfiles lists the deleted projects whose profile is still with the browser service
// (store.DeleteProject and DeleteUser put them there); ProfileGone takes one off.
func LeftProfiles(ctx context.Context, db store.DB) ([]string, error) {
	return store.Strings(ctx, db, `SELECT project_id FROM at_browser_left_profiles ORDER BY created_at`)
}

// ProfileLeft puts a project there that is deleted already: its browser was still being started.
func ProfileLeft(ctx context.Context, db store.DB, projectID string) error {
	_, err := store.Exec(ctx, db, `INSERT INTO at_browser_left_profiles (project_id)
		SELECT $1 WHERE NOT EXISTS (SELECT 1 FROM at_projects WHERE id = $1) ON CONFLICT DO NOTHING`, projectID)
	return err
}

func ProfileGone(ctx context.Context, db store.DB, projectID string) error {
	_, err := store.Exec(ctx, db, `DELETE FROM at_browser_left_profiles WHERE project_id = $1`, projectID)
	return err
}

// EndedConversations lists the ended tasks and sessions that still have a browser or a tab.
func EndedConversations(ctx context.Context, db store.DB) ([]string, error) {
	return store.Strings(ctx, db, `SELECT t.id FROM at_threads t WHERE t.status IN ('done', 'failed', 'archived')
		AND (EXISTS (SELECT 1 FROM at_browsers b WHERE b.conversation_id = t.id AND b.closed_at IS NULL)
		  OR EXISTS (SELECT 1 FROM at_browser_tabs x WHERE x.conversation_id = t.id))`)
}

// ConversationTabs lists the tabs of a conversation in every browser.
func ConversationTabs(ctx context.Context, db store.DB, conversationID string) ([]Tab, error) {
	return tabs(ctx, db, `t.conversation_id = $1`, conversationID)
}

// LeftoverTabs lists the tabs whose employee's session is over.
func LeftoverTabs(ctx context.Context, db store.DB) ([]Tab, error) {
	return tabs(ctx, db, `t.session_id IS NOT NULL AND NOT EXISTS
		(SELECT 1 FROM at_agent_sessions s WHERE s.id = t.session_id AND s.state <> 'closed')`)
}
