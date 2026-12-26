package engine_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/migrations"
)

// retireTasks runs migration 00830's Up again on the tasks the test made (the harness migrated an
// empty database): what the deployment does to the threads open at that moment.
func retireTasks(t *testing.T, w *world) {
	t.Helper()
	raw, err := migrations.FS.ReadFile("00830_retire_tasks.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, _, _ := strings.Cut(string(raw), "-- +goose Down")
	if err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error { return tx.Gorm(w.ctx).Exec(up).Error }); err != nil {
		t.Fatal(err)
	}
}

// TestRetiredTasksNoticeLeads: the deployment's migration cancels the open tasks of open threads
// and leaves finished tasks and ended threads alone; the retired-tasks job then tells each
// affected lead once, naming the tasks and the member branches that may hold pushed commits.
func TestRetiredTasksNoticeLeads(t *testing.T) {
	tm := startTeam(t)
	tm.legacyStaff(t, "dev", 3)
	w := tm.w
	th1, lead1 := tm.openThread(t, "One", nil)
	th2, lead2 := tm.openThread(t, "Two", nil)
	th3, _ := tm.openThread(t, "Three", nil)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := store.Exec(w.ctx, w.e.Core.Pool, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	task := `INSERT INTO at_tasks (conversation_id, id, thread_id, assignee, instruction, depends_on, status, claimed_by, kind, task_group)
		VALUES ($1, $2, $1, 'dev', 'x', '[]', $3, $4, $5, $6)`
	exec(task, th1.ID, "t1", "running", "dev-1", "work", "")
	exec(task, th1.ID, "t2", "done", "dev-2", "work", "")
	exec(task, th1.ID, "t3", "pending", "", "meeting", "")
	exec(task, th2.ID, "t1", "review", "dev-3", "work", "g1")
	exec(task, th3.ID, "t1", "running", "dev-1", "work", "")
	exec(`UPDATE at_threads SET status = 'done' WHERE id = $1`, th3.ID)
	// A resident member session left from the task mechanism: the job closes it, and only it.
	exec(`INSERT INTO at_agent_sessions (id, employee_id, node_id, runtime, cwd, state, open_gen)
		SELECT 's_member', e.id, s.node_id, 'claude', 'x', 'idle', 1 FROM at_employees e, at_agent_sessions s
		WHERE e.name = 'dev-2' AND e.tier = 'member' AND s.id = $1`, lead1.session)
	retireTasks(t, w)

	statusOf := func(th core.ThreadView, id string) string {
		var st string
		_ = store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT status FROM at_tasks WHERE thread_id = $1 AND id = $2`, th.ID, id).Scan(&st)
		return st
	}
	for _, c := range []struct {
		th       core.ThreadView
		id, want string
	}{{th1, "t1", "cancelled"}, {th1, "t2", "done"}, {th1, "t3", "cancelled"}, {th2, "t1", "cancelled"}, {th3, "t1", "running"}} {
		if got := statusOf(c.th, c.id); got != c.want {
			t.Fatalf("thread #%d %s: %s, want %s", c.th.No, c.id, got, c.want)
		}
	}

	job, ok := w.e.Jobs.Job("retired-tasks")
	if !ok {
		t.Fatal("retired-tasks job not registered")
	}
	run := func() {
		t.Helper()
		if _, err := job.Run(context.Background(), jobs.Manual); err != nil {
			t.Fatal(err)
		}
	}
	openSessions := func() int {
		var n int
		if err := store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT count(*) FROM at_agent_sessions WHERE state <> 'closed'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := openSessions()
	run()
	ctx, cancel := w.waitCtx()
	f, err := tm.n.Wait(ctx, protocol.TypeSessionClose, nil)
	cancel()
	if err != nil || !strings.Contains(string(f.Body), `"s_member"`) || !strings.Contains(string(f.Body), "employee_removed") {
		t.Fatalf("member session close %s %v", f.Body, err)
	}
	if after := openSessions(); after != before-1 {
		t.Fatalf("coordinator, leads and the run must stay open: %d of %d", after, before)
	}
	got1 := lead1.expectSend("旧任务机制已下线")
	if !strings.Contains(got1.Text, "t1、t3 已取消") || !strings.Contains(got1.Text, fmt.Sprintf("thread/%d/dev-1", th1.No)) || strings.Contains(got1.Text, "t2") {
		t.Fatalf("lead-1 notice %s", got1.Text)
	}
	if got2 := lead2.expectSend("旧任务机制已下线"); !strings.Contains(got2.Text, "t1 已取消") || !strings.Contains(got2.Text, fmt.Sprintf("thread/%d/dev-3", th2.No)) {
		t.Fatalf("lead-2 notice %s", got2.Text)
	}
	run()
	notice := func(f nodetest.Frame) bool {
		return (lead1.mine(f) || lead2.mine(f)) && strings.Contains(string(f.Body), "旧任务机制已下线")
	}
	expectNone(t, tm.n, protocol.TypeSessionSend, 700*time.Millisecond, notice)
	expectNone(t, tm.n, protocol.TypeSessionClose, 300*time.Millisecond, nil)
}
