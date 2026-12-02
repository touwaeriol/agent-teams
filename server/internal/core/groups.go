package core

import (
	"context"
	"slices"
)

// Independent execution groups (#93 §3, §4.4): the facts the claim rules and enqueue_merge look at,
// read for the live threads of a project that use groups (other threads pay nothing).

// GroupWork reports a group task that produces a candidate (not a review, a decision or a meeting).
func GroupWork(t Task) bool {
	return t.Group != "" && !slices.Contains([]string{"review", "decision", "meeting"}, t.Kind)
}

// GroupHold is what keeps a member's branch in a thread from taking writable work there.
type GroupHold struct {
	Busy   string   // a task of its pushed but not finished, or reserved for it, or in the merge queue ("" none)
	Groups []string // the groups of its candidates not absorbed yet
}

// GroupFacts are the group facts of a project's live threads that use groups.
type GroupFacts struct {
	Takers map[string][]string             // GroupKey(conversation, group) → members that took a task of it
	Holds  map[string]map[string]GroupHold // conversation → member → hold
	Panels map[string][]string             // GroupKey(conversation, branch) → the groups the panel branch absorbs
}

// GroupKey keys a group or panel branch of a conversation.
func GroupKey(conversationID, name string) string { return conversationID + "\x00" + name }

// groupThreads are the live threads of project $1 (only thread $2 unless it is ”) that have a group task.
const groupThreads = `SELECT th.id FROM at_threads th WHERE th.project_id = $1 AND ($2 = '' OR th.id = $2)
	AND th.status NOT IN ('done','failed','archived')
	AND EXISTS (SELECT 1 FROM at_tasks g WHERE g.conversation_id = th.id AND g.task_group <> '')`

// unabsorbed holds for a group task (alias x) that is a candidate not absorbed yet (§4.4): a panel
// branch that is not merged absorbs its group; with no panel branch yet, it has commits (it pushed
// some, or it may still push: not finished).
const unabsorbed = `x.task_group <> '' AND x.kind NOT IN ('review','decision','meeting') AND x.claimed_by <> ''
	AND (EXISTS (SELECT 1 FROM at_panels p WHERE p.conversation_id = x.conversation_id AND p.state <> 'merged'
			AND jsonb_exists(p.groups, x.task_group))
		OR (NOT EXISTS (SELECT 1 FROM at_panels p WHERE p.conversation_id = x.conversation_id AND jsonb_exists(p.groups, x.task_group))
			AND (x.pushed <> '{}'::jsonb OR x.status NOT IN ('done','failed','cancelled'))))`

// LoadGroupFacts reads the group facts of project projectID ("" thread: every live thread using groups).
func LoadGroupFacts(ctx context.Context, q DB, projectID, threadID string) (GroupFacts, error) {
	f := GroupFacts{Takers: map[string][]string{}, Holds: map[string]map[string]GroupHold{}, Panels: map[string][]string{}}
	type row struct {
		ConversationID, Name, Member string
		Groups                       []string `gorm:"serializer:jsonb"`
	}
	takers, err := rawAll[row](ctx, q, `SELECT DISTINCT t.conversation_id, t.task_group AS name, t.claimed_by AS member
		FROM at_tasks t WHERE t.conversation_id IN (`+groupThreads+`) AND t.task_group <> '' AND t.claimed_by <> ''`, projectID, threadID)
	if err != nil {
		return f, err
	}
	for _, r := range takers {
		k := GroupKey(r.ConversationID, r.Name)
		f.Takers[k] = append(f.Takers[k], r.Member)
	}
	holds, err := rawAll[row](ctx, q, `SELECT DISTINCT x.conversation_id, x.claimed_by AS member, x.task_group AS name
		FROM at_tasks x WHERE x.conversation_id IN (`+groupThreads+`) AND `+unabsorbed, projectID, threadID)
	if err != nil {
		return f, err
	}
	for _, r := range holds {
		f.hold(r.ConversationID, r.Member, r.Name)
	}
	if err := f.busy(ctx, q, projectID, threadID); err != nil {
		return f, err
	}
	panels, err := rawAll[row](ctx, q, `SELECT p.conversation_id, p.branch AS name, p.groups FROM at_panels p
		WHERE p.conversation_id IN (`+groupThreads+`)`, projectID, threadID)
	for _, r := range panels {
		f.Panels[GroupKey(r.ConversationID, r.Name)] = r.Groups
	}
	return f, err
}

// hold records an unabsorbed candidate group of a member (group "" adds nothing: a busy row).
func (f GroupFacts) hold(conv, member, group string) {
	if f.Holds[conv] == nil {
		f.Holds[conv] = map[string]GroupHold{}
	}
	h := f.Holds[conv][member]
	if group != "" && !slices.Contains(h.Groups, group) {
		h.Groups = append(h.Groups, group)
	}
	f.Holds[conv][member] = h
}

// busy records the first task that keeps each member's branch busy (§4.4 rule 1).
func (f GroupFacts) busy(ctx context.Context, q DB, projectID, threadID string) error {
	type row struct{ ConversationID, Member, Task string }
	rows, err := rawAll[row](ctx, q, `SELECT x.conversation_id, CASE WHEN x.status = 'pending' THEN x.reserved_for ELSE x.claimed_by END AS member, x.id AS task
		FROM at_tasks x WHERE x.conversation_id IN (`+groupThreads+`)
			AND ((x.claimed_by <> '' AND x.status IN ('review','decision','merging','blocked')) OR (x.status = 'pending' AND x.reserved_for <> ''))
		UNION ALL SELECT m.thread_id, m.employee, COALESCE(m.task_id, '') FROM at_merge_queue m
		WHERE m.thread_id IN (`+groupThreads+`) AND m.status IN ('queued','merging','ci_running')
		ORDER BY 3`, projectID, threadID)
	for _, r := range rows {
		f.hold(r.ConversationID, r.Member, "")
		if h := f.Holds[r.ConversationID][r.Member]; h.Busy == "" {
			h.Busy = orMerge(r.Task)
			f.Holds[r.ConversationID][r.Member] = h
		}
	}
	return err
}

func orMerge(task string) string {
	if task == "" {
		return "（合并队列条目）"
	}
	return task
}

// SharedGroup is a group both members took a task of in the conversation while it still has an
// unfinished task ("" when none): its members do not talk to each other (#93 §3.1).
func SharedGroup(ctx context.Context, q DB, conversationID, a, b string) (string, error) {
	type row struct{ Name string }
	rows, err := rawAll[row](ctx, q, `SELECT x.task_group AS name FROM at_tasks x
		WHERE x.conversation_id = $1 AND x.task_group <> '' AND x.claimed_by = $2
		AND EXISTS (SELECT 1 FROM at_tasks y WHERE y.conversation_id = $1 AND y.task_group = x.task_group AND y.claimed_by = $3)
		AND EXISTS (SELECT 1 FROM at_tasks z WHERE z.conversation_id = $1 AND z.task_group = x.task_group
			AND z.status NOT IN ('done','failed','cancelled'))
		LIMIT 1`, conversationID, a, b)
	if err != nil || len(rows) == 0 {
		return "", err
	}
	return rows[0].Name, nil
}
