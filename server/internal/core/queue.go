package core

// SQL fragments over the tasks of before sub-agents (#119), read by the office board and the
// thread views.

// staffOwned holds for a claimed task (alias x) no legacy member of its thread has the name of:
// in such a thread the name means the legacy member, not the project member (shared-members.md §8).
const staffOwned = `NOT EXISTS (SELECT 1 FROM at_employees l WHERE l.thread_id = x.thread_id AND l.name = x.claimed_by)`

// submittedSQL lists the statuses of a task handed in (Submitted): what unlocked the dependents
// that waited for submitted (DepWaitSubmitted); done alone unlocked the others.
const submittedSQL = `('review','decision','merging','done')`

// DepOpen holds for a dependency (alias d, NULL when missing) that does not yet unlock its task
// (alias t): not done, and not handed in either when the task waits for submitted (dep_wait).
const DepOpen = `d.status IS DISTINCT FROM 'done' AND NOT (t.dep_wait = 'submitted' AND d.status IN ` + submittedSQL + `)`

// TaskReady holds for a pending task (alias t) whose dependencies were met (ready_at).
const TaskReady = `t.ready_at IS NOT NULL`

// ClaimingThread holds for a thread (alias th) whose pending tasks members claimed.
const ClaimingThread = `th.status IN ('running','waiting','review')`

// NamedActive holds for a task (alias t, thread alias th) that names an active member of the
// project (a member of another thread's legacy team, a retired one, or a project member hidden in
// the thread by a legacy member of the same name does not count).
const NamedActive = `EXISTS (SELECT 1 FROM at_employees n WHERE n.project_id = th.project_id AND n.name = t.assignee AND n.active
	AND n.tier = 'member' AND (n.thread_id = t.thread_id OR (n.thread_id IS NULL AND NOT EXISTS (SELECT 1 FROM at_employees l
		WHERE l.project_id = th.project_id AND l.thread_id = t.thread_id AND l.name = n.name))))`
