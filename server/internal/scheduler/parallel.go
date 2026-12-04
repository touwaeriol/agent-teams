package scheduler

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// Low parallelism (#114 P1): when at most one task of a running thread is ready or in progress,
// while members of a role the thread uses idle and the plan still has open steps, the lead is
// asked once per state whether more can run in parallel. Checked on events only (the lead's turn
// ended, a task done), never by a periodic scan.

// parallelIdleMin is how many idle members of one role make a single moving task worth a note.
const parallelIdleMin = 2

// CheckParallel sends the low-parallelism note to the thread's lead when it applies and the
// state changed since the last one.
func (s *Scheduler) CheckParallel(ctx context.Context, tx *core.Tx, threadID string) error {
	th, err := core.ThreadByID(ctx, tx, threadID)
	if err != nil || th.Status != "running" || th.Solo() {
		return ignoreMissing(err)
	}
	tasks, err := core.ThreadTasks(ctx, tx, th.ID, core.TaskFilter{})
	if err != nil || len(tasks) == 0 {
		return err // no task yet: the lead still talks with the user
	}
	moving := movingTasks(tasks)
	if len(moving) > 1 {
		return nil
	}
	open, err := openSteps(ctx, tx, th.ID)
	if err != nil || len(open) == 0 {
		return err
	}
	idle, err := idleFor(ctx, tx, th, rolesUsed(tasks))
	if err != nil || len(idle) == 0 {
		return err
	}
	if fresh, err := claimParallelKey(ctx, tx, th.ID, parallelKey(moving, open)); err != nil || !fresh {
		return err
	}
	who := working(moving, tasks)
	ev := core.SystemEvent{Type: core.EventCheck, Title: "并行度提醒：" + who}
	return s.leadNote(ctx, tx, th, parallelText(who, idle, open), map[string]any{"parallel": true}, ev)
}

// movingTasks are the thread's work tasks that are ready (pending, dependencies done) or claimed
// / running; platform review gates are not work of their own.
func movingTasks(tasks []core.Task) []core.Task {
	var out []core.Task
	for _, t := range tasks {
		ready := t.Status == "pending" && t.ReadyAt != nil
		if !isGateTask(t) && (ready || t.Status == "claimed" || t.Status == "running") {
			out = append(out, t)
		}
	}
	return out
}

// openSteps are the plan steps not done yet (todo / doing).
func openSteps(ctx context.Context, tx *core.Tx, threadID string) ([]core.MainTask, error) {
	steps, err := core.MainTasks(ctx, tx, threadID)
	return slices.DeleteFunc(steps, func(m core.MainTask) bool { return m.Status != "todo" && m.Status != "doing" }), err
}

// rolesUsed are the member roles of the thread's work tasks (dev when it has none).
func rolesUsed(tasks []core.Task) []string {
	var out []string
	for _, t := range tasks {
		if !isGateTask(t) && t.Role != "" && !slices.Contains(out, t.Role) {
			out = append(out, t.Role)
		}
	}
	if len(out) == 0 {
		return []string{"dev"}
	}
	return out
}

// idleFor lists the idle members of the roles that could take the thread's work, as the
// scheduler counts them (a legacy member only in its own thread, nobody mid-turn in another
// thread), when one of those roles has at least parallelIdleMin of them (nil otherwise).
func idleFor(ctx context.Context, tx *core.Tx, th core.Thread, roles []string) ([]string, error) {
	idle, err := core.IdleMembers(ctx, tx, th.ProjectID)
	if err != nil {
		return nil, err
	}
	var names []string
	perRole := map[string]int{}
	enough := false
	for _, m := range idle {
		if !slices.Contains(roles, m.Role) || (m.ThreadID != nil && *m.ThreadID != th.ID) ||
			(m.TurnThread != "" && m.TurnThread != th.ID) {
			continue
		}
		names = append(names, m.Name)
		perRole[m.Role]++
		enough = enough || perRole[m.Role] >= parallelIdleMin
	}
	if !enough {
		return nil, nil
	}
	return names, nil
}

// parallelKey names the state a note is about: the moving tasks and the open plan steps.
func parallelKey(moving []core.Task, open []core.MainTask) string {
	ids := make([]string, 0, len(moving))
	for _, t := range moving {
		ids = append(ids, t.ID)
	}
	steps := make([]string, 0, len(open))
	for _, m := range open {
		steps = append(steps, m.ID)
	}
	slices.Sort(ids)
	slices.Sort(steps)
	return strings.Join(ids, ",") + "|" + strings.Join(steps, ",")
}

// claimParallelKey records key as the last state told, under the thread's row lock: false when
// that state was told already (concurrent events send the note once).
func claimParallelKey(ctx context.Context, tx *core.Tx, threadID, key string) (bool, error) {
	res := tx.Gorm(ctx).Exec(`UPDATE at_threads SET parallel_note_key = ? WHERE id = ? AND parallel_note_key IS DISTINCT FROM ?`,
		key, threadID, key)
	return res.RowsAffected > 0, res.Error
}

// working says who works on the moving tasks: "只有 dev-1（t3）在干活", "没有人在干活（t4 等人领取）",
// "没有成员在干活，t2 在审查或合并中".
func working(moving, tasks []core.Task) string {
	if len(moving) == 0 {
		return idleWork(tasks)
	}
	t := moving[0]
	if t.Status == "pending" {
		return fmt.Sprintf("没有人在干活（%s 等人领取）", t.ID)
	}
	return fmt.Sprintf("只有 %s（%s）在干活", t.ClaimedBy, t.ID)
}

// idleWork says what goes on while no work task moves: its tasks under review or merging, if any.
func idleWork(tasks []core.Task) string {
	var ids []string
	for _, t := range tasks {
		if !isGateTask(t) && (t.Status == "review" || t.Status == "decision" || t.Status == "merging") {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return "没有人在干活"
	}
	return fmt.Sprintf("没有成员在干活，%s 在审查或合并中", strings.Join(ids, "、"))
}

func parallelText(who string, idle []string, open []core.MainTask) string {
	steps := make([]string, len(open))
	for i, m := range open {
		steps[i] = fmt.Sprintf("「%s」（%s）", m.Title, m.Status)
	}
	return fmt.Sprintf("（平台）现在%s，空闲成员有 %s。计划里还没完成的主任务：%s。"+
		"想想还有哪些能并行派出去（assign_task，只在必须用到上游合并结果时才写 depends_on）；确实没有可以并行的，就不用回复。",
		who, strings.Join(idle, "、"), strings.Join(steps, "、"))
}
