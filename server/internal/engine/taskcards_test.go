package engine_test

import (
	"encoding/json"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// cardsByText lists the thread's question cards (every status) by their text.
func (tm *team) cardsByText(t *testing.T) map[string]core.QuestionView {
	t.Helper()
	var list []core.QuestionView
	tm.b.must(200, "GET", "/api/conversations/"+tm.thread.ID+"/questions?status=all", nil, &list)
	out := map[string]core.QuestionView{}
	for _, q := range list {
		out[q.Text] = q
	}
	return out
}

// TestTaskEndClosesMemberCards: a member's ask_user card of a task that gets cancelled closes
// by itself ("任务已结束，卡片自动关闭"), the member's waiting call returns with that note, and
// the lead's finish is no longer held by the card.
func TestTaskEndClosesMemberCards(t *testing.T) {
	tm := startTeam(t)
	ask := tm.dev.startCall("ask_user", `{"question":"测试库用哪个？"}`)
	tm.dev.noResult(ask)
	if q := tm.cardsByText(t)["测试库用哪个？"]; q.Status != "open" || q.TaskID == nil || *q.TaskID != "t1" {
		t.Fatalf("card %+v", q)
	}
	tm.lead.mustCall("cancel_task", map[string]any{"task_id": "t1", "reason": "不做了"})
	res := tm.dev.result(ask)
	var out protocol.AskUserResult
	_ = json.Unmarshal(*res.Structured, &out)
	if !res.Ok || !strings.Contains(text(res), "任务已结束") || out.Answer == nil || *out.Answer != "任务已结束，卡片自动关闭" {
		t.Fatalf("released call %+v %+v", res, out)
	}
	q := tm.cardsByText(t)["测试库用哪个？"]
	if q.Status != "cancelled" || q.Answer == nil || *q.Answer != "任务已结束，卡片自动关闭" || q.DecidedBy != "task:ended" {
		t.Fatalf("closed card %+v", q)
	}
	tm.lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}})
	if res := tm.lead.call("finish", map[string]string{"summary": "不做了"}); !res.Ok {
		t.Fatalf("finish held by the ended task's card: %s", text(res))
	}
}

// TestEndedTaskCardDoesNotHoldFinish: a card left open on a task that has already ended (cards
// from before the automatic close) does not count as waiting on the user.
func TestEndedTaskCardDoesNotHoldFinish(t *testing.T) {
	tm := startTeam(t)
	tm.dev.startCall("ask_user", `{"question":"还要吗？"}`)
	eventually(t, "card", func() bool { return tm.cardsByText(t)["还要吗？"].Status == "open" })
	waiting := func() int {
		n, err := core.ThreadQuestionsWaiting(tm.w.ctx, tm.w.e.Core.Pool, tm.thread.ID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := waiting(); n != 1 {
		t.Fatalf("waiting %d, want 1", n)
	}
	err := tm.w.e.Core.InTx(tm.w.ctx, func(tx *core.Tx) error {
		return tx.Gorm(tm.w.ctx).Table("at_tasks").Where("conversation_id = ? AND id = 't1'", tm.thread.ID).
			Update("status", "cancelled").Error
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := waiting(); n != 0 {
		t.Fatalf("waiting %d after the task ended, want 0", n)
	}
}

// TestLeadClosesMemberCard: the user answers a member's card in the chat; the lead closes it
// with close_question and the answer reaches the member's waiting call.
func TestLeadClosesMemberCard(t *testing.T) {
	tm := startTeam(t)
	ask := tm.dev.startCall("ask_user", `{"question":"测试库用哪个？"}`)
	tm.dev.noResult(ask)
	q := tm.cardsByText(t)["测试库用哪个？"]
	res := tm.lead.mustCall("close_question", map[string]any{"question_id": q.ID, "answer": "用 PG 17"})
	if !strings.Contains(text(res), "dev-1") {
		t.Fatalf("close result %q", text(res))
	}
	if r := tm.dev.result(ask); !r.Ok || text(r) != "用 PG 17" {
		t.Fatalf("member call %+v", r)
	}
	q = tm.cardsByText(t)["测试库用哪个？"]
	if q.Status != "answered" || q.Detail["answered_in_chat"] != true || q.DecidedBy != "employee:lead-1" {
		t.Fatalf("closed card %+v", q)
	}
	if r := tm.dev.call("close_question", map[string]any{"question_id": q.ID}); r.Ok {
		t.Fatal("closed twice")
	}
}

// TestTaskEndDeniesPermissionCard: a permission request still open when its task is cancelled
// is denied with the note, so the member's waiting turn goes on.
func TestTaskEndDeniesPermissionCard(t *testing.T) {
	tm := startTeam(t)
	askApproval(tm.dev, "ap_end", "make deploy")
	qid := leadRequest(t, tm.lead, "make deploy")
	tm.lead.mustCall("cancel_task", map[string]any{"task_id": "t1", "reason": "不做了"})
	r := waitResolve(t, tm.w, tm.dev, "ap_end")
	if r.Decision != "deny" || r.DecidedBy != "policy:rule:task-ended" || r.Message == nil || *r.Message != "任务已结束，卡片自动关闭" {
		t.Fatalf("resolve %+v", r)
	}
	if c := tm.card(t, qid); c.Status != "answered" || c.DecidedBy != "task:ended" {
		t.Fatalf("card %+v", c)
	}
}

// TestTaskEndFailsServerGitCall: a server_git_access call still waiting on the user's yes when
// its task ends fails (nothing was installed) instead of reporting success.
func TestTaskEndFailsServerGitCall(t *testing.T) {
	tm := startTeam(t)
	fake := &fakeServerGit{}
	tm.w.e.Tools.ServerGit = fake
	call := tm.dev.startCall("server_git_access", `{"server":"web","repo":"private","minutes":10}`)
	tm.dev.noResult(call)
	eventually(t, "server_git card", func() bool {
		for _, q := range tm.cardsByText(t) {
			if q.Detail["server_git"] != nil && q.Status == "open" {
				return true
			}
		}
		return false
	})
	tm.lead.mustCall("cancel_task", map[string]any{"task_id": "t1", "reason": "不做了"})
	if res := tm.dev.result(call); res.Ok || !strings.Contains(text(res), "任务已结束") {
		t.Fatalf("server_git call %+v", res)
	}
	if len(fake.granted()) != 0 {
		t.Fatal("installed after the task ended")
	}
}

// TestCleanEndedTaskCardsIdempotent: historical cards left open on ended tasks (done/failed/cancelled)
// are closed with the exact same note/status/decided_by as closeTaskCards, while cards of active
// tasks and lead cards stay open; running the cleanup a second time is a no-op.
func TestCleanEndedTaskCardsIdempotent(t *testing.T) {
	tm := startTeam(t)
	tm.dev.startCall("ask_user", `{"question":"旧取消任务的问题？"}`)
	eventually(t, "legacy card open", func() bool { return tm.cardsByText(t)["旧取消任务的问题？"].Status == "open" })

	// Simulate pre-#86 legacy state: t1 ended (cancelled) without closing its open card.
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Table("at_tasks").
		Where("conversation_id = ? AND id = 't1'", tm.thread.ID).
		Updates(map[string]any{"status": "cancelled", "finished_at": tm.thread.CreatedAt}).Error; err != nil {
		t.Fatal(err)
	}

	// Open a second running task on dev-1 with an open blocking card, plus a lead card (no task_id).
	tm.lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "active t2", "main": "做"})
	brief := tm.dev.expectSend("[Task t2")
	tm.dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{
		SessionID: protocol.SessionID(tm.dev.session), MsgID: brief.MsgID,
	})
	eventually(t, "t2 running", func() bool {
		t2, err := core.TaskByID(tm.w.ctx, tm.w.e.Core.Pool, tm.thread.ID, "t2")
		return err == nil && t2.Status == "running"
	})
	tm.dev.startCall("ask_user", `{"question":"进行中任务的问题？"}`)
	tm.lead.mustCall("ask_user", map[string]any{"question": "组长的问题？"})
	eventually(t, "active cards open", func() bool {
		cards := tm.cardsByText(t)
		return cards["进行中任务的问题？"].Status == "open" && cards["组长的问题？"].Status == "open"
	})

	tm.w.e.Tools.CleanEndedTaskCards(tm.w.ctx)

	cards1 := tm.cardsByText(t)
	closed1 := cards1["旧取消任务的问题？"]
	if closed1.Status != "cancelled" || closed1.Answer == nil || *closed1.Answer != "任务已结束，卡片自动关闭" || closed1.DecidedBy != "task:ended" || closed1.AnsweredAt == nil {
		t.Fatalf("legacy card after 1st cleanup: %+v", closed1)
	}
	if cards1["进行中任务的问题？"].Status != "open" {
		t.Fatalf("running task card closed: %+v", cards1["进行中任务的问题？"])
	}
	if cards1["组长的问题？"].Status != "open" {
		t.Fatalf("lead card closed: %+v", cards1["组长的问题？"])
	}

	// Run a second time: idempotent.
	tm.w.e.Tools.CleanEndedTaskCards(tm.w.ctx)
	cards2 := tm.cardsByText(t)
	closed2 := cards2["旧取消任务的问题？"]
	if closed2.Status != "cancelled" || !closed2.AnsweredAt.Equal(*closed1.AnsweredAt) {
		t.Fatalf("legacy card changed on 2nd cleanup: %+v vs %+v", closed2, closed1)
	}
	if cards2["进行中任务的问题？"].Status != "open" || cards2["组长的问题？"].Status != "open" {
		t.Fatalf("open cards changed on 2nd cleanup: %+v", cards2)
	}
}
