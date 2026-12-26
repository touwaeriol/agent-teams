package engine_test

import (
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// What the observer's sessions do differently is theirs alone: these run a check beside the
// ordinary work and watch the work.

// TestOrdinaryRunBesideObserver: a lead's sub-agent keeps its tools and directory, shows what it does,
// says in the task's chat that it crashed, goes on where it was, and reports its failure to the lead.
func TestOrdinaryRunBesideObserver(t *testing.T) {
	g := startGoalTeam(t, nil)
	g.started(t)
	var cwd string
	if err := g.w.e.Core.Pool.Gorm(g.w.ctx).Raw(`SELECT cwd FROM at_agent_sessions WHERE id = $1`, g.dev.session).Row().Scan(&cwd); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(cwd, "projects/"+g.projectID+"/threads/1/agent/a1") {
		t.Fatalf("the run works in %q", cwd)
	}
	g.dev.mustCall("report_progress", map[string]any{"text": "写了一半"})
	acts := func() int {
		return g.count(t, `SELECT count(*) FROM at_events WHERE type = 'activity' AND thread_id = $1`, g.thread.ID)
	}
	before := acts()
	g.dev.event("text", func(ev *protocol.SessionEvent) { ev.Text, ev.Final = ptr("先看代码"), ptr(true) })
	eventually(t, "the run's activity", func() bool { return acts() > before })

	said := g.count(t, `SELECT count(*) FROM at_messages`)
	g.turnRunning(t, g.dev)
	crash(g.dev)
	open, _ := waitOpen(t, g.n, `"session_id":"`+g.dev.session+`"`)
	if open.Resume == nil || open.FirstMessage == nil || !strings.Contains(open.FirstMessage.Text, "你上一个回合被打断了") {
		t.Fatalf("reopened with %+v resume %+v", open.FirstMessage, open.Resume)
	}
	var tools []string
	for _, p := range open.PlatformTools {
		tools = append(tools, p.Name)
	}
	if !containsAll(strings.Join(tools, " "), []string{"report_result", "report_progress", "ask_lead", "ask_user", "schedule_create"}) || len(tools) > len(orchestrator.RunTools) {
		t.Fatalf("the run's tools %v", tools)
	}
	if n := g.count(t, `SELECT count(*) FROM at_messages`); n <= said {
		t.Fatal("the crash is not in the chat")
	}
	g.dev.gen = int(open.OpenGen)
	crash(g.dev) // the platform reopens a run once
	g.lead.expectSend("[Agent a1 · failed]")
	if o := g.observer(t); !o.Running {
		t.Fatalf("the check ended with the run: %+v", o.Latest)
	}
}

// TestChatBesideObserver: while a check runs, is refused by a draining node and starts over, the
// coordinator's chat has one session of its own and answers as ever.
func TestChatBesideObserver(t *testing.T) {
	g := startGoalTeam(t, func(e *engine.Engine) { e.Orch.BusyRetry = 200 * time.Millisecond })
	if did := g.check(t); did != "开始 1 个" {
		t.Fatalf("check: %q", did)
	}
	first, f := waitOpen(t, g.n, `"name":"observer"`)
	refuse(t, g.n, f.ID, protocol.ProtocolErrorCodeBusy)
	conv := g.coordinatorConv(t)
	_, coord := projectChat(t, g.team, conv, map[string]any{"content": "进展如何"}, map[string]any{"content": "补充一句"})
	again, _ := waitOpen(t, g.n, `"name":"observer"`)
	if again.OpenGen <= first.OpenGen || again.FirstMessage == nil || again.FirstMessage.Text != first.FirstMessage.Text {
		t.Fatalf("after the refusal %+v", again)
	}
	a := &fakeAgent{t: t, w: g.w, node: g.n, session: string(again.SessionID), gen: int(again.OpenGen), events: coord.events}
	a.opened(again)
	g.reportCheck(a, issueOf("uncovered", "serious", "没有人做支付", nil))
	g.ended(t, core.CheckCompleted, "")
	coord.event("text", func(ev *protocol.SessionEvent) { ev.Text, ev.Final = ptr("都在推进"), ptr(true) })
	coord.turnEnded(1000, 200000)
	var texts []string
	eventually(t, "the coordinator's answer", func() bool {
		texts = nil
		if err := g.w.e.Core.Pool.Gorm(g.w.ctx).Raw(`SELECT content FROM at_messages WHERE conversation_id = $1 ORDER BY id`, conv).Scan(&texts).Error; err != nil {
			t.Fatal(err)
		}
		return strings.Contains(strings.Join(texts, "|"), "都在推进")
	})
	if all := strings.Join(texts, "|"); strings.Contains(all, "支付") || strings.Contains(all, "观察员") {
		t.Fatalf("the check is in the chat: %q", all)
	}
	if n := g.count(t, `SELECT count(*) FROM at_agent_sessions s JOIN at_employees e ON e.id = s.employee_id WHERE e.tier = 'coordinator'`); n != 1 {
		t.Fatalf("%d coordinator sessions", n)
	}
}
