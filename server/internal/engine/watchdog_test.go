package engine_test

import (
	"context"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

// watch runs one watchdog round.
func (tm *team) watch() { tm.w.e.Sched.Watch(tm.w.ctx) }

// quietFor makes the thread look idle for ago: every message delivered and dated back, its
// events dated back, every session idle and the thread running.
func (tm *team) quietFor(t *testing.T, ago string) {
	t.Helper()
	id := tm.thread.ID
	tm.sql(t, `UPDATE at_messages SET delivered_at = COALESCE(delivered_at, now()), created_at = now() - $2::interval WHERE conversation_id = $1`, id, ago)
	tm.sql(t, `UPDATE at_events SET created_at = now() - $2::interval WHERE thread_id = $1`, id, ago)
	tm.sql(t, `UPDATE at_agent_sessions SET state = 'active', in_turn = false WHERE state <> 'closed'`)
	tm.sql(t, `UPDATE at_threads SET status = 'running' WHERE id = $1`, id)
}

// setSolo marks the thread's lead role a Solo session's (core.Thread.Solo) or not.
func (tm *team) setSolo(t *testing.T, on bool) {
	t.Helper()
	tm.sql(t, `UPDATE at_threads SET roles_snapshot = (SELECT jsonb_agg(CASE WHEN r->>'tier' <> 'lead' THEN r
		WHEN $2 THEN r || '{"solo":true}'::jsonb ELSE r - 'solo' END) FROM jsonb_array_elements(roles_snapshot) r) WHERE id = $1`, tm.thread.ID, on)
}

// notes counts the thread's platform notes carrying the meta key.
func (tm *team) notes(t *testing.T, key string) int {
	t.Helper()
	return tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND author = 'platform' AND jsonb_exists(meta, ?)`, tm.thread.ID, key)
}

// noSend fails when a session.send containing needle reaches the agent within a second.
func noSend(t *testing.T, a *fakeAgent, needle, why string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if f, err := a.node.Wait(ctx, protocol.TypeSessionSend, func(f nodetest.Frame) bool {
		return a.mine(f) && strings.Contains(string(f.Body), needle)
	}); err == nil {
		t.Fatalf("%s: unexpected send %s", why, f.Body)
	}
}

const idleNeedle = "讨论串已经停了"

// TestWatchdogIdleThreadNudgesLeadOnce: a running thread with nothing left to wait for and quiet
// past the idle threshold gets one note to its lead, naming the plan step left; not while a
// wake-up is due, a card is open, the lead runs a turn or the thread was active lately.
func TestWatchdogIdleThreadNudgesLeadOnce(t *testing.T) {
	tm := startTeam(t)
	tm.sql(t, `UPDATE at_tasks SET status = 'done' WHERE conversation_id = $1`, tm.thread.ID)

	// A wake-up of the lead is due later.
	tm.sql(t, `INSERT INTO at_schedules (id, project_id, name, cron, message, kind, run_at, target, thread_id, created_by, next_run_at)
		VALUES ('sc_watch', $1, 'later', '', 'check', 'once', now() + interval '1 hour', 'lead', $2, 'lead', now() + interval '1 hour')`,
		tm.projectID, tm.thread.ID)
	tm.quietFor(t, "20 minutes")
	tm.watch()
	tm.sql(t, `UPDATE at_schedules SET status = 'cancelled', enabled = false WHERE id = 'sc_watch'`)

	// A card waits for the user.
	tm.lead.mustCall("ask_user", map[string]any{"question": "选哪个方案？"})
	tm.quietFor(t, "20 minutes")
	tm.watch()
	tm.sql(t, `UPDATE at_questions SET status = 'cancelled' WHERE thread_id = $1`, tm.thread.ID)

	// The lead runs a turn.
	tm.quietFor(t, "20 minutes")
	tm.sql(t, `UPDATE at_agent_sessions SET in_turn = true WHERE id = $1`, tm.lead.session)
	tm.watch()

	// Quiet for longer than a day: abandoned, not stuck.
	tm.quietFor(t, "25 hours")
	tm.watch()

	// A Solo session's thread is not even a candidate (no per-minute scan of it).
	tm.setSolo(t, true)
	tm.quietFor(t, "20 minutes")
	var candidates []string
	if _, err := tm.w.e.Orch.WakeIdleThreads(tm.w.ctx, 15*time.Minute, 24*time.Hour, func(_ context.Context, id string) {
		candidates = append(candidates, id)
	}); err != nil || len(candidates) != 0 {
		t.Fatalf("solo thread among idle candidates: %v %v", candidates, err)
	}
	tm.setSolo(t, false)

	// Something happened five minutes ago.
	tm.quietFor(t, "5 minutes")
	tm.watch()
	if n := tm.notes(t, "stalled"); n != 0 {
		t.Fatalf("idle notes before the thread was idle: %d", n)
	}
	noSend(t, tm.lead, idleNeedle, "not idle")

	tm.quietFor(t, "20 minutes")
	tm.watch()
	note := tm.lead.expectSend(idleNeedle)
	for _, want := range []string{"20 分钟", "「做」", "finish(summary)", "ask_user"} {
		if !strings.Contains(note.Text, want) {
			t.Fatalf("idle note lacks %q: %s", want, note.Text)
		}
	}
	// The same idle stretch is noted once.
	tm.quietFor(t, "30 minutes")
	tm.watch()
	if n := tm.notes(t, "stalled"); n != 1 {
		t.Fatalf("idle notes = %d, want 1", n)
	}
}

// TestWatchdogResendsLostDispatchThenTellsLead: a message that never reached an idle member is
// sent again once after the threshold; when the resend does not arrive either, the lead is told
// once and the loss is audited.
func TestWatchdogResendsLostDispatchThenTellsLead(t *testing.T) {
	tm := startTeam(t)
	tm.lead.mustCall("send_message", map[string]any{"to": "dev-1", "text": "ping-lost"})
	tm.sql(t, `UPDATE at_messages SET delivered_at = now() WHERE delivered_at IS NULL AND content NOT LIKE '%ping-lost%'`)
	tm.sql(t, `UPDATE at_agent_sessions SET state = 'active', in_turn = false WHERE state <> 'closed'`)

	// Still young: left alone.
	tm.watch()
	if n := tm.notes(t, core.ResendOfMeta); n != 0 {
		t.Fatalf("resent a young message: %d", n)
	}
	tm.sql(t, `UPDATE at_messages SET created_at = now() - interval '11 minutes' WHERE content LIKE '%ping-lost%'`)
	tm.watch()
	ctx, cancel := tm.w.waitCtx()
	defer cancel()
	if _, err := tm.n.Wait(ctx, protocol.TypeSessionSend, func(f nodetest.Frame) bool {
		return tm.dev.mine(f) && strings.Contains(string(f.Body), "[补发] [Message from lead-1]")
	}); err != nil {
		t.Fatal(err)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE content LIKE '%ping-lost%' AND delivered_at IS NULL AND NOT jsonb_exists(meta, ?)`, core.ResendOfMeta); n != 0 {
		t.Fatalf("the lost original must count as delivered by its resend: %d", n)
	}
	tm.watch() // the resend is young: no second resend, no report
	if n := tm.notes(t, core.ResendOfMeta); n != 1 {
		t.Fatalf("resends = %d, want 1", n)
	}

	// The resend is lost too: the lead hears of it once.
	tm.sql(t, `UPDATE at_messages SET created_at = now() - interval '11 minutes' WHERE jsonb_exists(meta, $1)`, core.ResendOfMeta)
	tm.watch()
	note := tm.lead.expectSend("没有送达")
	if !strings.Contains(note.Text, "dev-1") {
		t.Fatalf("lost note %q", note.Text)
	}
	tm.watch()
	if n := tm.notes(t, "dispatch_lost"); n != 1 {
		t.Fatalf("lost notes = %d, want 1", n)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_audit_log WHERE action = 'dispatch_lost'`); n != 1 {
		t.Fatalf("dispatch_lost audits = %d, want 1", n)
	}
}

// TestWatchdogLostDispatchToFreshOpeningSession: N1 — a member's fresh session never finished
// opening (no last_active_at at all). Its dispatch is resent once and, still undelivered, reported.
func TestWatchdogLostDispatchToFreshOpeningSession(t *testing.T) {
	tm := startTeam(t)
	tm.lead.mustCall("send_message", map[string]any{"to": "dev-1", "text": "ping-opening"})
	tm.sql(t, `UPDATE at_messages SET delivered_at = now() WHERE delivered_at IS NULL AND content NOT LIKE '%ping-opening%'`)
	tm.sql(t, `UPDATE at_agent_sessions SET state = 'active', in_turn = false WHERE state <> 'closed'`)
	tm.sql(t, `UPDATE at_agent_sessions SET state = 'opening', last_active_at = NULL, opened_at = now() - interval '11 minutes'
		WHERE state <> 'closed' AND employee_id = (SELECT id FROM at_employees WHERE name = 'dev-1' LIMIT 1)`)
	tm.sql(t, `UPDATE at_messages SET created_at = now() - interval '11 minutes' WHERE content LIKE '%ping-opening%'`)

	tm.watch()
	if n := tm.notes(t, core.ResendOfMeta); n != 1 {
		t.Fatalf("resends = %d, want 1 (a session stuck opening must not hide a lost dispatch)", n)
	}
	tm.sql(t, `UPDATE at_messages SET created_at = now() - interval '11 minutes' WHERE jsonb_exists(meta, $1)`, core.ResendOfMeta)
	tm.watch()
	note := tm.lead.expectSend("没有送达")
	if !strings.Contains(note.Text, "dev-1") {
		t.Fatalf("lost note %q", note.Text)
	}
	if n := tm.notes(t, "dispatch_lost"); n != 1 {
		t.Fatalf("lost notes = %d, want 1", n)
	}
}

// TestWatchdogStuckReviewTellsLeadOnce: a task waiting past the threshold for a review gate that
// nobody works on gets one note to the lead.
func TestWatchdogStuckReviewTellsLeadOnce(t *testing.T) {
	tm := startTeam(t)
	ctx := tm.w.ctx
	var gate core.Task
	if err := tm.w.e.Core.InTx(ctx, func(tx *core.Tx) error {
		th, err := core.ThreadByID(ctx, tx, tm.thread.ID)
		if err != nil {
			return err
		}
		gate, err = core.InsertTask(ctx, tx, core.NewTask{Thread: th, Assignee: "nobody", Role: "nobody", Kind: "review",
			Instruction: "review t1", Parent: "t1", CreatedBy: "platform"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	tm.sql(t, `UPDATE at_tasks SET status = 'review' WHERE conversation_id = $1 AND id = 't1'`, tm.thread.ID)
	tm.sql(t, `UPDATE at_agent_sessions SET state = 'active', in_turn = false WHERE state <> 'closed'`)
	tm.sql(t, `UPDATE at_threads SET status = 'running' WHERE id = $1`, tm.thread.ID)

	tm.sql(t, `UPDATE at_tasks SET created_at = now() - interval '5 minutes' WHERE conversation_id = $1 AND id = $2`, tm.thread.ID, gate.ID)
	tm.watch()
	if n := tm.notes(t, "review_stuck"); n != 0 {
		t.Fatalf("review noted too early: %d", n)
	}
	// The reviewer claimed it and runs a turn, but in another thread: still stuck here.
	tm.sql(t, `UPDATE at_tasks SET claimed_by = 'dev-1', created_at = now() - interval '31 minutes' WHERE conversation_id = $1 AND id = $2`, tm.thread.ID, gate.ID)
	tm.sql(t, `UPDATE at_agent_sessions SET in_turn = true, thread_id = NULL WHERE id = $1`, tm.dev.session)
	tm.watch()
	note := tm.lead.expectSend("审查卡住提醒")
	if !strings.Contains(note.Text, "任务 t1 停在 review") || !strings.Contains(note.Text, gate.ID) {
		t.Fatalf("stuck review note %q", note.Text)
	}
	tm.watch()
	if n := tm.notes(t, "review_stuck"); n != 1 {
		t.Fatalf("stuck review notes = %d, want 1", n)
	}
}
