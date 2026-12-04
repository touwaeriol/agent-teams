package engine_test

import (
	"context"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// stallMark ends every stalled note (scheduler/progress.go).
const stallMark = "同一段停滞只提醒一次"

// TestLeadTurnEndNotesStall: a lead's turn end in a running thread nothing drives sends one note
// naming what waits for the lead; another turn end does not, until something happens; a ready
// task, a merge on its way, a wake-up or an open card drive the thread; with every task over the
// note asks to wrap up.
func TestLeadTurnEndNotesStall(t *testing.T) {
	tm := startTeam(t)
	pool, ctx := tm.w.e.Core.Pool, tm.w.ctx
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := store.Exec(ctx, pool, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	th := tm.thread.ID
	exec(`UPDATE at_threads SET status = 'running' WHERE id = $1`, th)
	exec(`UPDATE at_tasks SET status = 'blocked' WHERE conversation_id = $1 AND id = 't1'`, th)
	ended := func() {
		t.Helper()
		exec(`UPDATE at_agent_sessions SET in_turn = false WHERE thread_id = $1`, th)
		turnEnded(tm.lead, 0, 1, 1)
	}
	quiet := func(why string) {
		t.Helper()
		wctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if f, err := tm.n.Wait(wctx, protocol.TypeSessionSend, func(f nodetest.Frame) bool {
			return tm.lead.mine(f) && strings.Contains(string(f.Body), stallMark)
		}); err == nil {
			t.Fatalf("stalled note (%s): %s", why, f.Body)
		}
	}
	userSays := func(text string) { // news: the next stall gets a note again
		t.Helper()
		exec(`INSERT INTO at_messages (conversation_id, role, author, content, delivered_at) VALUES ($1, 'user', 'user', $2, now())`, th, text)
	}

	ended()
	s := tm.lead.expectSend(stallMark)
	for _, want := range []string{"没有任何东西在推进", "任务 t1 是 blocked", "主任务「做」", "用户说过会自己关闭"} {
		if !strings.Contains(s.Text, want) {
			t.Fatalf("note lacks %q: %s", want, s.Text)
		}
	}
	newestEvent(t, tm.w, th, "（平台）讨论串现在没有任何东西在推进", core.EventCheck)
	ended() // the lead answers the note and stops: no second note
	quiet("same stall")

	// A task waiting for enqueue_merge is named.
	exec(`UPDATE at_tasks SET status = 'review' WHERE conversation_id = $1 AND id = 't1'`, th)
	userSays("继续")
	ended()
	if s := tm.lead.expectSend(stallMark); !strings.Contains(s.Text, "t1 审查已通过，等你 enqueue_merge") {
		t.Fatalf("note lacks the review: %s", s.Text)
	}

	// Something drives the thread: no note.
	drives := []struct {
		name      string
		set, undo string
	}{
		{"ready task", `UPDATE at_tasks SET status = 'pending', ready_at = now(), claimed_by = '' WHERE conversation_id = $1 AND id = 't1'`,
			`UPDATE at_tasks SET status = 'review' WHERE conversation_id = $1 AND id = 't1'`},
		{"merge", `INSERT INTO at_merge_queue (id, thread_id, employee, repo, head_branch, status) VALUES ('mq_stall', $1, 'dev-1', 'o/r', 'b', 'ci_running')`,
			`DELETE FROM at_merge_queue WHERE id = 'mq_stall' AND thread_id = $1`},
		{"wake-up", `INSERT INTO at_schedules (id, project_id, thread_id, name, cron, message, kind, target, status, enabled, run_at, next_run_at)
			SELECT 'sc_stall', project_id, id, 'w', '', 'm', 'once', 'lead', 'active', true, now() + interval '1 hour', now() + interval '1 hour' FROM at_threads WHERE id = $1`,
			`DELETE FROM at_schedules WHERE id = 'sc_stall' AND thread_id = $1`},
		{"card", `INSERT INTO at_questions (id, project_id, thread_id, conversation_id, asker, audience, kind, text, status)
			SELECT 'q_stall', project_id, id, id, 'lead-1', 'user', 'question', '要继续吗', 'open' FROM at_threads WHERE id = $1`,
			`DELETE FROM at_questions WHERE id = 'q_stall' AND thread_id = $1`},
	}
	for _, d := range drives {
		userSays(d.name)
		exec(d.set, th)
		ended()
		exec(d.undo, th)
		quiet(d.name)
	}

	// Every task over: the note asks to wrap up.
	exec(`UPDATE at_tasks SET status = 'done' WHERE conversation_id = $1`, th)
	userSays("好了")
	ended()
	if s := tm.lead.expectSend(stallMark); !strings.Contains(s.Text, "收尾提醒") || !strings.Contains(s.Text, "finish(summary)") {
		t.Fatalf("not a wrap-up note: %s", s.Text)
	}
	newestEvent(t, tm.w, th, "（平台）收尾提醒", core.EventCheck)
}

// TestStallSkipsParallelNote: a stalled thread gets the stalled note and no low-parallelism note,
// on its first turn end nor on the next; a thread without any task gets neither.
func TestStallSkipsParallelNote(t *testing.T) {
	tm := parallelTeam(t, 3)
	empty, lead2 := tm.openThread(t, "Talk", nil)
	tm.leadTurnEnds(t, lead2)
	if n := tm.parallelNotes(t, empty.ID); n != 0 {
		t.Fatalf("parallel note in a thread without tasks: %d", n)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND (meta->>'stalled')::boolean`, empty.ID); n != 0 {
		t.Fatalf("stalled note in a thread without tasks: %d", n)
	}

	th, lead := tm.openThread(t, "One", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "build the api", "main": "做"})
	startTask(t, tm, "dev-1", "build the api")
	if _, err := store.Exec(tm.w.ctx, tm.w.e.Core.Pool, `UPDATE at_tasks SET status = 'blocked' WHERE conversation_id = $1`, th.ID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		tm.leadTurnEnds(t, lead)
	}
	lead.expectSend(stallMark)
	if n := tm.parallelNotes(t, th.ID); n != 0 {
		t.Fatalf("parallel notes in a stall: %d", n)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND (meta->>'stalled')::boolean`, th.ID); n != 1 {
		t.Fatalf("stalled notes = %d", n)
	}
}
