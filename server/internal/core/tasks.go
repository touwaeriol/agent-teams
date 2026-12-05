package core

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// ErrTaskDone refuses moving a done task to another status: done is final.
var ErrTaskDone = msg.Err("任务已完成，done 是终态，不能再改状态")

func tasks(ctx context.Context, q DB) *gorm.DB { return q.Gorm(ctx).Model(&Task{}) }

// TaskByID loads a task of a thread conversation.
func TaskByID(ctx context.Context, q DB, conversationID, id string) (Task, error) {
	return take[Task](tasks(ctx, q).Where("conversation_id = ? AND id = ?", conversationID, id))
}

// SetTaskProgress keeps the latest report_progress of the employee's current task (if any) and
// resets its turn-end nudges.
func SetTaskProgress(ctx context.Context, tx *Tx, e Employee, text string) error {
	task, err := CurrentTaskOf(ctx, tx, e)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if r := []rune(text); len(r) > 2000 {
		text = string(r[:2000])
	}
	return taskRow(ctx, tx, task).Updates(map[string]any{"progress": text, "nudges": 0}).Error
}

// TaskFilter narrows ThreadTasks.
type TaskFilter struct {
	Status []string
	MainID string
}

// ThreadTasks lists a thread's tasks in id order.
func ThreadTasks(ctx context.Context, q DB, threadID string, f TaskFilter) ([]Task, error) {
	g := tasks(ctx, q).Where("thread_id = ?", threadID)
	if len(f.Status) > 0 {
		g = g.Where("status IN ?", f.Status)
	}
	if f.MainID != "" {
		g = g.Where("main_task_id = ?", f.MainID)
	}
	return find[Task](g.Order("substring(id from 2)::int"))
}

// CurrentTask is the claimed/running task of an employee in an active (non-ended, non-archived) thread.
func CurrentTask(ctx context.Context, q DB, threadID, employee string) (Task, error) {
	return take[Task](tasks(ctx, q).Where(`thread_id = ? AND claimed_by = ? AND status IN ('claimed','running')
		AND EXISTS (SELECT 1 FROM at_threads th WHERE th.id = at_tasks.thread_id AND th.status NOT IN ('done','failed','archived'))`,
		threadID, employee).Order("claimed_at DESC"))
}

// CancelOpenTasks cancels every unfinished task of an ended or archived thread through
// SetTaskStatus (residual fields cleared, schedules ended) and returns the cancelled rows, with
// claimed_by kept for cleanup and history.
func CancelOpenTasks(ctx context.Context, tx *Tx, threadID string) ([]Task, error) {
	open, err := find[Task](tasks(ctx, tx).Where("thread_id = ? AND status NOT IN ('done','failed','cancelled')", threadID).
		Order("substring(id from 2)::int"))
	if err != nil {
		return nil, err
	}
	out := make([]Task, 0, len(open))
	for _, t := range open {
		t, err := SetTaskStatus(ctx, tx, t, "cancelled")
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

// NewTask is what InsertTask stores (a new task is always pending).
type NewTask struct {
	Thread      Thread
	MainTaskID  *string
	Assignee    string
	Role        string
	ClaimedBy   string
	Kind        string
	Instruction string
	DependsOn   []string
	// DepWait as in Task ("" = DepWaitDone: the platform's own tasks wait for merges).
	DepWait   string
	Parent    string
	Priority  int
	CreatedBy string
	// Attachments go with the task's brief (at_tasks.attachments).
	Attachments []AttachmentRef
	// Bind is the agent and model the task binds (#93).
	Bind TaskBinding
}

// lockStatus locks a task row and returns its current status; moving a done task to another
// status is refused (ErrTaskDone): done is final, which keeps a ready task's dependencies done.
func lockStatus(ctx context.Context, tx *Tx, t Task, to string) (string, error) {
	var status string
	err := store.QueryRow(ctx, tx, `SELECT status FROM at_tasks WHERE conversation_id = $1 AND id = $2 FOR UPDATE`,
		t.ConversationID, t.ID).Scan(&status)
	if err != nil {
		return status, MapErr(err)
	}
	if status == "done" && to != "done" {
		return status, fmt.Errorf("%w：%s → %s", ErrTaskDone, t.ID, to)
	}
	return status, nil
}

// statusMoved keeps what depends on a task's status (shared-members.md §4.1). A task handed in
// (Submitted) or done stamps ready_at on those of its direct dependents whose dependencies it
// completed (MarkReady filters by their dep_wait); one sent back from submitted clears it on
// the unclaimed soft ones (UnmarkReady); a task that entered or left a final state changes the
// downstream counts of its ancestors. They run without waiting for other task rows inside the
// status transaction (skipping rows another transaction holds), so a status change never waits
// on a related task's lock: the settling after the commit (settleAfter) fixes what was skipped or
// not visible yet and recounts downstream.
func statusMoved(ctx context.Context, tx *Tx, t Task, from, to string) error {
	if finalStatus(from) != finalStatus(to) || Submitted(from) != Submitted(to) {
		tx.settleAfter(t.ConversationID)
	}
	switch {
	case to == "done" && from != "done", Submitted(to) && !Submitted(from):
		return MarkReady(ctx, tx, t.ConversationID, t.ID)
	case Submitted(from) && !Submitted(to):
		return UnmarkReady(ctx, tx, t.ConversationID, t.ID)
	}
	return nil
}

func nonNilStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// taskRow selects one task for a write.
func taskRow(ctx context.Context, tx *Tx, t Task) *gorm.DB {
	return tx.Gorm(ctx).Table("at_tasks").Where("conversation_id = ? AND id = ?", t.ConversationID, t.ID)
}

// SetTaskStatus updates status and stamps finished_at for final states; dependents' readiness
// and the downstream counts follow (statusMoved). A done task is final (ErrTaskDone).
func SetTaskStatus(ctx context.Context, tx *Tx, t Task, status string) (Task, error) {
	old, err := lockStatus(ctx, tx, t, status)
	if err != nil {
		return t, err
	}
	set := map[string]any{"status": status, "updated_at": gorm.Expr("now()"), "finished_at": gorm.Expr("NULL")}
	if status != "running" && !(status == "blocked" && old == "running") {
		set["nudges"] = 0
	}
	if finalStatus(status) {
		set["finished_at"] = gorm.Expr("now()")
		set["handoff_asked"] = false
		set["sync_pending"] = 0
		set["sync_round"] = ""
		set["compact_id"] = ""
		set["wait_since"] = nil
		set["reserved_for"] = ""
		set["reserved_until"] = nil
	}
	err = taskRow(ctx, tx, t).Updates(set).Error
	if err != nil {
		return t, err
	}
	if err := statusMoved(ctx, tx, t, old, status); err != nil {
		return t, err
	}
	if finalStatus(status) {
		if err := EndTaskSchedules(ctx, tx, t); err != nil {
			return t, err
		}
	}
	return TaskByID(ctx, tx, t.ConversationID, t.ID)
}

// UpdateTask applies column changes to a task. A status change goes through SetTaskStatus or
// RequeueTask (they keep readiness and downstream counts); claiming (pending → claimed) is the
// one status write here, and it changes neither.
func UpdateTask(ctx context.Context, tx *Tx, t Task, set map[string]any) (Task, error) {
	if err := taskRow(ctx, tx, t).Updates(stamped(set)).Error; err != nil {
		return t, err
	}
	return TaskByID(ctx, tx, t.ConversationID, t.ID)
}

// EmitTask emits a task event with the thread's counts after the change (tasks_open / tasks_done
// move with it), so lists that only hold ThreadViews stay current without a thread event.
func (tx *Tx) EmitTask(ctx context.Context, t Task) error {
	th, err := ThreadByID(ctx, tx, t.ConversationID)
	if err != nil {
		return err
	}
	counts, err := ThreadCountsOf(ctx, tx, th)
	if err != nil {
		return err
	}
	_, err = tx.Emit(ctx, th.ProjectID, &th.ID, EvTask, "", map[string]any{"thread_no": th.No, "task": TaskViewOf(t, th.No), "counts": counts})
	return err
}

// OpenGateSQL holds for a task row (unqualified columns) that is an open platform review or
// decision gate (on the task its parent names).
const OpenGateSQL = `kind IN ('review','decision') AND created_by = 'platform' AND status NOT IN ('done','failed','cancelled')`

// DepMet reports whether a dependency in status unlocks the task (as depsMet): done, or handed in
// when the task waits for submitted.
func (t Task) DepMet(status string) bool {
	return status == "done" || t.DepWait == DepWaitSubmitted && Submitted(status)
}

// MainTasks lists a thread's plan.
func MainTasks(ctx context.Context, q DB, threadID string) ([]MainTask, error) {
	return find[MainTask](q.Gorm(ctx).Where("thread_id = ?", threadID).Order("pos"))
}

// PlanStep is one step of update_plan.
type PlanStep struct {
	Title  string
	Status string
}

// ReplacePlan stores the lead's plan, keeping ids of steps whose title is unchanged.
func ReplacePlan(ctx context.Context, tx *Tx, threadID string, steps []PlanStep) error {
	old, err := MainTasks(ctx, tx, threadID)
	if err != nil {
		return err
	}
	byTitle := map[string]MainTask{}
	for _, m := range old {
		byTitle[m.Title] = m
	}
	keep := []string{}
	for i, st := range steps {
		id, err := upsertStep(ctx, tx, threadID, i, st, byTitle)
		if err != nil {
			return err
		}
		keep = append(keep, id)
	}
	return tx.Gorm(ctx).Where("thread_id = ? AND NOT (id = ANY(?))", threadID, store.TextArray(keep)).
		Delete(&MainTask{}).Error
}

func upsertStep(ctx context.Context, tx *Tx, threadID string, pos int, st PlanStep, byTitle map[string]MainTask) (string, error) {
	status := st.Status
	if status == "" {
		status = "todo"
	}
	if m, ok := byTitle[st.Title]; ok {
		_, err := store.Exec(ctx, tx, `UPDATE at_main_tasks SET pos = $2, status = $3, auto_done = auto_done AND $3 = 'done',
			updated_at = now() WHERE id = $1`, m.ID, pos, status)
		return m.ID, err
	}
	id := NewID("mt")
	err := tx.Gorm(ctx).Table("at_main_tasks").Create(map[string]any{"id": id, "thread_id": threadID, "pos": pos,
		"title": st.Title, "status": status}).Error
	return id, err
}

// SetMainTaskStatus changes a step's status (manual or automatic).
func SetMainTaskStatus(ctx context.Context, tx *Tx, threadID, id, status string, auto bool) error {
	return Changed(tx.Gorm(ctx).Table("at_main_tasks").Where("thread_id = ? AND id = ?", threadID, id).
		Updates(map[string]any{"status": status, "auto_done": auto && status == "done", "updated_at": gorm.Expr("now()")}))
}
