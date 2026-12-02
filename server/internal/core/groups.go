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

// GroupRef is a task of a member's: one it took (or is named for) in a group, or one that keeps
// its branch busy. Branch is the task's target_branch.
type GroupRef struct{ Member, Task, Branch string }

// GroupHold is what keeps a member's branch in a thread from taking writable work there.
type GroupHold struct {
	Busy   []GroupRef // tasks of its pushed but not finished, reserved for it, or in the merge queue
	Groups []string   // the groups of its candidates not absorbed yet
}

// GroupFacts are the group facts of a project's live threads that use groups.
type GroupFacts struct {
	Takers  map[string][]GroupRef           // GroupKey(conversation, group) → tasks of it taken or named
	Holds   map[string]map[string]GroupHold // conversation → member → hold
	Panels  map[string][]string             // GroupKey(conversation, branch) → the groups the panel branch absorbs
	InPanel map[string]Panel                // GroupKey(conversation, group) → the panel branch absorbing it (the latest; whatever its state)
}

// GroupKey keys a group or panel branch of a conversation.
func GroupKey(conversationID, name string) string { return conversationID + "\x00" + name }

// groupThreads are the live threads of project $1 that have a group task, or thread $2 alone when
// given (read before its first group task is inserted: assign_task's checks).
const groupThreads = `SELECT th.id FROM at_threads th WHERE th.project_id = $1 AND ($2 = '' OR th.id = $2)
	AND th.status NOT IN ('done','failed','archived')
	AND ($2 <> '' OR EXISTS (SELECT 1 FROM at_tasks g WHERE g.conversation_id = th.id AND g.task_group <> ''))`

// unabsorbed holds for a group task (alias x) that is a candidate not absorbed yet (§4.4): a panel
// branch that is not merged absorbs its group; with no panel branch yet, it has commits (it pushed
// some, or it may still push: not finished). Every push of a candidate records pushed (complete,
// autoPush, push_branch, cancel).
const unabsorbed = `x.task_group <> '' AND x.kind NOT IN ('review','decision','meeting') AND x.claimed_by <> ''
	AND (EXISTS (SELECT 1 FROM at_panels p WHERE p.conversation_id = x.conversation_id AND p.state <> 'merged'
			AND jsonb_exists(p.groups, x.task_group))
		OR (NOT EXISTS (SELECT 1 FROM at_panels p WHERE p.conversation_id = x.conversation_id AND jsonb_exists(p.groups, x.task_group))
			AND (x.pushed <> '{}'::jsonb OR x.status NOT IN ('done','failed','cancelled'))))`

// LoadGroupFacts reads the group facts of project projectID ("" thread: every live thread using groups).
func LoadGroupFacts(ctx context.Context, q DB, projectID, threadID string) (GroupFacts, error) {
	f := GroupFacts{Takers: map[string][]GroupRef{}, Holds: map[string]map[string]GroupHold{}, Panels: map[string][]string{},
		InPanel: map[string]Panel{}}
	type row struct {
		ConversationID, Name, Member, Task, State string
		Groups                                    []string `gorm:"serializer:jsonb"`
	}
	takers, err := rawAll[row](ctx, q, `SELECT t.conversation_id, t.task_group AS name, t.id AS task,
			CASE WHEN t.claimed_by <> '' THEN t.claimed_by ELSE t.assignee END AS member
		FROM at_tasks t WHERE t.conversation_id IN (`+groupThreads+`) AND t.task_group <> ''
			AND (t.claimed_by <> '' OR (t.status IN ('pending','blocked') AND t.assignee <> t.role))`, projectID, threadID)
	if err != nil {
		return f, err
	}
	for _, r := range takers {
		k := GroupKey(r.ConversationID, r.Name)
		f.Takers[k] = append(f.Takers[k], GroupRef{Member: r.Member, Task: r.Task})
	}
	holds, err := rawAll[row](ctx, q, `SELECT DISTINCT x.conversation_id, x.claimed_by AS member, x.task_group AS name
		FROM at_tasks x WHERE x.conversation_id IN (`+groupThreads+`) AND `+unabsorbed, projectID, threadID)
	if err != nil {
		return f, err
	}
	for _, r := range holds {
		f.update(r.ConversationID, r.Member, func(h *GroupHold) { h.Groups = append(h.Groups, r.Name) })
	}
	if err := f.busy(ctx, q, projectID, threadID); err != nil {
		return f, err
	}
	panels, err := rawAll[row](ctx, q, `SELECT p.conversation_id, p.branch AS name, p.groups, p.state FROM at_panels p
		WHERE p.conversation_id IN (`+groupThreads+`) ORDER BY p.created_at`, projectID, threadID)
	for _, r := range panels {
		f.Panels[GroupKey(r.ConversationID, r.Name)] = r.Groups
		for _, g := range r.Groups {
			f.InPanel[GroupKey(r.ConversationID, g)] = Panel{ConversationID: r.ConversationID, Branch: r.Name, State: r.State}
		}
	}
	return f, err
}

// update changes the member's hold in the conversation.
func (f GroupFacts) update(conv, member string, change func(*GroupHold)) {
	if f.Holds[conv] == nil {
		f.Holds[conv] = map[string]GroupHold{}
	}
	h := f.Holds[conv][member]
	change(&h)
	f.Holds[conv][member] = h
}

// busy records the tasks that keep each member's branch busy (§4.4 rule 1).
func (f GroupFacts) busy(ctx context.Context, q DB, projectID, threadID string) error {
	type row struct{ ConversationID, Member, Task, Branch string }
	rows, err := rawAll[row](ctx, q, `SELECT x.conversation_id, CASE WHEN x.status = 'pending' THEN x.reserved_for ELSE x.claimed_by END AS member,
			x.id AS task, x.target_branch AS branch
		FROM at_tasks x WHERE x.conversation_id IN (`+groupThreads+`)
			AND ((x.claimed_by <> '' AND x.status IN ('review','decision','merging','blocked')) OR (x.status = 'pending' AND x.reserved_for <> ''))
		UNION ALL SELECT m.thread_id, m.employee, COALESCE(m.task_id, ''), COALESCE(t.target_branch, '') FROM at_merge_queue m
			LEFT JOIN at_tasks t ON t.conversation_id = m.thread_id AND t.id = m.task_id
		WHERE m.thread_id IN (`+groupThreads+`) AND m.status IN ('queued','merging','ci_running')
		ORDER BY 3`, projectID, threadID)
	for _, r := range rows {
		f.update(r.ConversationID, r.Member, func(h *GroupHold) {
			h.Busy = append(h.Busy, GroupRef{Member: r.Member, Task: r.Task, Branch: r.Branch})
		})
	}
	return err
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
