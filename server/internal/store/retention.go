package store

import (
	"context"
	"time"
)

// ActivityRetention is how long the feed and the observer's past work are kept.
const ActivityRetention = 90 * 24 * time.Hour

// activityPrunes delete what is older than $1: feed entries, findings that went away by themselves
// (the handed over and ignored ones keep a problem from being raised again), checks but each
// project's latest completed one, and the observer's ended runs.
var activityPrunes = []string{
	`DELETE FROM at_feed WHERE created_at < $1`,
	`DELETE FROM at_observer_findings WHERE status = 'resolved' AND updated_at < $1`,
	`DELETE FROM at_observer_checks c WHERE c.created_at < $1 AND c.status <> 'running' AND c.id IS DISTINCT FROM (SELECT l.id
		FROM at_observer_checks l WHERE l.project_id = c.project_id AND l.status = 'completed' ORDER BY l.created_at DESC, l.id DESC LIMIT 1)`,
	`DELETE FROM at_agent_runs WHERE parent_kind = 'observer' AND finished_at < $1`,
}

// PruneActivity runs the activityPrunes and returns how many rows went.
func (s *Store) PruneActivity(ctx context.Context, now time.Time) (int64, error) {
	var n int64
	for _, q := range activityPrunes {
		res, err := Exec(ctx, s.db, q, now.Add(-ActivityRetention))
		if err != nil {
			return n, err
		}
		n += res.RowsAffected()
	}
	return n, nil
}
