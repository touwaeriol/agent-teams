package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

const modelErr = "There's an issue with the selected model (claude-fable-5-2). It may not exist or you may not have access to it."

// failMemberTurn is a turn the runtime ended on its own error: the CLI's synthetic reply
// (model "<synthetic>") as the final text, then turn_ended with is_error=true.
func failMemberTurn(a *fakeAgent) {
	a.event("text", func(e *protocol.SessionEvent) {
		s, f := modelErr, true
		e.Text, e.Final = &s, &f
	})
	a.event("turn_ended", func(e *protocol.SessionEvent) {
		sub, isErr, turns, ms, model := "success", true, 1, 800, "<synthetic>"
		usage := json.RawMessage(`{"input_tokens":0,"output_tokens":0}`)
		e.ResultSubtype, e.IsError, e.NumTurns, e.DurationMS, e.Usage, e.Model = &sub, &isErr, &turns, &ms, &usage, &model
	})
}

func taskT1(t *testing.T, tm *team) core.Task {
	t.Helper()
	var row core.Task
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Where("conversation_id = ? AND id = 't1'", tm.thread.ID).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row
}

// noSend fails when a session.send to a's session containing needle arrives within 400 ms.
func noSend(t *testing.T, tm *team, a *fakeAgent, needle string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(tm.w.ctx, 400*time.Millisecond)
	defer cancel()
	if f, err := tm.n.Wait(ctx, protocol.TypeSessionSend, func(f nodetest.Frame) bool {
		return a.mine(f) && strings.Contains(string(f.Body), needle)
	}); err == nil {
		t.Fatalf("unexpected send containing %q: %s", needle, f.Body)
	}
}

// TestTurnErrorRequeuesWithoutNudges: runtime-error turns never count as "ended without
// complete_task": the lead hears once (node, model, original error), the member gets an uncounted
// notice, and the second consecutive error closes the session, returns the task to the queue and
// marks the model down on that node.
func TestTurnErrorRequeuesWithoutNudges(t *testing.T) {
	tm := startTeam(t)
	before := taskT1(t, tm)
	sess := sessionOf(t, tm.w, tm.dev.session)
	if sess.NodeID == nil {
		t.Fatal("dev session has no node")
	}

	failMemberTurn(tm.dev)
	note := tm.lead.expectSend("[Task t1 · dev-1 · 运行环境错误]")
	// The fake node reports no resolved model (Controls.Model), so the note names the configured one.
	model := "claude-opus-5-5"
	for _, want := range []string{"节点 fake · 模型 " + model, modelErr} {
		if !strings.Contains(note.Text, want) {
			t.Fatalf("lead notice lacks %q: %q", want, note.Text)
		}
	}
	notice := tm.dev.expectSend("运行环境错误")
	if strings.Contains(notice.Text, "[平台提醒] 任务 t1 还没有完成") {
		t.Fatalf("member got a counted nudge: %q", notice.Text)
	}
	if got := taskT1(t, tm); got.Nudges != 0 || got.Status != "running" {
		t.Fatalf("after 1st error turn: status=%s nudges=%d", got.Status, got.Nudges)
	}

	failMemberTurn(tm.dev)
	tm.lead.expectSend("· 已退回队列]")
	ctx, cancel := tm.w.waitCtx()
	defer cancel()
	if _, err := tm.n.Wait(ctx, protocol.TypeSessionClose, tm.dev.mine); err != nil {
		t.Fatalf("session not closed after 2nd error turn: %v", err)
	}
	failMemberTurn(tm.dev)
	// Events are acked after their transaction commits, so the rows are final here: the 3rd turn
	// lands on the closed session and is dropped (no at_usage row). Only the lead's messages are
	// sent asynchronously; the 800 ms of noSend gives them time to show up before asserting.
	if n := tm.count(t, `SELECT count(*) FROM at_usage WHERE session_id = ?`, tm.dev.session); n != 2 {
		t.Fatalf("at_usage rows of the failing session = %d, want 2 (3rd turn dropped)", n)
	}
	noSend(t, tm, tm.lead, "· 运行环境错误]")
	noSend(t, tm, tm.lead, "需要关注")

	got := taskT1(t, tm)
	if got.Nudges != 0 || got.Status == "blocked" {
		t.Fatalf("after error turns: status=%s nudges=%d", got.Status, got.Nudges)
	}
	if got.Attempt != before.Attempt+1 {
		t.Fatalf("attempt %d → %d, want +1", before.Attempt, got.Attempt)
	}
	if s := sessionOf(t, tm.w, tm.dev.session); s.State == "active" {
		t.Fatalf("failing session still active: %+v", s)
	}
	// Off the failing session: unclaimed, or reclaimed by someone who works on a fresh session.
	eventually(t, "t1 off the failing session", func() bool {
		cur := taskT1(t, tm)
		return cur.ClaimedBy == "" || tm.count(t, `SELECT count(*) FROM at_agent_sessions s JOIN at_employees e
			ON e.id = s.employee_id WHERE e.name = ? AND s.id <> ? AND s.state <> 'closed'`, cur.ClaimedBy, tm.dev.session) > 0
	})
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND content LIKE '%· 运行环境错误]%'`, tm.thread.ID); n > 1 {
		t.Fatalf("runtime-error notices recorded = %d, want 1", n)
	}

	if _, ok, err := tm.w.e.KV.Get(tm.w.ctx, "modeldown:"+*sess.NodeID+":"+model); err != nil || !ok {
		t.Fatalf("modeldown:%s:%s not set (ok=%v err=%v)", *sess.NodeID, model, ok, err)
	}
}

// TestTurnErrorThenSuccessResetsCount: a normal turn after an error turn clears the streak, and the
// usual nudge comes back starting at 1.
func TestTurnErrorThenSuccessResetsCount(t *testing.T) {
	tm := startTeam(t)
	failMemberTurn(tm.dev)
	tm.lead.expectSend("[Task t1 · dev-1 · 运行环境错误]")
	tm.dev.expectSend("运行环境错误")
	if got := taskT1(t, tm); got.Nudges != 0 {
		t.Fatalf("after error turn nudges=%d", got.Nudges)
	}

	endMemberTurn(tm.dev)
	nudge := tm.dev.expectSend("[平台提醒] 任务 t1 还没有完成")
	if strings.Contains(nudge.Text, "schedule_create") {
		t.Fatalf("expected the 1st nudge, got %q", nudge.Text)
	}
	if got := taskT1(t, tm); got.Nudges != 1 || got.Status != "running" {
		t.Fatalf("after success turn: status=%s nudges=%d", got.Status, got.Nudges)
	}
}

// TestTurnCancelledNotCounted: a turn the user or platform cancelled is neither a nudge nor a
// runtime error.
func TestTurnCancelledNotCounted(t *testing.T) {
	tm := startTeam(t)
	tm.dev.event("turn_ended", func(e *protocol.SessionEvent) {
		sub, isErr, turns, ms := "cancelled", false, 1, 10
		usage := json.RawMessage(`{"input_tokens":10,"output_tokens":5}`)
		e.ResultSubtype, e.IsError, e.NumTurns, e.DurationMS, e.Usage = &sub, &isErr, &turns, &ms, &usage
	})
	eventually(t, "turn recorded", func() bool {
		return tm.count(t, `SELECT count(*) FROM at_usage WHERE thread_id = ?`, tm.thread.ID) >= 1
	})
	noSend(t, tm, tm.dev, "[平台提醒]")
	noSend(t, tm, tm.lead, "运行环境错误")
	if got := taskT1(t, tm); got.Nudges != 0 || got.Status != "running" {
		t.Fatalf("after cancelled turn: status=%s nudges=%d", got.Status, got.Nudges)
	}
}
