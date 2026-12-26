package core

import (
	"context"
	"database/sql"
	"errors"
)

// unseenNotes selects a conversation's (?) events marked key: what they report has not reached the
// employee. The mark's value is the msg_id of the delivery that carries it ("" = none yet); a
// carrier that has not arrived does not count.
func unseenNotes(key string) string {
	return `conversation_id = ? AND kind = '` + EventKind + `' AND meta->>'` + key + `' IS NOT NULL
	AND NOT EXISTS (SELECT 1 FROM at_messages c WHERE c.meta->>'msg_id' = at_messages.meta->>'` + key + `' AND c.delivered_at IS NOT NULL)`
}

// Marks of the note in a thread's chat that says the user changed the goal while the lead was not
// to be woken: GoalUnseenMeta until the lead was told (unseenNotes), GoalWasMeta the goal before.
const (
	GoalUnseenMeta = "goal_unseen"
	GoalWasMeta    = "goal_was"
)

// CarryGoal makes the delivery msgID the one that tells the thread's lead about the user's changes
// of the goal, and returns the goal the lead knows ("" = it was told of every change).
func CarryGoal(ctx context.Context, tx *Tx, threadID, msgID string) (string, error) {
	var was string
	err := tx.Gorm(ctx).Raw(`WITH n AS (UPDATE at_messages SET meta = meta || jsonb_build_object('`+GoalUnseenMeta+`', ?::text)
		WHERE `+unseenNotes(GoalUnseenMeta)+` RETURNING id, meta->>'`+GoalWasMeta+`' AS was)
		SELECT was FROM n ORDER BY id LIMIT 1`, msgID, threadID).Row().Scan(&was)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return was, err
}
