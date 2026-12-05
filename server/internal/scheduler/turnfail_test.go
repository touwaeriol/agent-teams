package scheduler

import (
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

const modelErr = "There's an issue with the selected model (claude-fable-5-2). It may not exist or you may not have access to it."

func (f *turnFixture) fail(t *testing.T, text string) {
	t.Helper()
	f.failOn(t, text, orchestrator.SessionRuntime{Node: store.Node{ID: "n1", Name: "one"}, Model: "claude-fable-5-2", PickModel: "claude-fable-5-2"})
}

func (f *turnFixture) failOn(t *testing.T, text string, rt orchestrator.SessionRuntime) {
	t.Helper()
	tf := TurnFailure{Text: text, SessionRuntime: rt}
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.TurnFailed(f.ctx, tx, f.sc, tf) }); err != nil {
		t.Fatal(err)
	}
}

func (f *turnFixture) leadNotes(t *testing.T, head string) int {
	t.Helper()
	var n int
	if err := store.QueryRow(f.ctx, f.cs.Pool, `SELECT count(*) FROM at_messages WHERE meta->>'to' = $1 AND content LIKE '%' || $2 || '%'`,
		f.lead.Name, head).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestTurnFailedCountsNoNudgeThenReleases: a failed turn counts no nudge, tells the lead the error
// once (with node and model) and reminds the member; the ReleaseAfterFailedTurns-th failure in a
// row keeps the model off the node, closes the session and returns the task to the pool once.
func TestTurnFailedCountsNoNudgeThenReleases(t *testing.T) {
	f := newTurnFixture(t)

	f.fail(t, modelErr)
	got := f.reloadTask(t, f.task.ID)
	if got.Status != "running" || got.Nudges != 0 {
		t.Fatalf("after one failed turn: status=%s nudges=%d", got.Status, got.Nudges)
	}
	note := f.latestNoteTo(t, f.lead.Name)
	if !strings.Contains(note, "运行环境错误] 节点 one · 模型 claude-fable-5-2：There's an issue") {
		t.Fatalf("lead note %q", note)
	}
	if m := f.latestNoteTo(t, f.dev.Name); !strings.Contains(m, "上一回合因运行环境错误中断") || !strings.Contains(m, f.task.ID) {
		t.Fatalf("member reminder %q", m)
	}

	f.fail(t, modelErr)
	got = f.reloadTask(t, f.task.ID)
	if got.Status != "pending" || got.ClaimedBy != "" || got.Attempt != 1 || got.Nudges != 0 {
		t.Fatalf("after %d failed turns: status=%s claimed_by=%q attempt=%d nudges=%d", ReleaseAfterFailedTurns,
			got.Status, got.ClaimedBy, got.Attempt, got.Nudges)
	}
	if n := f.leadNotes(t, "运行环境错误]"); n != 1 {
		t.Fatalf("the same error told the lead %d times", n)
	}
	if n := f.leadNotes(t, "已退回队列"); n != 1 {
		t.Fatalf("release notes %d", n)
	}
	s, err := core.SessionByID(f.ctx, f.cs.Pool, f.sc.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.State != "closed" || s.CloseReason != orchestrator.CloseRuntimeError {
		t.Fatalf("session %s (%s)", s.State, s.CloseReason)
	}
	if _, ok, _ := f.sched.orch.KV.Get(f.ctx, "modeldown:n1:claude-fable-5-2"); !ok {
		t.Fatal("the node is not marked down for the model")
	}

	// A later failure of the closed session finds no running task: nothing more happens.
	f.fail(t, modelErr)
	if got = f.reloadTask(t, f.task.ID); got.Attempt != 1 || got.Status != "pending" {
		t.Fatalf("released twice: status=%s attempt=%d", got.Status, got.Attempt)
	}
}

// TestTurnFailedStreakClears: a normal turn in between ends the streak, so the next failure counts
// from one again and is told to the lead again; a different error is told on its own.
func TestTurnFailedStreakClears(t *testing.T) {
	f := newTurnFixture(t)

	f.fail(t, modelErr)
	f.sched.ClearTurnFailures(f.ctx, f.sc.Session.ID)
	f.fail(t, modelErr)
	if got := f.reloadTask(t, f.task.ID); got.Status != "running" {
		t.Fatalf("released after a normal turn broke the streak: %s", got.Status)
	}
	if n := f.leadNotes(t, "运行环境错误]"); n != 2 {
		t.Fatalf("lead notes after the streak cleared: %d", n)
	}

	f.sched.ClearTurnFailures(f.ctx, f.sc.Session.ID)
	f.fail(t, "API Error: 500")
	f.fail(t, modelErr)
	if n := f.leadNotes(t, "运行环境错误]"); n != 4 {
		t.Fatalf("two different errors: %d lead notes", n)
	}
	if got := f.reloadTask(t, f.task.ID); got.Status != "pending" {
		t.Fatalf("two failures in a row: %s", got.Status)
	}
}

// TestTurnFailedOutOfAttempts: a release that uses the task's last attempt fails it (failOrRetry
// tells the lead): no "back in the queue" note contradicts that.
func TestTurnFailedOutOfAttempts(t *testing.T) {
	f := newTurnFixture(t)
	if _, err := store.Exec(f.ctx, f.cs.Pool, `UPDATE at_tasks SET attempt = $1 WHERE id = $2 AND conversation_id = $3`,
		MaxAttempts-1, f.task.ID, f.thread.ID); err != nil {
		t.Fatal(err)
	}
	f.fail(t, modelErr)
	f.fail(t, modelErr)
	if got := f.reloadTask(t, f.task.ID); got.Status != "failed" || got.Attempt != MaxAttempts {
		t.Fatalf("status=%s attempt=%d", got.Status, got.Attempt)
	}
	if n := f.leadNotes(t, "· failed]"); n != 1 {
		t.Fatalf("failed notes %d", n)
	}
	if n := f.leadNotes(t, "已退回队列"); n != 0 {
		t.Fatalf("a failed task was reported back in the queue (%d)", n)
	}
}

// TestTurnFailedMarksPickModel: the node resolved another name than the configured model; the lead
// reads the resolved one, while the mark uses nodepick's key (the configured model, RuntimeOf).
func TestTurnFailedMarksPickModel(t *testing.T) {
	f := newTurnFixture(t)
	if _, err := store.Exec(f.ctx, f.cs.Pool, `UPDATE at_agent_sessions SET controls = '{"model":"claude-fable-5-2[1m]"}' WHERE id = $1`,
		f.sc.Session.ID); err != nil {
		t.Fatal(err)
	}
	sc, err := core.SessionContextOf(f.ctx, f.cs.Pool, f.sc.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.sc = sc
	rt, err := f.sched.orch.RuntimeOf(f.ctx, f.cs.Pool, sc)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.sched.orch.Project(f.ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Node.Name != "one" || rt.Model != "claude-fable-5-2[1m]" || rt.PickModel != core.Model(sc.Employee, p) || rt.PickModel == rt.Model {
		t.Fatalf("runtime %+v (configured %q)", rt, core.Model(sc.Employee, p))
	}
	f.failOn(t, modelErr, rt)
	if note := f.latestNoteTo(t, f.lead.Name); !strings.Contains(note, "模型 claude-fable-5-2[1m]") {
		t.Fatalf("lead note %q", note)
	}
	f.failOn(t, modelErr, rt)
	if _, ok, _ := f.sched.orch.KV.Get(f.ctx, "modeldown:n1:"+rt.PickModel); !ok {
		t.Fatal("not marked under nodepick's key")
	}
	if _, ok, _ := f.sched.orch.KV.Get(f.ctx, "modeldown:n1:"+rt.Model); ok {
		t.Fatal("marked under the resolved name")
	}
}
