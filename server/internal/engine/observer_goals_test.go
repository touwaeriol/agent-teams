package engine_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The observer's check against the goal (docs/v2/redesign.md §5), from the due check to its session
// on the node and back.

// goalTeam is a team whose project has a goal, with a clock of the whole server's (a run times out by
// the clock it started by).
type goalTeam struct {
	*team
	ahead *atomic.Int64 // how far the clock is ahead
}

// observerByHand pauses the observer's jobs: they run at the start, too, and on a busy machine late enough
// to take the check a test is about to make, or to judge the project by a clock it has moved.
func observerByHand(t *testing.T, e *engine.Engine) {
	t.Helper()
	for _, j := range e.Observer.Jobs() {
		if _, err := store.Exec(context.Background(), e.Core.Pool, `INSERT INTO at_jobs (name, kind, paused) VALUES ($1, 'builtin', TRUE)`, j.Name); err != nil {
			t.Fatal(err)
		}
	}
}

func startGoalTeam(t *testing.T, tune func(*engine.Engine)) *goalTeam {
	t.Helper()
	ahead := &atomic.Int64{}
	g := &goalTeam{ahead: ahead, team: teamIn(t, newWorldWith(t, nil, func(e *engine.Engine) {
		e.Core.Now = func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
		observerByHand(t, e)
		if tune != nil {
			tune(e)
		}
	}))}
	g.setGoal("做一个能下单的商城")
	g.sinceLongAgo(t)
	return g
}

// sinceLongAgo makes this morning's check due: the projects have been watched and had tasks for days.
func (g *goalTeam) sinceLongAgo(t *testing.T) {
	t.Helper()
	g.sql(t, `UPDATE at_projects SET observer_since = now() - interval '3 days'`)
	g.sql(t, `UPDATE at_threads SET created_at = now() - interval '3 days'`)
}

func (g *goalTeam) setGoal(goal string) {
	g.b.must(200, "PATCH", "/api/projects/"+g.projectID, map[string]any{"goal": goal}, nil)
}

func (g *goalTeam) later(d time.Duration) { g.ahead.Add(int64(d)) }

func (g *goalTeam) check(t *testing.T) string {
	t.Helper()
	did, err := g.w.e.Observer.CheckGoals(g.w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	return did
}

func (g *goalTeam) observer(t *testing.T) orchapi.Observer {
	t.Helper()
	var o orchapi.Observer
	g.b.must(200, "GET", "/api/projects/"+g.projectID+"/observer", nil, &o)
	return o
}

// started runs the due check and takes its session.
func (g *goalTeam) started(t *testing.T) (*fakeAgent, protocol.SessionOpen) {
	t.Helper()
	if did := g.check(t); did != "开始 1 个" {
		t.Fatalf("check: %q", did)
	}
	return expectOpen(t, g.w, g.n, core.ObserverHandle)
}

func issueOf(kind, severity, title string, more map[string]any) map[string]any {
	i := map[string]any{"kind": kind, "severity": severity, "title": title, "detail": "说明"}
	for k, v := range more {
		i[k] = v
	}
	return i
}

// report hands in the check's result and ends the turn.
func (g *goalTeam) reportCheck(a *fakeAgent, issues ...map[string]any) {
	if issues == nil {
		issues = []map[string]any{}
	}
	a.mustCall("report_result", map[string]any{"summary": "大体正常", "data": map[string]any{"conclusion": "大体正常", "issues": issues,
		"items": []map[string]any{{"title": "下单", "status": "active", "threads": []int{1, 77}}, {"title": "支付", "status": "missing", "threads": []int{}}}}})
	a.turnEnded(1000, 200000)
}

// ended waits for the project's latest check to end in status and checks that its session is gone.
func (g *goalTeam) ended(t *testing.T, status, why string) core.ObserverCheck {
	t.Helper()
	var o orchapi.Observer
	eventually(t, "a check "+status, func() bool {
		o = g.observer(t)
		return o.Latest != nil && o.Latest.Status != core.CheckRunning
	})
	if o.Running || o.Latest.Status != status || o.Latest.Error != why || o.Latest.FinishedAt == nil {
		t.Fatalf("latest check %+v, running %v", o.Latest, o.Running)
	}
	g.noObserverLeft(t)
	return *o.Latest
}

// nextTry is when the page says that the failed check is made again.
func (g *goalTeam) nextTry(t *testing.T, want time.Time) {
	t.Helper()
	if at := g.observer(t).Latest.NextTryAt; at == nil || at.Sub(want).Abs() > time.Second {
		t.Fatalf("next try %v, want %v", at, want)
	}
}

// nextMorning is the coming 08:00 in Shanghai.
func (g *goalTeam) nextMorning() time.Time {
	now := time.Now().Add(time.Duration(g.ahead.Load())).UTC()
	return now.Truncate(24 * time.Hour).Add(24 * time.Hour)
}

func (g *goalTeam) noObserverLeft(t *testing.T) {
	t.Helper()
	if n := g.count(t, `SELECT count(*) FROM at_agent_runs r LEFT JOIN at_agent_sessions s ON s.run_id = r.id AND s.state <> 'closed'
		WHERE r.parent_kind = 'observer' AND (r.status IN ('queued', 'starting', 'running', 'interrupted') OR s.id IS NOT NULL)`); n != 0 {
		t.Fatalf("%d observer runs or sessions left", n)
	}
}

// chats counts what everyone's conversations and activity hold; the observer must not add to it.
func (g *goalTeam) chats(t *testing.T) int {
	t.Helper()
	return g.count(t, `SELECT (SELECT count(*) FROM at_messages) + (SELECT count(*) FROM at_events WHERE type = 'activity') +
		(SELECT count(*) FROM at_agent_sessions s JOIN at_employees e ON e.id = s.employee_id WHERE e.tier = 'coordinator')`)
}

// TestGoalCheck: a check opens a session that can only read, compares, and leaves nothing behind but
// its result: not in the chats, the tasks or their counts. The next one is skipped while nothing changed;
// a problem in other words is not a new one and one no longer found goes away.
func TestGoalCheck(t *testing.T) {
	g := startGoalTeam(t, nil)
	before := g.chats(t)
	a, open := g.started(t)
	var tools []string
	for _, p := range open.PlatformTools {
		tools = append(tools, p.Name)
	}
	if got := strings.Join(tools, " "); len(tools) != 4 || !containsAll(got, []string{"report_result", "memory_list", "memory_read", "list_deliverables"}) {
		t.Fatalf("observer's tools %q", got)
	}
	if open.Fs != nil || open.Resume != nil || len(open.SshServers) != 0 || (open.GitCredentials != nil && *open.GitCredentials) ||
		string(open.Cwd) != "projects/"+g.projectID+"/threads/0" || open.Claude.DenyNonPlatformTools == nil || !*open.Claude.DenyNonPlatformTools {
		t.Fatalf("observer's session %+v", open)
	}
	if sys := *open.Claude.SystemAppend; !strings.HasPrefix(sys, "你是这个项目的观察员") || strings.Contains(sys, "coordinator") {
		t.Fatalf("observer's prompt %q", sys)
	}
	if text := open.FirstMessage.Text; !containsAll(text, []string{"做一个能下单的商城", "## #1 Work", "状态：进行中", "步骤：· 做"}) {
		t.Fatalf("observer reads %q", text)
	}
	for tool, args := range map[string]map[string]any{"ask_user": {"question": "?"}, "spawn_agent": {"agent": "dev", "instruction": "x"},
		"memory_write": {"name": "a.md", "description": "d", "content": "c"}, "report_progress": {"text": "x"}, "schedule_create": {"name": "n", "message": "m", "in_minutes": 5}} {
		if res := a.call(tool, args); res.Ok {
			t.Errorf("the observer may use %s", tool)
		}
	}
	if o := g.observer(t); !o.Running || o.Latest.NextTryAt != nil || g.check(t) != "" {
		t.Fatal("a second check started beside the running one")
	}
	a.event("text", func(ev *protocol.SessionEvent) { ev.Text, ev.Final = ptr("看完了"), ptr(true) })
	g.reportCheck(a, issueOf("uncovered", "serious", "没有人做支付", map[string]any{"item": "支付"}), issueOf("off_goal", "normal", "在做别的", map[string]any{"thread": 1}))
	c := g.ended(t, core.CheckCompleted, "")
	if c.Trigger != "daily" || c.Summary != "大体正常" || len(c.Items) != 2 || len(c.Items[0].Threads) != 1 || c.Items[1].Status != "missing" {
		t.Fatalf("check %+v", c)
	}
	ctx, cancel := g.w.waitCtx()
	defer cancel()
	if _, err := g.n.Wait(ctx, protocol.TypeGitPurge, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), g.projectID+"/threads/0") }); err != nil {
		t.Fatal("its directory stays on the node")
	}
	if after := g.chats(t); after != before {
		t.Fatalf("the check left %d entries in the chats", after-before)
	}
	h := g.home(t)
	if len(h.Threads) != 1 || h.Threads[0].Counts.RunsOpen != 1 || len(h.Findings) != 2 || h.Findings[0].TitleText != nil || h.Findings[1].TitleText != nil || h.Findings[0].Severity != core.FindingSerious {
		t.Fatalf("home %+v", h)
	}
	if n := g.count(t, `SELECT count(*) FROM at_feed WHERE kind = 'observer_finding' AND push_at IS NOT NULL`); n != 1 {
		t.Fatalf("%d findings to push, want the serious one", n)
	}
	if n := g.count(t, `SELECT count(*) FROM at_feed d JOIN at_observer_findings f ON d.url = '/projects/' || f.project_id || '/overview?finding=' || f.id AND d.title = f.title`); n != 2 {
		t.Fatalf("%d findings open from their news", n)
	}
	var u orchapi.ProjectUsage
	g.b.must(200, "GET", "/api/projects/"+g.projectID+"/usage", nil, &u)
	if u.Observer.Turns != 1 || u.Turns < 1 {
		t.Fatalf("usage %+v", u)
	}

	if did := g.check(t); did != "" {
		t.Fatalf("checked twice a day: %q", did)
	}
	g.later(24 * time.Hour)
	if did := g.check(t); did != "没变化跳过 1 个" {
		t.Fatalf("unchanged project: %q", did)
	}
	if c := g.ended(t, core.CheckSkipped, ""); c.NextTryAt != nil {
		t.Fatalf("skipped, yet tried again at %v", c.NextTryAt)
	}

	g.setGoal("做一个能下单、能退款的商城")
	g.later(24 * time.Hour)
	a, open = g.started(t)
	if did := g.check(t); did != "" || !g.observer(t).Running {
		t.Fatalf("the next round did not leave the running check alone: %q", did)
	}
	pay := h.Findings[0]
	if pay.ThreadNo != nil {
		pay = h.Findings[1]
	}
	if !containsAll(open.FirstMessage.Text, []string{pay.ID, "没有人做支付", "# 上次的要点\n- 下单"}) {
		t.Fatalf("the second check does not know the first: %q", open.FirstMessage.Text)
	}
	g.reportCheck(a, issueOf("at_risk", "normal", "支付还空着", map[string]any{"same_as": pay.ID}))
	g.ended(t, core.CheckCompleted, "")
	if f := g.observer(t).Findings; len(f) != 1 || f[0].ID != pay.ID || f[0].Title != "没有人做支付" {
		t.Fatalf("findings %+v", f)
	}
}

// TestIgnoredFindingStays: what the user ignored is not raised again; what was handed over and is
// gone is raised again when it comes back.
func TestIgnoredFindingStays(t *testing.T) {
	g := startGoalTeam(t, nil)
	round := func(issues ...map[string]any) []core.Finding {
		g.later(24 * time.Hour)
		g.setGoal("目标 " + time.Now().String())
		a, _ := g.started(t)
		g.reportCheck(a, issues...)
		g.ended(t, core.CheckCompleted, "")
		return g.home(t).Findings
	}
	a, b := issueOf("uncovered", "normal", "没人做支付", map[string]any{"item": "支付"}), issueOf("off_goal", "normal", "跑偏了", map[string]any{"thread": 1})
	for _, f := range round(a, b) {
		to := map[bool]string{true: "ignored", false: "handed"}[f.ThreadNo == nil]
		g.b.must(200, "PATCH", "/api/projects/"+g.projectID+"/observer/findings/"+f.ID, map[string]any{"status": to}, nil)
	}
	a["title"] = "支付没有着落"
	if f := round(a, b); len(f) != 0 {
		t.Fatalf("raised again %+v", f)
	}
	if f := round(); len(f) != 0 {
		t.Fatalf("raised from nothing %+v", f)
	}
	if f := round(a, b); len(f) != 1 || f[0].ThreadNo == nil {
		t.Fatalf("back after it was gone: %+v", f)
	}
}

// TestGoalCheckNotDue: no goal, the observer off, an archived project or no task yet: no check at all; one
// just switched on, given its goal or its first task waits for the next morning, other changes start nothing over.
func TestGoalCheckNotDue(t *testing.T) {
	g := startGoalTeam(t, nil)
	path := "/api/projects/" + g.projectID
	for _, c := range []struct{ off, on map[string]any }{{map[string]any{"goal": ""}, map[string]any{"goal": "g"}},
		{map[string]any{"observer": false}, map[string]any{"observer": true}}, {map[string]any{"archived": true}, map[string]any{"archived": false}}} {
		g.b.must(200, "PATCH", path, c.off, nil)
		if did := g.check(t); did != "" || g.observer(t).Latest != nil {
			t.Errorf("%v: %q", c.off, did)
		}
		g.b.must(200, "PATCH", path, c.on, nil)
		if _, archived := c.on["archived"]; !archived {
			if did := g.check(t); did != "" {
				t.Errorf("at once after %v: %q", c.on, did)
			}
			g.sinceLongAgo(t)
		}
	}
	g.sql(t, `UPDATE at_threads SET created_at = now()`)
	if did := g.check(t); did != "" {
		t.Errorf("at once after the first task: %q", did)
	}
	g.sinceLongAgo(t)
	g.b.must(200, "PATCH", path, map[string]any{"goal": "g2", "observer": true, "name": "改名"}, nil)
	g.b.must(201, "POST", "/api/projects", map[string]any{"name": "空的", "goal": "还没开始"}, nil)
	if did := g.check(t); did != "开始 1 个" {
		t.Errorf("with everything on: %q", did)
	}
}

// TestMilestoneStartsCheck: a completed milestone brings the next check forward.
func TestMilestoneStartsCheck(t *testing.T) {
	g := startGoalTeam(t, nil)
	a, _ := g.started(t)
	g.reportCheck(a)
	g.ended(t, core.CheckCompleted, "")
	path := "/api/projects/" + g.projectID + "/milestones"
	var l core.MilestoneList
	g.b.must(200, "GET", path, nil, &l)
	g.b.must(200, "PUT", path, map[string]any{"rev": l.Rev, "items": []map[string]any{{"title": "登录"}}}, &l)
	if did := g.check(t); did != "" {
		t.Fatalf("a new milestone started a check: %q", did)
	}
	g.b.must(200, "PATCH", path+"/"+l.Items[0].ID, map[string]any{"status": "done"}, nil)
	a, _ = g.started(t)
	g.reportCheck(a)
	if c := g.ended(t, core.CheckCompleted, ""); c.Trigger != "milestone" {
		t.Fatalf("trigger %q", c.Trigger)
	}
}

// TestGoalCheckTimeout: a check that hangs is ended without a warning to any lead.
func TestGoalCheckTimeout(t *testing.T) {
	g := startGoalTeam(t, func(e *engine.Engine) { e.Runs.Minute = 100 * time.Millisecond })
	before := g.chats(t)
	g.started(t)
	g.ended(t, core.CheckFailed, "检查超时")
	if after := g.chats(t); after != before {
		t.Fatalf("the timeout left %d entries in the chats", after-before)
	}
}

// TestGoalCheckSurvivesRestart: a daemon restart in the middle starts the session over with the
// whole instruction, tells nobody, and the check completes.
func TestGoalCheckSurvivesRestart(t *testing.T) {
	g := startGoalTeam(t, nil)
	before := g.chats(t)
	a, first := g.started(t)
	g.turnRunning(t, a)
	gen := protocol.OpenGen(a.gen) // the daemon shuts down in the turn
	a.send(protocol.TypeSessionState, protocol.SessionState{SessionID: protocol.SessionID(a.session), OpenGen: &gen, State: "parked"})
	reopened, _ := waitOpen(t, g.n, a.session)
	if reopened.OpenGen <= first.OpenGen || reopened.Resume != nil || reopened.FirstMessage == nil || reopened.FirstMessage.Text != first.FirstMessage.Text {
		t.Fatalf("started over with %+v", reopened)
	}
	// The daemon died with that open: it comes back without the session.
	n := g.restart(t)
	g.report(t)
	again, _ := waitOpen(t, n, a.session)
	if again.OpenGen <= reopened.OpenGen || again.FirstMessage == nil || again.FirstMessage.Text != first.FirstMessage.Text {
		t.Fatalf("started over again with %+v", again)
	}
	b := &fakeAgent{t: t, w: g.w, node: n, session: a.session, gen: int(again.OpenGen), events: a.events}
	b.opened(again)
	g.reportCheck(b)
	g.ended(t, core.CheckCompleted, "")
	if after := g.chats(t); after != before {
		t.Fatalf("the restart left %d entries in the chats", after-before)
	}
}

// TestGoalCheckCrashes: a session that keeps crashing is given up after a few starts; the node coming
// back does not bring it up again, and the check is tried once more an hour later, then left for the day.
func TestGoalCheckCrashes(t *testing.T) {
	g := startGoalTeam(t, nil)
	before := g.chats(t)
	crashAll := func() {
		a, _ := g.started(t)
		for i := 0; ; i++ {
			crash(a)
			if i == 3 {
				break
			}
			open, _ := waitOpen(t, g.n, a.session)
			a.gen = int(open.OpenGen)
		}
	}
	crashAll()
	first := g.ended(t, core.CheckFailed, "节点断开，没有检查完")
	retry := first.FinishedAt.Add(time.Hour)
	if morning := g.nextMorning(); morning.Before(retry) {
		retry = morning
	}
	g.nextTry(t, retry)
	n := g.restart(t)
	g.report(t)
	expectNone(t, n, protocol.TypeSessionOpen, 700*time.Millisecond, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), `"name":"observer"`) })
	if did := g.check(t); did != "" {
		t.Fatalf("tried again at once: %q", did)
	}
	g.later(61 * time.Minute)
	if time.Now().Add(61*time.Minute).Truncate(24*time.Hour) != time.Now().Truncate(24*time.Hour) {
		t.Skip("08:00 in Shanghai is within the next hour")
	}
	crashAll()
	if again := g.ended(t, core.CheckFailed, "节点断开，没有检查完"); again.ID != first.ID {
		t.Fatalf("a new check %s for the same morning", again.ID)
	}
	g.nextTry(t, g.nextMorning()) // out of sessions for the day
	g.later(61 * time.Minute)
	if did := g.check(t); strings.Contains(did, "开始") && time.Now().Add(122*time.Minute).Truncate(24*time.Hour) == time.Now().Truncate(24*time.Hour) {
		t.Fatalf("a third try: %q", did)
	}
	if after := g.chats(t); after != before {
		t.Fatalf("the crashes left %d entries in the chats", after-before)
	}
}

// TestGoalCheckWithoutNode: with no node the check is one failed row, not one for every try, and it
// runs once a node is back.
func TestGoalCheckWithoutNode(t *testing.T) {
	g := startGoalTeam(t, nil)
	g.n.Close()
	eventually(t, "node offline", func() bool { return g.count(t, `SELECT count(*) FROM at_nodes`) == 1 && !g.nodeOnline(t) })
	for range 3 {
		g.check(t)
	}
	c := g.ended(t, core.CheckFailed, "没有可用的节点或额度，稍后再试")
	if at := c.NextTryAt; at == nil || at.After(c.FinishedAt.Add(time.Hour)) || !at.After(*c.FinishedAt) {
		t.Fatalf("next try %v after %v", at, c.FinishedAt)
	}
	if n := g.count(t, `SELECT count(*) FROM at_agent_runs WHERE parent_kind = 'observer'`); n != 0 {
		t.Fatalf("%d runs left by a check that could not start", n)
	}
	g.restart(t)
	g.report(t)
	g.age(t, c.ID)
	a, _ := g.started(t)
	g.reportCheck(a)
	if got := g.ended(t, core.CheckCompleted, ""); got.ID != c.ID {
		t.Fatalf("another check %s", got.ID)
	}
	if n := g.count(t, `SELECT count(*) FROM at_observer_checks`); n != 1 {
		t.Fatalf("%d checks", n)
	}
}

// age makes the failed check old enough to be tried again.
func (g *goalTeam) age(t *testing.T, id string) {
	t.Helper()
	g.sql(t, `UPDATE at_observer_checks SET finished_at = finished_at - interval '2 hours' WHERE id = $1`, id)
}

func (g *goalTeam) nodeOnline(t *testing.T) bool {
	t.Helper()
	var id string
	if err := g.w.e.Core.Pool.Gorm(g.w.ctx).Raw(`SELECT id FROM at_nodes LIMIT 1`).Scan(&id).Error; err != nil {
		t.Fatal(err)
	}
	return g.w.e.Gateway.Online(id)
}

// TestGoalCheckOutOfQuota: with no other node to go to, a check that hits the usage limit ends.
func TestGoalCheckOutOfQuota(t *testing.T) {
	g := startGoalTeam(t, nil)
	a, _ := g.started(t)
	a.event("rate_limited", func(ev *protocol.SessionEvent) {
		ev.RetryAt, ev.Detail = ptr(time.Now().Add(3*time.Hour).UTC().Truncate(time.Second)), ptr("limit")
	})
	g.ended(t, core.CheckFailed, "额度用完，稍后再试")
}

// TestGoalCheckWithoutReport: a session that never hands in is reminded twice, then the check fails.
func TestGoalCheckWithoutReport(t *testing.T) {
	g := startGoalTeam(t, nil)
	a, _ := g.started(t)
	for range 2 {
		a.turnEnded(1000, 200000)
		a.expectSend("还没调用 report_result")
	}
	a.turnEnded(1000, 200000)
	g.ended(t, core.CheckFailed, "检查没有完成")
}

// TestGoalCheckStops: switching the observer off ends the running check.
func TestGoalCheckStops(t *testing.T) {
	g := startGoalTeam(t, nil)
	g.started(t)
	g.b.must(200, "PATCH", "/api/projects/"+g.projectID, map[string]any{"observer": false}, nil)
	g.check(t)
	if c := g.ended(t, core.CheckFailed, "检查已停止"); c.NextTryAt != nil {
		t.Fatalf("switched off, yet tried again at %v", c.NextTryAt)
	}
}

// TestGoalChecksPerUser: a user's projects take turns.
func TestGoalChecksPerUser(t *testing.T) {
	g := startGoalTeam(t, nil)
	g.sql(t, `UPDATE at_nodes SET max_active_sessions = 20`)
	for _, name := range []string{"二", "三"} {
		var p struct{ ID string }
		g.b.must(201, "POST", "/api/projects", map[string]any{"name": name, "goal": "目标" + name}, &p)
		g.b.must(201, "POST", "/api/projects/"+p.ID+"/threads", map[string]any{"title": "T", "brief": "b"}, nil)
	}
	g.sinceLongAgo(t)
	if did := g.check(t); did != "开始 2 个" {
		t.Fatalf("first round: %q", did)
	}
	if did := g.check(t); did != "" {
		t.Fatalf("over the limit: %q", did)
	}
	a, _ := expectOpen(t, g.w, g.n, core.ObserverHandle)
	g.reportCheck(a)
	eventually(t, "the first ended", func() bool {
		return g.count(t, `SELECT count(*) FROM at_observer_checks WHERE status = 'completed'`) == 1
	})
	if did := g.check(t); did != "开始 1 个" {
		t.Fatalf("second round: %q", did)
	}
}
