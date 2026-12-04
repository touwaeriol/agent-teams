package engine_test

import (
	"fmt"
	"strings"
	"testing"
)

// TestSetTaskDeps: the lead replaces a pending task's dependencies without re-creating it. A
// task that is not pending, an unknown dependency and a cycle (direct or through another task)
// are refused as tool errors; dropping the open dependency makes the task claimable at once.
func TestSetTaskDeps(t *testing.T) {
	tm := sharedTeam(t)
	th, lead := tm.openThread(t, "Deps", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "first", "main": "做"})
	startTask(t, tm, "dev-1", "first")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "second", "main": "做", "depends_on": []string{"t1"}})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "third", "main": "做", "depends_on": []string{"t2"}})

	for _, c := range []struct {
		task string
		deps []string
		want string
	}{
		{"t1", []string{}, "只能改 pending 任务的依赖"},
		{"t2", []string{"t9"}, "依赖的任务不存在"},
		{"t2", []string{"t2"}, "依赖成环"},
		{"t2", []string{"t3"}, "依赖成环"},
	} {
		res := lead.call("set_task_deps", map[string]any{"task_id": c.task, "depends_on": c.deps})
		if text := fmt.Sprint(res.Content); res.Ok || !strings.Contains(text, c.want) {
			t.Fatalf("set_task_deps %s %v: ok=%v %s", c.task, c.deps, res.Ok, text)
		}
	}
	if task := tm.taskRow(t, th.ID, "t2"); len(task.DependsOn) != 1 || task.ReadyAt != nil {
		t.Fatalf("refused change touched t2: %v ready %v", task.DependsOn, task.ReadyAt)
	}

	res := lead.mustCall("set_task_deps", map[string]any{"task_id": "t2", "depends_on": []string{}})
	if text := fmt.Sprint(res.Content); !strings.Contains(text, "claimable now") {
		t.Fatalf("set_task_deps result %s", text)
	}
	startTask(t, tm, "dev-2", "second")
	if task := tm.taskRow(t, th.ID, "t2"); task.ClaimedBy != "dev-2" || len(task.DependsOn) != 0 {
		t.Fatalf("t2 after set_task_deps: claimed %q deps %v", task.ClaimedBy, task.DependsOn)
	}
	if task := tm.taskRow(t, th.ID, "t3"); task.ReadyAt != nil {
		t.Fatalf("t3 still waits on t2, ready %v", task.ReadyAt)
	}
}
