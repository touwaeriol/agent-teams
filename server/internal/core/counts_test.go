package core

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TasksOpen counts the small tasks still going (queued, claimed, in review, ...): the web tells
// "the lead stopped and waits on the user" from "members still have work" by it.
func TestThreadCountsTasksOpen(t *testing.T) {
	w := newStaffWorld(t)
	th := w.thread("counts")
	counts := func() ThreadCounts {
		t.Helper()
		c, err := ThreadCountsOf(w.ctx, w.s.Pool, th)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := counts(); c.TasksOpen != 0 || c.TasksTotal != 0 {
		t.Fatalf("empty thread counts %+v", c)
	}
	for _, s := range []string{"pending", "running", "review", "done", "failed", "cancelled"} {
		w.task(th, "", s)
	}
	c := counts()
	if c.TasksOpen != 3 || c.TasksTotal != 5 || c.TasksDone != 1 {
		t.Fatalf("counts %+v, want open 3 (pending, running, review), total 5, done 1", c)
	}
}

// RunsOpen counts the sub-agent runs not in a final state (#123): while they go after the lead's
// turn ended, the thread is still working (PhaseOf runs), not waiting on the user.
func TestThreadCountsRunsOpen(t *testing.T) {
	w := newStaffWorld(t)
	w.hire(member("dev"), 1)
	th, other := w.thread("runs"), w.thread("other")
	statuses := []string{RunQueued, RunStarting, RunRunning, RunInterrupted, RunCompleted, RunFailed, RunCancelled, RunTimedOut}
	for _, s := range statuses {
		w.tx(func(tx *Tx) error {
			r, err := InsertAgentRun(w.ctx, tx, NewAgentRun{ThreadID: th.ID, ProjectID: th.ProjectID, UserID: th.UserID, DefKind: RunDefRole,
				DefName: "dev", Spec: RunSpec{Role: store.Role{Role: "dev"}, Runtime: "claude"}, Instruction: "x"})
			if err != nil {
				return err
			}
			return tx.Gorm(w.ctx).Exec(`UPDATE at_agent_runs SET status = ? WHERE id = ?`, s, r.ID).Error
		})
	}
	m, err := ThreadCountsByID(w.ctx, w.s.Pool, []Thread{th, other})
	if err != nil {
		t.Fatal(err)
	}
	if m[th.ID].RunsOpen != 4 || m[other.ID].RunsOpen != 0 {
		t.Fatalf("runs open %d / other %d, want 4 (queued, starting, running, interrupted) / 0", m[th.ID].RunsOpen, m[other.ID].RunsOpen)
	}
}

// SchedulesOpen counts active, enabled schedules targeting the thread's lead; MergesOpen counts
// merge queue entries still queued, merging or waiting on CI (#132).
func TestThreadCountsSchedulesAndMergesOpen(t *testing.T) {
	w := newStaffWorld(t)
	w.hire(member("dev"), 1)
	th, other := w.thread("sched"), w.thread("other")
	var run AgentRun
	w.tx(func(tx *Tx) error {
		var err error
		run, err = InsertAgentRun(w.ctx, tx, NewAgentRun{ThreadID: th.ID, ProjectID: th.ProjectID, UserID: th.UserID, DefKind: RunDefRole,
			DefName: "dev", Spec: RunSpec{Role: store.Role{Role: "dev"}, Runtime: "claude"}, Instruction: "x"})
		return err
	})
	w.exec(`INSERT INTO at_schedules (id, project_id, thread_id, run_id, name, kind, cron, run_at, message, target, created_by, status, enabled) VALUES
		('sc_once', $1, $2, NULL, 'check ci', 'once', '', now() + interval '10 minutes', 'm', 'lead', 'lead', 'active', true),
		('sc_cron', $1, $2, NULL, 'daily', 'cron', '0 9 * * *', NULL, 'm', 'lead', 'user', 'active', true),
		('sc_off',  $1, $2, NULL, 'paused', 'cron', '0 9 * * *', NULL, 'm', 'lead', 'user', 'active', false),
		('sc_done', $1, $2, NULL, 'done', 'once', '', now(), 'm', 'lead', 'lead', 'done', true),
		('sc_canc', $1, $2, NULL, 'canc', 'once', '', now(), 'm', 'lead', 'lead', 'cancelled', true),
		('sc_run',  $1, $2, $3, 'run wake', 'once', '', now() + interval '5 minutes', 'm', 'member', 'member', 'active', true),
		('sc_coord', $1, NULL, NULL, 'coord', 'cron', '0 9 * * *', NULL, 'm', 'coordinator', 'user', 'active', true),
		('sc_other', $1, $4, NULL, 'other', 'once', '', now() + interval '5 minutes', 'm', 'lead', 'lead', 'active', true)`,
		th.ProjectID, th.ID, run.ID, other.ID)
	for i, s := range []string{"queued", "merging", "ci_running", "merged", "failed", "ci_failed", "conflict", "cancelled"} {
		w.exec(`INSERT INTO at_merge_queue (id, thread_id, employee, repo, head_branch, status, position) VALUES ($1, $2, 'a1', 'o/r', 'b', $3, $4)`,
			NewID("mq"), th.ID, s, i)
	}
	m, err := ThreadCountsByID(w.ctx, w.s.Pool, []Thread{th, other})
	if err != nil {
		t.Fatal(err)
	}
	if m[th.ID].SchedulesOpen != 2 || m[other.ID].SchedulesOpen != 1 {
		t.Fatalf("schedules_open %d / other %d, want 2 / 1", m[th.ID].SchedulesOpen, m[other.ID].SchedulesOpen)
	}
	if m[th.ID].MergesOpen != 3 || m[other.ID].MergesOpen != 0 {
		t.Fatalf("merges_open %d / other %d, want 3 (queued, merging, ci_running) / 0", m[th.ID].MergesOpen, m[other.ID].MergesOpen)
	}
}
