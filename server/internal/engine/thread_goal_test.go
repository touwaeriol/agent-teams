package engine_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

const goalNote = "（平台）用户改了任务目标"

// aim has the user change what the thread is for.
func (tm *team) aim(t *testing.T, threadID, goal string) core.ThreadView {
	t.Helper()
	var v core.ThreadView
	tm.b.must(200, "PATCH", "/api/threads/"+threadID, map[string]any{"goal": goal}, &v)
	return v
}

func (tm *team) goalNotes(t *testing.T, threadID string) int {
	t.Helper()
	return tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = $1 AND starts_with(content, $2)`, threadID, goalNote)
}

func setStatus(t *testing.T, tm *team, status string) {
	t.Helper()
	tm.sql(t, `UPDATE at_threads SET status = $2 WHERE id = $1`, tm.thread.ID, status)
}

// TestGoalChangeTellsLead: in every status in which its lead works, a goal that says something else
// wakes the lead once with the new goal and the old one; one that says the same tells nobody.
func TestGoalChangeTellsLead(t *testing.T) {
	tm := startTeam(t)
	id := tm.thread.ID
	before := tm.sends(t, tm.lead)
	tm.aim(t, id, " Work ") // its title: what the thread is for already
	if n := tm.sends(t, tm.lead); n != before || tm.goalNotes(t, id) != 0 {
		t.Fatalf("told of a goal that says the same (%d messages, had %d)", n, before)
	}
	old := "Work"
	for i, status := range []string{"running", "waiting", "review"} {
		setStatus(t, tm, status)
		goal := "只查原因 " + status
		if v := tm.aim(t, id, "  只查原因\n"+status+" "); v.Goal != goal || v.Status != status {
			t.Fatalf("goal %q, status %s, want %q %s", v.Goal, v.Status, goal, status)
		}
		got := tm.lead.expectSend("新目标：" + goal)
		if !containsAll(got.Text, []string{goalNote, "原目标：" + old + "\n", "正在跑的子代理", "ask_user"}) || strings.Count(got.Text, goalNote) != 1 {
			t.Fatalf("%s: told %q", status, got.Text)
		}
		tm.aim(t, id, goal)
		if n := tm.goalNotes(t, id); n != i+1 {
			t.Fatalf("%s: %d notes, want %d", status, n, i+1)
		}
		old = goal
	}
	if m := newestEvent(t, tm.w, id, goalNote, core.EventNotice); m.To != "lead-1" || m.Event.Title != "用户改了任务目标" {
		t.Fatalf("recorded %+v", m)
	}
	setStatus(t, tm, "running")
	if v := tm.aim(t, id, ""); v.Goal != "Work" {
		t.Fatalf("cleared goal %q", v.Goal)
	}
	if got := tm.lead.expectSend("恢复用任务标题"); !containsAll(got.Text, []string{"新目标：Work（", "原目标：" + old}) {
		t.Fatalf("told %q", got.Text)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_audit_log WHERE action = 'thread_goal' AND target_id = $1`, id); n != 5 {
		t.Fatalf("%d audit rows, want 5", n)
	}
}

// TestGoalChangedWhilePaused: a paused thread stays paused and its lead is not woken; the lead learns
// the goal with every message until one arrives, then no more. A goal changed back is no news.
func TestGoalChangedWhilePaused(t *testing.T) {
	tm := startTeam(t)
	id := tm.thread.ID
	tm.b.must(200, "PATCH", "/api/threads/"+id, map[string]any{"status": "paused"}, nil)
	before := tm.sends(t, tm.lead)
	tm.aim(t, id, "一")
	if v := tm.aim(t, id, "二"); v.Status != "paused" {
		t.Fatalf("status %s", v.Status)
	}
	if n := tm.sends(t, tm.lead); n != before || tm.goalNotes(t, id) != 2 {
		t.Fatalf("%d messages to a paused lead (had %d), %d notes in the chat, want 2", n, before, tm.goalNotes(t, id))
	}
	tm.b.must(200, "PATCH", "/api/threads/"+id, map[string]any{"status": "running"}, nil)
	tm.userSays(t, id, "继续甲")
	tm.userSays(t, id, "继续乙") // the first has not arrived: it is carried again
	tm.lead.expectSend("继续甲")
	second := tm.lead.expectSend("继续乙")
	if !containsAll(second.Text, []string{"新目标：二\n", "原目标：Work\n"}) || strings.Contains(second.Text, "新目标：一") {
		t.Fatalf("carried %q", second.Text)
	}
	eventually(t, "the message arrives", func() bool {
		return tm.count(t, `SELECT count(*) FROM at_messages WHERE meta->>'msg_id' = $1 AND delivered_at IS NOT NULL`, string(second.MsgID)) == 1
	})
	tm.userSays(t, id, "继续丙")
	if got := tm.lead.expectSend("继续丙"); strings.Contains(got.Text, goalNote) {
		t.Fatalf("told twice: %q", got.Text)
	}
	tm.b.must(200, "PATCH", "/api/threads/"+id, map[string]any{"status": "paused"}, nil)
	tm.aim(t, id, "三")
	tm.aim(t, id, "二")
	tm.userSays(t, id, "继续丁")
	if got := tm.lead.expectSend("继续丁"); strings.Contains(got.Text, goalNote) {
		t.Fatalf("told of a goal changed back: %q", got.Text)
	}
}

// delivered waits until the message has arrived.
func (tm *team) delivered(t *testing.T, id protocol.MsgID) {
	t.Helper()
	eventually(t, "the message arrives", func() bool {
		return tm.count(t, `SELECT count(*) FROM at_messages WHERE meta->>'msg_id' = $1 AND delivered_at IS NOT NULL`, string(id)) == 1
	})
}

func (tm *team) pause(t *testing.T, on bool) {
	t.Helper()
	tm.b.must(200, "PATCH", "/api/threads/"+tm.thread.ID, map[string]any{"status": map[bool]string{true: "paused", false: "running"}[on]}, nil)
}

// told checks that text has one note, from old to now.
func told(t *testing.T, text, now, old string) {
	t.Helper()
	t.Logf("the lead gets:\n%s", text)
	if strings.Count(text, goalNote) != 1 || !strings.Contains(text, "新目标："+now) || !strings.Contains(text, "原目标："+old+"\n") {
		t.Fatalf("want one note, %s to %s: %q", old, now, text)
	}
}

// TestGoalChangedBackOnTheWay: changed back while the message that told of the change is on its way,
// the goal is told again, until that arrives.
func TestGoalChangedBackOnTheWay(t *testing.T) {
	tm := startTeam(t)
	id := tm.thread.ID
	tm.pause(t, true)
	tm.aim(t, id, "甲")
	tm.userSays(t, id, "消息一")
	tm.aim(t, id, "")
	tm.userSays(t, id, "消息二")
	tm.userSays(t, id, "消息三")
	told(t, tm.lead.expectSend("消息一").Text, "甲\n", "Work")
	told(t, tm.lead.expectSend("消息二").Text, "Work（", "甲")
	third := tm.lead.expectSend("消息三")
	told(t, third.Text, "Work（", "甲")
	tm.delivered(t, third.MsgID)
	tm.userSays(t, id, "消息四")
	if got := tm.lead.expectSend("消息四"); strings.Contains(got.Text, goalNote) {
		t.Fatalf("told after it arrived: %q", got.Text)
	}
}

// TestGoalChangedAfterPause: a change made while paused and one made after it are one note, from the
// goal the lead knows; changed back to that, there is none and nobody is woken.
func TestGoalChangedAfterPause(t *testing.T) {
	tm := startTeam(t)
	id := tm.thread.ID
	before := tm.sends(t, tm.lead)
	tm.pause(t, true)
	tm.aim(t, id, "甲")
	tm.pause(t, false)
	tm.aim(t, id, "")
	if n := tm.sends(t, tm.lead); n != before {
		t.Fatalf("woken for a goal changed back (%d messages, had %d)", n, before)
	}
	tm.userSays(t, id, "继续")
	if got := tm.lead.expectSend("继续"); strings.Contains(got.Text, goalNote) {
		t.Fatalf("told of a goal changed back: %q", got.Text)
	}
	tm.pause(t, true)
	tm.aim(t, id, "甲")
	tm.pause(t, false)
	tm.aim(t, id, "乙")
	got := tm.lead.expectSend("新目标：乙")
	told(t, got.Text, "乙\n", "Work")
	tm.delivered(t, got.MsgID)
	tm.aim(t, id, "丙")
	told(t, tm.lead.expectSend("新目标：丙").Text, "丙\n", "乙")
}

// TestGoalChangedWhileQueued: a queued thread does not start for it; when it starts, its lead has the
// goal in its prompt and the change with its brief. Sub-agents are not told.
func TestGoalChangedWhileQueued(t *testing.T) {
	tm := startTeam(t)
	var settings map[string]any
	tm.b.must(200, "GET", "/api/admin/settings", nil, &settings)
	settings["max_running_threads"] = 1
	tm.b.must(200, "PUT", "/api/admin/settings", settings, nil)
	var next core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "Next", "brief": "later"}, &next)
	if v := tm.aim(t, next.ID, "先出方案"); v.Status != "queued" {
		t.Fatalf("status %s", v.Status)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_agent_sessions WHERE thread_id = $1`, next.ID); n != 0 {
		t.Fatalf("%d sessions opened for a queued thread", n)
	}
	settings["max_running_threads"] = 0
	tm.b.must(200, "PUT", "/api/admin/settings", settings, nil)
	tm.w.e.Orch.StartAllQueued(tm.w.ctx)
	lead, open := expectOpen(t, tm.w, tm.n, "lead-2")
	if !containsAll(open.FirstMessage.Text, []string{"later", "新目标：先出方案\n", "原目标：Next\n"}) {
		t.Fatalf("briefed %q", open.FirstMessage.Text)
	}
	if !strings.Contains(*open.Claude.SystemAppend, "## Thread goal") || !strings.Contains(*open.Claude.SystemAppend, "\n先出方案\n") {
		t.Fatal("the lead's prompt lacks the goal")
	}
	lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "x"})
	if _, run := expectOpen(t, tm.w, tm.n, "a1"); strings.Contains(*run.Claude.SystemAppend, "## Thread goal") {
		t.Fatal("a sub-agent's prompt has the thread's goal")
	}
}

// TestGoalOfEndedThread: an ended thread's goal is refused and stays.
func TestGoalOfEndedThread(t *testing.T) {
	tm := startTeam(t)
	for _, status := range []string{"done", "failed", "archived"} {
		setStatus(t, tm, status)
		code, raw := tm.b.do("PATCH", "/api/threads/"+tm.thread.ID, map[string]any{"goal": "晚了"})
		if code != 409 || !strings.Contains(string(raw), `"bad_state"`) {
			t.Fatalf("%s: %d %s", status, code, raw)
		}
	}
	if n := tm.count(t, `SELECT count(*) FROM at_threads WHERE id = $1 AND goal = ''`, tm.thread.ID); n != 1 || tm.goalNotes(t, tm.thread.ID) != 0 {
		t.Fatal("an ended thread's goal changed")
	}
}

// TestGoalChangesAtOnce: the same change made several times at once is told once; different ones each
// name the goal that really was before.
func TestGoalChangesAtOnce(t *testing.T) {
	tm := startTeam(t)
	atOnce := func(goal func(i int) string) {
		var wg sync.WaitGroup
		for i := range 6 {
			wg.Go(func() {
				if code, raw := tm.b.do("PATCH", "/api/threads/"+tm.thread.ID, map[string]any{"goal": goal(i)}); code != 200 {
					t.Errorf("HTTP %d %s", code, raw)
				}
			})
		}
		wg.Wait()
	}
	atOnce(func(int) string { return "起点" })
	if n := tm.goalNotes(t, tm.thread.ID); n != 1 {
		t.Fatalf("one change told %d times", n)
	}
	atOnce(func(i int) string { return fmt.Sprint("目标", i) })
	var notes []string
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Raw(`SELECT content FROM at_messages WHERE conversation_id = ? AND starts_with(content, ?) ORDER BY id`,
		tm.thread.ID, goalNote).Scan(&notes).Error; err != nil || len(notes) != 7 {
		t.Fatalf("%d notes %v", len(notes), err)
	}
	was := "Work"
	for _, n := range notes {
		if !strings.Contains(n, "原目标："+was+"\n") {
			t.Fatalf("after %q: %q", was, n)
		}
		_, rest, _ := strings.Cut(n, "新目标：")
		was, _, _ = strings.Cut(rest, "\n")
	}
}

// TestGoalChangedWithoutNode: with no node left to run the lead the goal is saved all the same, and
// the lead learns it when it works again.
func TestGoalChangedWithoutNode(t *testing.T) {
	tm := startTeam(t)
	var nodes []struct{ ID string }
	tm.b.must(200, "GET", "/api/nodes", nil, &nodes)
	for _, n := range nodes {
		tm.b.must(204, "DELETE", "/api/nodes/"+n.ID, nil, nil)
	}
	if v := tm.aim(t, tm.thread.ID, "换个方向"); v.Goal != "换个方向" || tm.goalNotes(t, tm.thread.ID) != 1 {
		t.Fatalf("goal %q, %d notes", v.Goal, tm.goalNotes(t, tm.thread.ID))
	}
	tm.aim(t, tm.thread.ID, "再换")
	var node nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "again"}, &node)
	n := tm.w.connect(node.Token, nodetest.Options{Features: runFeatures})
	tm.userSays(t, tm.thread.ID, "继续")
	_, open := expectOpen(t, tm.w, n, "lead-1")
	told(t, open.FirstMessage.Text, "再换\n", "Work")
}

// TestGoalOfSession: a session has no goal: nobody is told.
func TestGoalOfSession(t *testing.T) {
	tm := startTeam(t)
	var s struct {
		ThreadID string `json:"thread_id"`
	}
	tm.b.must(201, "POST", "/api/sessions", map[string]any{"message": "看看", "role": "dev", "repos": []any{}}, &s)
	_, open := expectOpen(t, tm.w, tm.n, "lead-1")
	tm.aim(t, s.ThreadID, "别的")
	if n := tm.goalNotes(t, s.ThreadID); n != 0 || strings.Contains(*open.Claude.SystemAppend, "## Thread goal") {
		t.Fatalf("%d notes in a session", n)
	}
}

// TestObserverReadsChangedGoal: a thread's changed goal is what the next goal check reads, and makes
// it worth a check.
func TestObserverReadsChangedGoal(t *testing.T) {
	g := startGoalTeam(t, nil)
	a, _ := g.started(t)
	g.reportCheck(a)
	g.ended(t, core.CheckCompleted, "")
	g.aim(t, g.thread.ID, "只做退款")
	g.later(24 * time.Hour)
	var open protocol.SessionOpen
	if _, open = g.started(t); !strings.Contains(open.FirstMessage.Text, "\n目标：只做退款\n") {
		t.Fatalf("observer reads %q", open.FirstMessage.Text)
	}
}
