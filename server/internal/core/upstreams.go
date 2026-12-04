package core

import "context"

// BranchUpstream is an unfinished task with commits that a member's branch in a thread carries
// (soft dependencies merged into it before they were merged themselves); Via are the tasks that
// list it in depends_on.
type BranchUpstream struct {
	Task
	Depth int
	Via   []string `gorm:"serializer:jsonb"`
}

// BranchUpstreams lists the upstreams the branch of member carries in a thread conversation, read
// from the dependency records: the soft dependencies (dep_wait submitted) of the member's tasks
// there (claimed, reserved for rework, and task itself), and theirs in turn, since the pre-task
// sync merges exactly those into the branch while they are not done. Only those not done and with
// pushed commits count; panel tasks (target_branch) work on other branches and are left out.
// The deepest come first: merged in this order, each one's own upstreams precede it.
func BranchUpstreams(ctx context.Context, q DB, conversationID, member, taskID string) ([]BranchUpstream, error) {
	var out []BranchUpstream
	err := q.Gorm(ctx).Raw(`WITH RECURSIVE walk(id, via, depth) AS (
			SELECT dep.id, t.id, 1 FROM at_tasks t, jsonb_array_elements_text(t.depends_on) dep(id)
			WHERE t.conversation_id = $1 AND t.target_branch = '' AND t.dep_wait = 'submitted'
				AND (t.claimed_by = $2 OR t.reserved_for = $2 OR t.id = $3)
			UNION
			SELECT dep.id, u.id, w.depth + 1 FROM walk w
				JOIN at_tasks u ON u.conversation_id = $1 AND u.id = w.id AND u.dep_wait = 'submitted',
				jsonb_array_elements_text(u.depends_on) dep(id)
			WHERE w.depth < 32),
		up AS (SELECT id, max(depth) AS depth, jsonb_agg(DISTINCT via) AS via FROM walk GROUP BY id)
		SELECT t.*, up.depth, up.via FROM up JOIN at_tasks t ON t.conversation_id = $1 AND t.id = up.id
		WHERE t.status <> 'done' AND t.id <> $3 AND (t.pushed <> '{}'::jsonb OR t.head_sha <> '')
		ORDER BY up.depth DESC, substring(t.id from 2)::int`, conversationID, member, taskID).Scan(&out).Error
	return out, err
}

// OpenFix is the unfinished fix task the merge loop gave task id after its merge failed (the newest
// one); ok is false when it has none.
func OpenFix(ctx context.Context, q DB, conversationID, id string) (fix Task, ok bool, err error) {
	fixes, err := find[Task](tasks(ctx, q).Where("conversation_id = ? AND parent = ? AND kind = 'fix' AND status NOT IN ('done','failed','cancelled')",
		conversationID, id).Order("created_at DESC").Limit(1))
	if err != nil || len(fixes) == 0 {
		return Task{}, false, err
	}
	return fixes[0], true, nil
}
