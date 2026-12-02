package core

import (
	"context"
	"fmt"
	"time"
)

// ResultMeta marks a platform note that tells a thread's lead the result of a task (meta value:
// the task id). The note must reach the lead: one still undelivered after a while is sent again.
const ResultMeta = "task_result"

// workingThreads selects the ids of the threads that work now: running, waiting or in review, in a
// project that is not archived (a paused or queued thread must not get its lead woken).
const workingThreads = `SELECT t.id FROM at_threads t JOIN at_projects p ON p.id = t.project_id
	WHERE NOT p.archived AND t.status IN ('running','waiting','review')`

// inWorkingThread narrows a query on conversation_id to the threads of workingThreads.
const inWorkingThread = `conversation_id IN (` + workingThreads + `)`

// ThreadLive reports whether the thread is one of workingThreads.
func ThreadLive(ctx context.Context, q DB, threadID string) (bool, error) {
	var n int64
	err := q.Gorm(ctx).Raw(`SELECT count(*) FROM (`+workingThreads+` AND t.id = ?) live`, threadID).Scan(&n).Error
	return n > 0, err
}

// ReviewedUnchanged lists the tasks of live threads that sit in review although their latest
// review or decision gate passed and they pushed no commit: nothing to merge, they should be done.
func ReviewedUnchanged(ctx context.Context, q DB) ([]Task, error) {
	return find[Task](tasks(ctx, q).Where(`status = 'review' AND head_sha = '' AND pushed IN ('{}'::jsonb, 'null'::jsonb) AND ` + inWorkingThread + `
		AND (SELECT g.status FROM at_tasks g WHERE g.conversation_id = at_tasks.conversation_id AND g.parent = at_tasks.id
			AND g.created_by = 'platform' AND g.kind IN ('review','decision')
			ORDER BY g.created_at DESC, substring(g.id from 2)::int DESC LIMIT 1) = 'done'`))
}

// LastGate is the latest platform review or decision gate of a task.
func LastGate(ctx context.Context, q DB, conversationID, taskID string) (Task, error) {
	return take[Task](tasks(ctx, q).Where("conversation_id = ? AND parent = ? AND created_by = 'platform' AND kind IN ('review','decision')",
		conversationID, taskID).Order("created_at DESC, substring(id from 2)::int DESC"))
}

// LostResults lists the task result notes of live threads that are still undelivered after
// olderThan (and younger than a day: older ones are history), sent fewer than maxSends times.
func LostResults(ctx context.Context, q DB, olderThan time.Duration, maxSends int) ([]Message, error) {
	return rawAll[Message](ctx, q, `SELECT `+messageCols+` FROM at_messages
		WHERE jsonb_exists(meta, '`+ResultMeta+`') AND delivered_at IS NULL AND jsonb_exists(meta, 'msg_id')
		AND created_at < now() - $1::interval AND created_at > now() - interval '1 day'
		AND COALESCE((meta->>'resends')::int, 0) < $2 AND `+inWorkingThread+`
		ORDER BY id`, fmt.Sprintf("%d seconds", int(olderThan.Seconds())), maxSends)
}

// Watchdog marks on dispatches (meta keys): ResendOfMeta is on a dispatch sent again (value: the
// lost message's id), AlertedMeta on a resend that did not arrive either and was reported.
const (
	ResendOfMeta = "resend_of"
	AlertedMeta  = "dispatch_alerted"
)

// LostDispatches lists the deliveries of live threads still undelivered after olderThan (and
// younger than a day) that the watchdog has to handle: with resends false the originals (task
// result notes have their own repair, LostResults), with resends true its resends not reported yet.
func LostDispatches(ctx context.Context, q DB, olderThan time.Duration, resends bool) ([]Message, error) {
	which := `NOT jsonb_exists(meta, '` + ResultMeta + `') AND NOT jsonb_exists(meta, '` + ResendOfMeta + `')`
	if resends {
		which = `jsonb_exists(meta, '` + ResendOfMeta + `') AND NOT jsonb_exists(meta, '` + AlertedMeta + `')`
	}
	return rawAll[Message](ctx, q, `SELECT `+messageCols+` FROM at_messages
		WHERE delivered_at IS NULL AND jsonb_exists(meta, 'msg_id') AND `+which+`
		AND created_at < now() - $1::interval AND created_at > now() - interval '1 day' AND `+inWorkingThread+`
		ORDER BY id`, fmt.Sprintf("%d seconds", int(olderThan.Seconds())))
}

// MarkAlerted marks a lost resend reported (AlertedMeta); false when it already was.
func MarkAlerted(ctx context.Context, tx *Tx, id int64) (bool, error) {
	res := tx.Gorm(ctx).Exec(`UPDATE at_messages SET meta = meta || jsonb_build_object(?::text, true)
		WHERE id = ? AND NOT jsonb_exists(meta, ?)`, AlertedMeta, id, AlertedMeta)
	return res.RowsAffected > 0, res.Error
}
