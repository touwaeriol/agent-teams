package core

import (
	"context"
	"slices"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// ErrTaskDone refuses moving a done task to another status: done is final.
var ErrTaskDone = msg.Err("旧任务已完成，done 是终态，不能再改状态")

func tasks(ctx context.Context, q DB) *gorm.DB { return q.Gorm(ctx).Model(&Task{}) }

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

// ReplacePlan stores the lead's plan, keeping ids of steps whose title is unchanged, and records a
// single feed entry when one or more steps newly become done.
func ReplacePlan(ctx context.Context, tx *Tx, threadID string, steps []PlanStep) error {
	if _, err := LockThread(ctx, tx, threadID); err != nil {
		return err
	}
	old, err := MainTasks(ctx, tx, threadID)
	if err != nil {
		return err
	}
	byTitle := map[string]MainTask{}
	for _, m := range old {
		byTitle[m.Title] = m
	}
	keep := []string{}
	var newlyDone []string
	doneTotal := 0
	for i, st := range steps {
		if st.Status == "done" {
			doneTotal++
			if m, ok := byTitle[st.Title]; (!ok || m.Status != "done") && !slices.Contains(newlyDone, st.Title) {
				newlyDone = append(newlyDone, st.Title)
			}
		}
		id, err := upsertStep(ctx, tx, threadID, i, st, byTitle)
		if err != nil {
			return err
		}
		keep = append(keep, id)
	}
	if err := tx.Gorm(ctx).Where("thread_id = ? AND NOT (id = ANY(?))", threadID, store.TextArray(keep)).
		Delete(&MainTask{}).Error; err != nil {
		return err
	}
	if len(newlyDone) == 0 {
		return nil
	}
	return recordStepsDone(ctx, tx, threadID, newlyDone, doneTotal, len(steps))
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
	if _, err := LockThread(ctx, tx, threadID); err != nil {
		return err
	}
	prev, err := take[MainTask](tx.Gorm(ctx).Where("thread_id = ? AND id = ?", threadID, id))
	if err != nil {
		return err
	}
	if err := Changed(tx.Gorm(ctx).Table("at_main_tasks").Where("thread_id = ? AND id = ?", threadID, id).
		Updates(map[string]any{"status": status, "auto_done": auto && status == "done", "updated_at": gorm.Expr("now()")})); err != nil {
		return err
	}
	if status != "done" || prev.Status == "done" {
		return nil
	}
	var total, done int
	if err := store.QueryRow(ctx, tx, `SELECT count(*), count(*) FILTER (WHERE status = 'done')
		FROM at_main_tasks WHERE thread_id = $1`, threadID).Scan(&total, &done); err != nil {
		return err
	}
	return recordStepsDone(ctx, tx, threadID, []string{prev.Title}, done, total)
}

func recordStepsDone(ctx context.Context, tx *Tx, threadID string, steps []string, done, total int) error {
	var th struct {
		ProjectID, UserID, Title, Kind string
		No                             int
	}
	err := store.Raw(ctx, tx, `SELECT t.project_id, t.user_id, t.no, t.title, p.kind
		FROM at_threads t JOIN at_projects p ON p.id = t.project_id WHERE t.id = $1`, threadID).Scan(&th).Error
	if err != nil || th.ProjectID == "" || th.Kind == store.KindSession {
		return err
	}
	var recorded []string
	if err := store.Raw(ctx, tx, `SELECT DISTINCT s FROM at_feed f,
		jsonb_array_elements_text(COALESCE(f.data->'steps', '[]'::jsonb)) AS s
		WHERE f.thread_id = $1 AND f.kind = $2`, threadID, FeedStepDone).Scan(&recorded).Error; err != nil {
		return err
	}
	var fresh []string
	for _, s := range steps {
		if !slices.Contains(recorded, s) {
			fresh = append(fresh, s)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	title := msg.T("#{no} {title}：完成步骤「{step}」", "no", th.No, "title", th.Title, "step", fresh[0])
	if len(fresh) > 1 {
		title = msg.T("#{no} {title}：完成「{step}」等 {n} 个步骤", "no", th.No, "title", th.Title, "step", fresh[0], "n", len(fresh))
	}
	progress := msg.T("进度 {done}/{total}", "done", done, "total", total)
	return AddFeed(ctx, tx, NewFeed{UserID: th.UserID, ProjectID: &th.ProjectID, ThreadID: &threadID, Kind: FeedStepDone,
		Words: Words{TitleText: &title, DetailText: &progress}, URL: ProjectPath(th.ProjectID, false, &th.No),
		Data: map[string]any{"steps": fresh}})
}
