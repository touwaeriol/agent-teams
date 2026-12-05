package core

import (
	"context"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The project task queue (shared-members.md §4): pending tasks of a project's going threads
// whose dependencies are met (depsMet), claimed by idle members of the role. Readiness is kept by
// events (ready_at, stamped when the last dependency is met) so a scheduling pass never walks the
// dependencies itself.

// liveThreads are a project's threads that are not over ($1 = project id): a claimed or running
// task there keeps its member busy (a paused thread's member waits for it to resume).
const liveThreads = `SELECT id FROM at_threads WHERE project_id = $1 AND status NOT IN ('done','failed','archived')`

// staffOwned holds for a claimed task (alias x) no legacy member of its thread has the name of:
// in such a thread the name means the legacy member, not the project member (shared-members.md §8).
const staffOwned = `NOT EXISTS (SELECT 1 FROM at_employees l WHERE l.thread_id = x.thread_id AND l.name = x.claimed_by)`

// busyTask holds for a claimed or running task (alias x) in a thread that is not over.
const busyTask = `x.status IN ('claimed','running') AND x.thread_id IN (` + liveThreads + `)`

// staffTask selects the claimed / running tasks (alias x) of project member $2 in project $1.
const staffTask = `x.claimed_by = $2 AND ` + busyTask + ` AND ` + staffOwned

// CurrentTaskOf is the employee's claimed or running task: for a project member anywhere in the
// project, for a lead or legacy member in its own thread (ErrNotFound when it has none, and
// always for a sub-agent run).
func CurrentTaskOf(ctx context.Context, q DB, e Employee) (Task, error) {
	if e.IsRun() {
		return Task{}, ErrNotFound
	}
	if e.ThreadID != nil {
		return CurrentTask(ctx, q, *e.ThreadID, e.Name)
	}
	if !e.ProjectMember() {
		return Task{}, ErrNotFound
	}
	return rawOne[Task](ctx, q, `SELECT x.* FROM at_tasks x WHERE `+staffTask+` ORDER BY x.claimed_at DESC LIMIT 1`,
		e.ProjectID, e.Name)
}

// BindTask loads into e.Bound the agent and model its current task binds (#93); a member without a
// claimed or running task is unbound.
func BindTask(ctx context.Context, q DB, e Employee) (Employee, error) {
	if e.IsRun() {
		return e, nil // a run is bound by its spawn (Subject), it holds no task
	}
	e.Bound = TaskBinding{}
	if e.Tier != "member" {
		return e, nil
	}
	task, err := CurrentTaskOf(ctx, q, e)
	if err == nil {
		e.Bound = task.Binding()
	}
	if err == ErrNotFound {
		err = nil
	}
	return e, err
}

// WorkThreadOf is the thread an employee works in now: a lead's or legacy member's own thread;
// for a project member the thread of its current task, else its current thread while that thread
// has not ended or been archived (nil: none).
func WorkThreadOf(ctx context.Context, q DB, e Employee) (*string, error) {
	if !e.ProjectMember() {
		return e.WorkThreadID(), nil
	}
	task, err := CurrentTaskOf(ctx, q, e)
	if err == nil {
		return &task.ConversationID, nil
	}
	if err != ErrNotFound {
		return nil, err
	}
	if e.CurrentThreadID == nil {
		return nil, nil
	}
	th, err := ThreadByID(ctx, q, *e.CurrentThreadID)
	if err != nil {
		if err == ErrNotFound {
			return nil, nil
		}
		return nil, err
	}
	if ThreadEnded(th.Status) {
		return nil, nil
	}
	return e.CurrentThreadID, nil
}

// BusyMembers names the project members holding a claimed or running task in the project (a
// task in a thread whose legacy member has that name is the legacy member's).
func BusyMembers(ctx context.Context, q DB, projectID string) (map[string]bool, error) {
	var names []string
	err := store.Raw(ctx, q, `SELECT DISTINCT x.claimed_by FROM at_tasks x WHERE `+busyTask+` AND `+staffOwned, projectID).
		Scan(&names).Error
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = true
	}
	return out, err
}

// IdleMember is a member free to claim a task, with where it works now.
type IdleMember struct {
	Employee
	// Thread is its current thread, else the thread of its live session ("" when neither).
	Thread string
	// TurnThread is the thread of its live session while a turn runs there ("" when none): it
	// takes no task of another thread until that turn ends (shared-members.md §4.1).
	TurnThread string
}

// heldTask holds for a claimed or running task (alias x) of employee e: a legacy member's in its
// own thread, a project member's in any going thread of the project.
const heldTask = `x.claimed_by = e.name AND ` + busyTask + ` AND (x.thread_id = e.thread_id OR (e.thread_id IS NULL AND ` + staffOwned + `))`

// QueuedTask is a claimable task with what scoring it needs (shared-members.md §4.1). Task
// holds the scheduling columns only (queuedCols): the claim loads the chosen row whole.
type QueuedTask struct {
	Task
	OnlyRoles []string `gorm:"serializer:jsonb"`
	// DepWorkers are the members who did the task's dependencies (one entry per dependency).
	DepWorkers []string `gorm:"serializer:jsonb"`
	// Legacy names the thread's own members: a project member of such a name does not work there.
	Legacy []string `gorm:"serializer:jsonb"`
	// NamedActive: the task names an instance that is an active member (a task named to a
	// member that was retired goes to the role's pool).
	NamedActive bool
	// Ready is ReadyAt (always set on a claimable task).
	Ready time.Time
	// NotBy is, for a platform review / decision gate, the member whose task it checks, when
	// another member of the gate's role could take the gate: active, with a node, of another name,
	// and (a project member) not hidden in the thread by a legacy member of its name, as the
	// scheduler's eligibility rules it ("" otherwise). The author does not check its own work
	// while such a peer exists, until the gate starves (scheduler.StarveAfter); a role of one
	// still reviews its own.
	NotBy string
}

// QueueLimit bounds the claimable tasks of one role a scheduling pass looks at.
const QueueLimit = 200

// submittedSQL lists the statuses of a task handed in (Submitted): what unlocks the dependents
// that wait for submitted (DepWaitSubmitted); done alone unlocks the others.
const submittedSQL = `('review','decision','merging','done')`

// DepOpen holds for a dependency (alias d, NULL when missing) that does not yet unlock its task
// (alias t): not done, and not handed in either when the task waits for submitted (dep_wait).
const DepOpen = `d.status IS DISTINCT FROM 'done' AND NOT (t.dep_wait = 'submitted' AND d.status IN ` + submittedSQL + `)`

// depsMet holds for a task (alias t) whose dependencies all reached what it waits for (DepOpen).
const depsMet = `NOT EXISTS (SELECT 1 FROM jsonb_array_elements_text(t.depends_on) dep(id)
	LEFT JOIN at_tasks d ON d.conversation_id = t.conversation_id AND d.id = dep.id WHERE ` + DepOpen + `)`

// TaskReady holds for a pending task (alias t) whose dependencies are met (depsMet): ready_at is kept
// by events (§4.1), so neither the claim nor the office board walks the dependencies.
const TaskReady = `t.ready_at IS NOT NULL`

// ClaimingThread holds for a thread (alias th) whose pending tasks members claim now.
const ClaimingThread = `th.status IN ('running','waiting','review')`

// NamedActive holds for a task (alias t, thread alias th) that names an active member of the
// project (a member of another thread's legacy team, a retired one, or a project member hidden in
// the thread by a legacy member of the same name does not count).
const NamedActive = `EXISTS (SELECT 1 FROM at_employees n WHERE n.project_id = th.project_id AND n.name = t.assignee AND n.active
	AND n.tier = 'member' AND (n.thread_id = t.thread_id OR (n.thread_id IS NULL AND NOT EXISTS (SELECT 1 FROM at_employees l
		WHERE l.project_id = th.project_id AND l.thread_id = t.thread_id AND l.name = n.name))))`

// BoundSQL holds for a task (alias t) that binds an agent or a model (TaskBinding.Set).
const BoundSQL = `(t.agent <> '' OR t.model <> '')`

// queuedCols are the task columns a scheduling pass reads (alias t).
const queuedCols = `t.conversation_id, t.id, t.thread_id, t.assignee, t.role, t.kind, t.status, t.depends_on, t.priority,
	t.created_by, t.created_at, t.reserved_for, t.reserved_until, t.ready_at, t.downstream, t.agent, t.model`

// MarkReady stamps ready_at on the pending tasks of a thread that waited on task id and now
// have their dependencies met (id was just handed in or done): only its direct dependents are
// looked at. It runs inside the transaction that moved id and never waits: a dependent another
// transaction holds is skipped, and a dependency moved by a transaction not committed yet looks
// open; Store.SettleTasks after the commit stamps both.
func MarkReady(ctx context.Context, tx *Tx, conversationID, id string) error {
	return restamp(ctx, tx, conversationID, id, `t.ready_at IS NULL AND `+depsMet, `now()`)
}

// UnmarkReady clears ready_at on the pending soft dependents of task id that no longer have their
// dependencies met (id was sent back from submitted: rework, a released merge, a failure), so
// nobody claims them on a commit that may still change; MarkReady stamps them again when id is
// handed in anew. Like MarkReady it never waits, and Store.SettleTasks clears what it skipped.
func UnmarkReady(ctx context.Context, tx *Tx, conversationID, id string) error {
	return restamp(ctx, tx, conversationID, id, `t.ready_at IS NOT NULL AND NOT `+depsMet, `NULL`)
}

// restamp sets ready_at to value on the pending direct dependents of id matching cond, skipping
// rows other transactions hold.
func restamp(ctx context.Context, tx *Tx, conversationID, id, cond, value string) error {
	_, err := store.Exec(ctx, tx, `WITH c AS (SELECT t.id FROM at_tasks t WHERE t.conversation_id = $1 AND t.status = 'pending'
			AND jsonb_exists(t.depends_on, $2) AND `+cond+` FOR UPDATE SKIP LOCKED)
		UPDATE at_tasks t SET ready_at = `+value+` FROM c WHERE t.conversation_id = $1 AND t.id = c.id`, conversationID, id)
	return err
}

// SettleTasks brings the event-kept columns of a thread conversation up to date with everything
// committed (shared-members.md §4.1). It runs after the commit of every transaction that
// inserted, requeued or finished a task there (Tx.settleAfter), in its own short transaction
// whose statements see what concurrent transactions committed meanwhile: of two last
// dependencies done at once, the later commit's settling finds both done. The settlings of one
// thread take turns (a transaction-scoped advisory lock no other transaction takes), so a later
// one never works from an older snapshot than an earlier one. ready_at: the pending tasks whose
// dependencies are met get it and those whose are not lose it (wrongReady), locked in id order (it
// waits for a row another transaction holds, holding only rows of such tasks itself).
// downstream: RecountDownstream.
func (s *Store) SettleTasks(ctx context.Context, conversationID string) error {
	return s.InTx(ctx, func(tx *Tx) error {
		if _, err := store.Exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "settle:"+conversationID); err != nil {
			return err
		}
		_, err := store.Exec(ctx, tx, `WITH c AS (SELECT t.id FROM at_tasks t
				WHERE t.conversation_id = $1 AND t.status = 'pending' AND `+wrongReady+`
				ORDER BY substring(t.id from 2)::int FOR UPDATE)
			UPDATE at_tasks t SET ready_at = CASE WHEN `+depsMet+` THEN now() END FROM c WHERE t.conversation_id = $1 AND t.id = c.id`, conversationID)
		if err != nil {
			return err
		}
		return RecountDownstream(ctx, tx, []string{conversationID})
	})
}

// RecountDownstream recomputes the critical-path count of every task of the given thread
// conversations: the distinct tasks not done, failed or cancelled that depend on it, directly or
// through others (walked up from the unfinished tasks, so a thread's finished history costs
// little). Only the rows whose count changed are written, and a row another transaction holds
// is skipped (it is a tie-break: the next settling or the scheduler sweep fixes it), so it never
// waits.
func RecountDownstream(ctx context.Context, q DB, conversationIDs []string) error {
	_, err := store.Exec(ctx, q, `WITH RECURSIVE up(conversation_id, anc, id) AS (
			SELECT t.conversation_id, dep.id, t.id FROM at_tasks t, jsonb_array_elements_text(t.depends_on) dep(id)
			WHERE t.conversation_id = ANY($1::text[]) AND t.status NOT IN ('done','failed','cancelled')
			UNION
			SELECT u.conversation_id, dep.id, u.id FROM up u
				JOIN at_tasks t ON t.conversation_id = u.conversation_id AND t.id = u.anc, jsonb_array_elements_text(t.depends_on) dep(id)),
		counts AS (SELECT conversation_id, anc, count(*) AS n FROM up GROUP BY conversation_id, anc),
		want AS (SELECT a.conversation_id, a.id, COALESCE(c.n, 0) AS n FROM at_tasks a
			LEFT JOIN counts c ON c.conversation_id = a.conversation_id AND c.anc = a.id
			WHERE a.conversation_id = ANY($1::text[]) AND a.downstream <> COALESCE(c.n, 0)),
		locked AS (SELECT a.conversation_id, a.id, w.n FROM at_tasks a JOIN want w ON a.conversation_id = w.conversation_id AND a.id = w.id
			FOR UPDATE OF a SKIP LOCKED)
		UPDATE at_tasks a SET downstream = l.n FROM locked l WHERE a.conversation_id = l.conversation_id AND a.id = l.id`,
		store.TextArray(conversationIDs))
	return err
}

// wrongReady holds for a pending task (alias t) whose ready_at disagrees with its dependencies.
const wrongReady = `(t.ready_at IS NULL) = (` + depsMet + `)`

// projectsWithWork selects the projects that have claimable tasks (pending and ready) in running
// or waiting threads.
const projectsWithWork = `SELECT DISTINCT th.project_id FROM at_tasks t JOIN at_threads th ON th.id = t.thread_id
	WHERE t.status = 'pending' AND ` + TaskReady + ` AND ` + ClaimingThread
