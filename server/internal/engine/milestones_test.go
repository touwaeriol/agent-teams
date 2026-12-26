package engine_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func (tm *team) milestones(t *testing.T) core.MilestoneList {
	t.Helper()
	var l core.MilestoneList
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/milestones", nil, &l)
	return l
}

func (tm *team) renameMilestone(t *testing.T, id, title string) {
	t.Helper()
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID+"/milestones/"+id, map[string]any{"title": title}, nil)
}

// sends counts the messages sent to the session.
func (tm *team) sends(t *testing.T, a *fakeAgent) int {
	t.Helper()
	return tm.count(t, `SELECT count(*) FROM at_node_commands WHERE type = 'session.send' AND session_id = $1`, a.session)
}

func (tm *team) userSays(t *testing.T, conv, content string) {
	t.Helper()
	tm.b.must(202, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": content}, nil)
}

// draftMilestones has the coordinator split the goal.
func draftMilestones(t *testing.T) (*team, *fakeAgent, string) {
	t.Helper()
	return draftMilestonesIn(t, startTeam(t))
}

// draftMilestonesIn is draftMilestones in a team started by the caller.
func draftMilestonesIn(t *testing.T, tm *team) (*team, *fakeAgent, string) {
	t.Helper()
	conv := tm.coordinatorConv(t)
	_, coord := projectChat(t, tm, conv, map[string]any{"content": "拆一下里程碑"})
	coord.mustCall("update_milestones", map[string]any{"milestones": []map[string]any{{"title": "登录", "done_when": "能登录"}, {"title": "支付"}}})
	return tm, coord, conv
}

// TestConfirmingMilestonesWakes: confirming the draft wakes the coordinator with the list as the user
// saved it, as a platform event and not the user's words; a later save only waits for its next message.
func TestConfirmingMilestonesWakes(t *testing.T) {
	tm, coord, conv := draftMilestones(t)
	path, l := "/api/projects/"+tm.projectID+"/milestones", tm.milestones(t)
	tm.b.must(200, "PUT", path, map[string]any{"rev": l.Rev, "items": []map[string]any{{"id": l.Items[1].ID, "title": "收款"}}}, &l)
	got := coord.expectSend("用户在项目页确认了里程碑")
	if !strings.Contains(got.Text, "1. "+l.Items[0].ID+" [todo] 收款") || strings.Contains(got.Text, "登录") {
		t.Fatalf("woken with %q", got.Text)
	}
	if m := newestEvent(t, tm.w, conv, "（平台）用户在项目页确认了里程碑", core.EventNotice); m.To != "coordinator" {
		t.Fatalf("recorded for %q", m.To)
	}
	before := tm.sends(t, coord)
	tm.b.must(200, "PUT", path, map[string]any{"rev": l.Rev, "items": []map[string]any{{"id": l.Items[0].ID, "title": "收款"}, {"title": "上线"}}}, nil)
	if n := tm.sends(t, coord); n != before {
		t.Fatalf("a later save woke the coordinator (%d messages, had %d)", n, before)
	}
}

// TestRenamedMilestonesReachTheCoordinator: a rename wakes nobody; it goes along with every message
// until one arrives, then with none; update_milestones before that changes nothing and shows the
// list, once.
func TestRenamedMilestonesReachTheCoordinator(t *testing.T) {
	tm, coord, conv := draftMilestones(t)
	l := tm.milestones(t)
	login, before := l.Items[0].ID, tm.sends(t, coord)
	tm.renameMilestone(t, login, "登录注册")
	tm.renameMilestone(t, login, "账号")
	if n := tm.sends(t, coord); n != before {
		t.Fatalf("a rename woke the coordinator (%d messages, had %d)", n, before)
	}
	tm.b.must(422, "PATCH", "/api/projects/"+tm.projectID+"/milestones/"+login, map[string]any{"title": "支付"}, nil)

	old := map[string]any{"milestones": []map[string]any{{"id": login, "title": "登录"}, {"title": "支付"}}}
	res := coord.call("update_milestones", old)
	if res.Ok || !strings.Contains(text(res), "[todo] 账号") {
		t.Fatalf("wrote over an unseen rename: %v %q", res.Ok, text(res))
	}
	if tm.milestones(t).Items[0].Title != "账号" {
		t.Fatal("the user's title is gone")
	}
	coord.mustCall("update_milestones", map[string]any{"milestones": []map[string]any{{"id": login, "title": "账号", "status": "doing"}, {"title": "支付"}}})

	tm.renameMilestone(t, login, "账号体系")
	tm.userSays(t, conv, "第一句")
	tm.userSays(t, conv, "第二句") // the first has not arrived: it is carried again
	if got := coord.expectSend("第一句"); !strings.Contains(got.Text, "[doing] 账号体系") {
		t.Fatalf("not carried: %q", got.Text)
	}
	second := coord.expectSend("第二句")
	if !strings.Contains(second.Text, "[doing] 账号体系") {
		t.Fatalf("lost with an undelivered message: %q", second.Text)
	}
	eventually(t, "the second message arrives", func() bool {
		return tm.count(t, `SELECT count(*) FROM at_messages WHERE meta->>'msg_id' = $1 AND delivered_at IS NOT NULL`, string(second.MsgID)) == 1
	})
	tm.userSays(t, conv, "第三句")
	if got := coord.expectSend("第三句"); strings.Contains(got.Text, "账号体系") {
		t.Fatalf("told twice: %q", got.Text)
	}
	coord.mustCall("update_milestones", map[string]any{"milestones": []map[string]any{{"id": login, "title": "账号体系"}, {"title": "支付"}}})
}

// TestConfirmedByTheUsersWord: confirmed=true turns the draft into the agreed list with a line in the
// chat, wakes nobody and is not taken back; without it the list stays a draft.
func TestConfirmedByTheUsersWord(t *testing.T) {
	tm, coord, conv := draftMilestones(t)
	list := []map[string]any{{"title": "登录"}, {"title": "支付"}}
	coord.mustCall("update_milestones", map[string]any{"milestones": list, "confirmed": false})
	if s := tm.milestones(t).State; s != "draft" {
		t.Fatalf("not confirmed yet: %s", s)
	}
	before, signals := tm.sends(t, coord), tm.waitingSignals(t)
	for _, confirmed := range []bool{true, true, false} {
		coord.mustCall("update_milestones", map[string]any{"milestones": list, "confirmed": confirmed})
	}
	if s := tm.milestones(t).State; s != "ready" {
		t.Fatalf("state %s", s)
	}
	eventually(t, "the waiting draft is gone", func() bool { return tm.waitingSignals(t) > signals })
	notes := 0
	for _, m := range threadMessages(t, tm, conv) {
		if m.Content == "按你在对话里说的，确认了里程碑" {
			notes++
		}
	}
	if n := tm.sends(t, coord); notes != 1 || n != before {
		t.Fatalf("%d notes, %d messages to the coordinator (had %d)", notes, n, before)
	}
}

// TestConcurrentMilestoneSaves: of two saves made from the same rev one is stored, the other refused.
func TestConcurrentMilestoneSaves(t *testing.T) {
	tm, _, _ := draftMilestones(t)
	l := tm.milestones(t)
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i, title := range []string{"甲", "乙"} {
		wg.Go(func() {
			codes[i], _ = tm.b.do("PUT", "/api/projects/"+tm.projectID+"/milestones", map[string]any{"rev": l.Rev, "items": []map[string]any{{"title": title}}})
		})
	}
	wg.Wait()
	if codes[0]+codes[1] != http.StatusOK+http.StatusConflict || len(tm.milestones(t).Items) != 1 {
		t.Fatalf("codes %v, stored %+v", codes, tm.milestones(t).Items)
	}
}

// TestCoordinatorPromptHasGoal: the project's goal opens the coordinator's session with it.
func TestCoordinatorPromptHasGoal(t *testing.T) {
	tm := startTeam(t)
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"goal": "做一个商城"}, nil)
	tm.userSays(t, tm.coordinatorConv(t), "开始吧")
	_, open := expectOpen(t, tm.w, tm.n, "coordinator")
	if sys := *open.Claude.SystemAppend; !strings.Contains(sys, "## Project goal (written by the user)\n做一个商城") || strings.Contains(sys, "## Milestones") {
		t.Fatalf("prompt %q", sys)
	}
}

// TestUpgradeGivesTheCoordinatorNewTools: a coordinator session opened before the platform had a tool
// is reopened, resuming its conversation, by the next message that finds it idle; not in a turn, and
// only once.
func TestUpgradeGivesTheCoordinatorNewTools(t *testing.T) {
	tm := startTeam(t)
	conv := tm.coordinatorConv(t)
	_, coord := projectChat(t, tm, conv, map[string]any{"content": "你好"})
	old := func(inTurn bool) {
		eventually(t, "the session as an older platform opened it", func() bool {
			_, err := store.Exec(tm.w.ctx, tm.w.e.Core.Pool, `UPDATE at_agent_sessions SET state = 'parked', in_turn = $2,
				controls = controls - 'tools', init = jsonb_set(init, '{tools}', (init->'tools') - 'mcp__platform__update_milestones') WHERE id = $1`, coord.session, inTurn)
			return err == nil
		})
	}
	old(true)
	tm.userSays(t, conv, "回合中")
	sent := coord.expectSend("回合中")
	coord.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: sent.SessionID, MsgID: sent.MsgID})

	old(false)
	tm.userSays(t, conv, "整理里程碑")
	again, open := expectOpen(t, tm.w, tm.n, "coordinator")
	if again.session != coord.session || again.gen != coord.gen+1 || open.Resume == nil || !strings.Contains(open.FirstMessage.Text, "整理里程碑") {
		t.Fatalf("reopened as %s gen %d, resume %v, first %q", again.session, again.gen, open.Resume, open.FirstMessage.Text)
	}
	again.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: open.SessionID, MsgID: open.FirstMessage.MsgID})
	again.mustCall("update_milestones", map[string]any{"milestones": []map[string]any{{"title": "登录"}}})

	// A runtime that still does not report the tool: no message reopens the session again.
	eventually(t, "a report without the tool", func() bool {
		_, err := store.Exec(tm.w.ctx, tm.w.e.Core.Pool, `UPDATE at_agent_sessions SET state = 'parked',
			init = jsonb_set(init, '{tools}', (init->'tools') - 'mcp__platform__update_milestones') WHERE id = $1`, coord.session)
		return err == nil
	})
	for _, line := range []string{"第一句", "第二句", "第三句"} {
		tm.userSays(t, conv, line)
		got := again.expectSend(line)
		again.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: got.SessionID, MsgID: got.MsgID})
	}
	if n := tm.count(t, `SELECT count(*) FROM at_node_commands WHERE type = 'session.open' AND session_id = $1`, coord.session); n != 2 {
		t.Fatalf("opened %d times, want the first and one reopen", n)
	}
}
