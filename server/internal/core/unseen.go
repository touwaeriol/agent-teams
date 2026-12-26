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

// Marks of the notes in a thread's chat about the user's changes of the goal, until the lead has them
// (unseenNotes): the goal before, and once a delivery carries them the goal it states.
const (
	GoalUnseenMeta = "goal_unseen"
	GoalWasMeta    = "goal_was"
	goalToldMeta   = "goal_told"
)

// GoalWas is the goal the lead goes by, to be told that it is now another: what the last delivery on
// its way states, else the goal before the first change no delivery carried, else was (no change
// waits). "" = nothing to tell. A delivery that states now but has not arrived is repeated as it was.
func GoalWas(ctx context.Context, tx *Tx, threadID, now, was string) (string, error) {
	var n struct {
		Carried   bool
		Was, Told string
	}
	err := tx.Gorm(ctx).Raw(`SELECT meta->>'`+GoalUnseenMeta+`' <> '' AS carried, meta->>'`+GoalWasMeta+`' AS was,
		COALESCE(meta->>'`+goalToldMeta+`', '') AS told FROM at_messages WHERE `+unseenNotes(GoalUnseenMeta)+`
		ORDER BY carried DESC, id LIMIT 1`, threadID).Row().Scan(&n.Carried, &n.Was, &n.Told)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return "", err
	case n.Carried && n.Told != now:
		was = n.Told
	default:
		was = n.Was
	}
	if was == now {
		return "", nil
	}
	return was, nil
}

// CarryGoal makes the delivery msgID the one that tells the thread's lead that the goal is now, not was.
func CarryGoal(ctx context.Context, tx *Tx, threadID, msgID, now, was string) error {
	return tx.Gorm(ctx).Exec(`UPDATE at_messages SET meta = meta || jsonb_build_object('`+GoalUnseenMeta+`', ?::text,
		'`+goalToldMeta+`', ?::text, '`+GoalWasMeta+`', ?::text) WHERE `+unseenNotes(GoalUnseenMeta), msgID, now, was, threadID).Error
}
