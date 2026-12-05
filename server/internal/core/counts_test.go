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
	w.ensure(lead(), member("dev", 1))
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
