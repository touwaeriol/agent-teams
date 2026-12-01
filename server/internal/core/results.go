package core

import (
	"context"
	"fmt"
	"time"
)

// ResultMeta marks a platform note that tells a thread's lead the result of a task (meta value:
// the task id). The note must reach the lead: one still undelivered after a while is sent again.
const ResultMeta = "task_result"

// liveThread narrows a query on conversation_id to threads that have not ended.
const liveThread = `conversation_id IN (SELECT id FROM at_threads WHERE status NOT IN ('done','failed','archived'))`

// ReviewedUnchanged lists the tasks of live threads that sit in review although their latest
// review or decision gate passed and they pushed no commit: nothing to merge, they should be done.
func ReviewedUnchanged(ctx context.Context, q DB) ([]Task, error) {
	return find[Task](tasks(ctx, q).Where(`status = 'review' AND head_sha = '' AND pushed IN ('{}'::jsonb, 'null'::jsonb) AND ` + liveThread + `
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
		AND COALESCE((meta->>'resends')::int, 0) < $2 AND `+liveThread+`
		ORDER BY id`, fmt.Sprintf("%d seconds", int(olderThan.Seconds())), maxSends)
}
