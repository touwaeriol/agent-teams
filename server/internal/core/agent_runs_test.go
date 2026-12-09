package core

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestAgentRuns: handles count per thread, read-only runs get no branch, reads are scoped by user,
// the state machine refuses illegal moves and a stale status, final statuses stamp finished_at and
// rework (completed → running) clears it and delivered_at; slots count only the busy runs (not the
// queued ones), and going back to the queue clears the timeout.
func TestAgentRuns(t *testing.T) {
	w := newStaffWorld(t)
	w.hire(member("dev"), 1)
	a, b := w.thread("A"), w.thread("B")
	spawn := func(th Thread, readOnly bool) AgentRun {
		var r AgentRun
		w.tx(func(tx *Tx) error {
			var err error
			r, err = InsertAgentRun(w.ctx, tx, NewAgentRun{ThreadID: th.ID, ProjectID: "p1", UserID: "u1", DefKind: RunDefRole,
				DefName: "dev", Spec: RunSpec{Role: store.Role{Role: "dev"}, Runtime: "claude"}, Instruction: "x",
				ReadOnly: readOnly, BranchPrefix: "thread/1/agent/"})
			return err
		})
		return r
	}
	a1, a2, b1 := spawn(a, false), spawn(a, true), spawn(b, false)
	if a1.Handle != "a1" || a2.Handle != "a2" || b1.Handle != "a1" {
		t.Fatalf("handles %s %s %s", a1.Handle, a2.Handle, b1.Handle)
	}
	if a1.Branch != "thread/1/agent/a1" || a2.Branch != "" || a1.Status != RunQueued || a1.TimeoutMin != 120 || a1.Spec.Runtime != "claude" {
		t.Fatalf("run %+v / read-only %+v", a1, a2)
	}
	if got, err := AgentRunByHandle(w.ctx, w.s.Pool, "u1", a.ID, "a2"); err != nil || got.ID != a2.ID {
		t.Fatalf("by handle %+v %v", got, err)
	}
	if _, err := AgentRunByID(w.ctx, w.s.Pool, "u2", a1.ID); err != ErrNotFound {
		t.Fatalf("other user reads a run: %v", err)
	}
	if s := a1.Subject(); !s.IsRun() || s.ID != a1.ID || s.Name != "a1" || s.Tier != "member" || s.Spec.ReadOnly != nil {
		t.Fatalf("subject %+v", s)
	}
	// A read-only run has no branch; its session's abilities still follow the role.
	if s := a2.Subject(); s.Spec.ReadOnly != nil || !s.Run.ReadOnly {
		t.Fatalf("read-only run subject %+v", s.Spec)
	}

	move := func(r AgentRun, to string, ch RunChange) (AgentRun, error) {
		var out AgentRun
		err := w.s.InTx(w.ctx, func(tx *Tx) error {
			var err error
			out, err = SetAgentRunStatus(w.ctx, tx, r, to, ch)
			return err
		})
		return out, err
	}
	if _, err := move(a1, RunCompleted, RunChange{}); err != ErrConflict {
		t.Fatalf("queued → completed: %v", err)
	}
	node := "n1"
	deadline := time.Now().Add(time.Hour)
	started, err := move(a1, RunStarting, RunChange{NodeID: &node, TimeoutAt: &deadline})
	if err != nil || started.StartedAt == nil || started.NodeID == nil || *started.NodeID != "n1" || started.TimeoutAt == nil {
		t.Fatalf("start %+v %v", started, err)
	}
	if requeued, err := move(started, RunQueued, RunChange{}); err != nil || requeued.TimeoutAt != nil {
		t.Fatalf("back to the queue keeps its deadline %+v %v", requeued, err)
	} else if started, err = move(requeued, RunStarting, RunChange{TimeoutAt: &deadline}); err != nil {
		t.Fatalf("restart %v", err)
	}
	if _, err := move(a1, RunRunning, RunChange{}); err != ErrConflict {
		t.Fatalf("stale status accepted: %v", err)
	}
	if p, th, err := ActiveRunCounts(w.ctx, w.s.Pool, "u1", "p1", a.ID); err != nil || p != 1 || th != 1 {
		t.Fatalf("slots %d %d %v", p, th, err)
	}
	running, _ := move(started, RunRunning, RunChange{})
	res := json.RawMessage(`{"handle":"a1","status":"completed","summary":"ok"}`)
	done, err := move(running, RunCompleted, RunChange{Result: res})
	if err != nil || done.FinishedAt == nil || !RunFinal(done.Status) || len(done.Result) == 0 {
		t.Fatalf("complete %+v %v", done, err)
	}
	w.tx(func(tx *Tx) error { return MarkAgentRunDelivered(w.ctx, tx, done) })
	again, err := move(done, RunRunning, RunChange{})
	if err != nil || again.FinishedAt != nil || again.DeliveredAt != nil {
		t.Fatalf("rework %+v %v", again, err)
	}
	if list, _ := ListAgentRuns(w.ctx, w.s.Pool, "u1", a.ID, RunFilter{Status: []string{RunRunning}}); len(list) != 1 || list[0].ID != a1.ID {
		t.Fatalf("running list %+v", list)
	}
	if list, _ := ListAgentRuns(w.ctx, w.s.Pool, "u1", a.ID, RunFilter{}); len(list) != 2 || list[0].Handle != "a1" {
		t.Fatalf("thread list %+v", list)
	}
	for range 9 {
		spawn(b, true)
	}
	if list, _ := ListAgentRuns(w.ctx, w.s.Pool, "u1", b.ID, RunFilter{}); len(list) != 10 || list[1].Handle != "a2" || list[9].Handle != "a10" {
		t.Fatalf("handle order %+v", list)
	}
}

// TestRunSessionLookup: LiveSession and LatestSession take a run id as they take an employee id.
func TestRunSessionLookup(t *testing.T) {
	w := newStaffWorld(t)
	w.hire(member("dev"), 1)
	th := w.thread("A")
	var r AgentRun
	var s AgentSession
	w.tx(func(tx *Tx) error {
		var err error
		if r, err = InsertAgentRun(w.ctx, tx, NewAgentRun{ThreadID: th.ID, ProjectID: "p1", UserID: "u1", DefKind: RunDefRole,
			DefName: "dev", Instruction: "x"}); err != nil {
			return err
		}
		s, err = InsertSession(w.ctx, tx, NewSession{RunID: &r.ID, NodeID: "n1", Runtime: "claude", Cwd: "c", ThreadID: &th.ID})
		return err
	})
	if s.EmployeeID != "" || s.RunID == nil || *s.RunID != r.ID {
		t.Fatalf("run session %+v", s)
	}
	if live, err := LiveSession(w.ctx, w.s.Pool, r.Subject().ID); err != nil || live.ID != s.ID {
		t.Fatalf("live %+v %v", live, err)
	}
	if last, err := LatestSession(w.ctx, w.s.Pool, r.ID); err != nil || last.ID != s.ID {
		t.Fatalf("latest %+v %v", last, err)
	}
	sc, err := SessionContextOf(w.ctx, w.s.Pool, s.ID)
	if err != nil || !sc.Employee.IsRun() || sc.Employee.ID != r.ID || sc.OwnerID != "u1" || deref(sc.Employee.WorkThreadID()) != th.ID {
		t.Fatalf("session context %+v %v", sc, err)
	}
}
