package engine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
)

// startRulesTeam is a team whose rule checks are the test's own.
func startRulesTeam(t *testing.T) *team {
	t.Helper()
	return teamIn(t, newWorldWith(t, nil, func(e *engine.Engine) { observerByHand(t, e) }))
}

// ruleFindings runs the rule check and lists what is up on the project's home by title.
func (tm *team) ruleFindings(t *testing.T) []string {
	t.Helper()
	if _, err := tm.w.e.Observer.CheckRules(tm.w.ctx); err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, f := range tm.home(t).Findings {
		if f.TitleText == nil || f.TitleText.String() != f.Title || f.DetailText != nil && f.DetailText.String() != f.Detail {
			t.Fatalf("not translatable: %+v", f)
		}
		out = append(out, f.Title)
	}
	slices.Sort(out)
	return out
}

// TestObserverRules: each rule raises its problem once it lasts long enough and takes it back when it
// is gone, also in a project that has the goal check off; what the platform reminded the lead of,
// or what waits on purpose, is not raised.
func TestObserverRules(t *testing.T) {
	tm := startRulesTeam(t)
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"observer": false}, nil)
	id := tm.thread.ID
	quiet := func(ago string) {
		tm.sql(t, `UPDATE at_threads SET status_since = now() - $2::interval, started_at = now() - $2::interval WHERE id = $1`, id, ago)
		tm.sql(t, `UPDATE at_messages SET created_at = now() - $2::interval WHERE conversation_id = $1`, id, ago)
		tm.sql(t, `UPDATE at_agent_sessions SET last_active_at = now() - $2::interval WHERE thread_id = $1`, id, ago)
	}
	const (
		idle    = "任务 #1「Work」很久没有推进"
		noSteps = "任务 #1「Work」一直没有步骤"
		quota   = "额度用完，有任务一直暂停着"
		offline = "节点「fake」离线，上面有任务停着"
	)
	expect := func(what string, want ...string) {
		t.Helper()
		if want == nil {
			want = []string{}
		}
		if got := tm.ruleFindings(t); !slices.Equal(got, want) {
			t.Fatalf("%s: %v, want %v", what, got, want)
		}
	}
	expect("a fresh task")
	quiet("23 hours")
	expect("quiet for less than a day")
	quiet("25 hours")
	expect("quiet for a day", idle)
	expect("the same problem again", idle)
	if n := tm.count(t, `SELECT count(*) FROM at_feed WHERE kind = 'observer_finding'`); n != 1 {
		t.Fatalf("%d feed entries for one problem", n)
	}
	tm.sql(t, `UPDATE at_threads SET stall_nudged_at = now() WHERE id = $1`, id)
	expect("the platform reminded the lead already")
	tm.sql(t, `UPDATE at_threads SET stall_nudged_at = NULL WHERE id = $1`, id)
	tm.lead.mustCall("schedule_create", map[string]any{"name": "等部署", "message": "看结果", "in_minutes": 600})
	quiet("25 hours")
	expect("waits for its own wake-up")
	tm.sql(t, `DELETE FROM at_schedules`)

	tm.sql(t, `DELETE FROM at_main_tasks WHERE thread_id = $1`, id)
	expect("no steps", noSteps)
	quiet("1 hour")
	expect("no steps yet, just started")

	tm.sql(t, `INSERT INTO at_rate_limit_waits (employee_id, project_id, thread_id, reset_at, created_at)
		SELECT id, project_id, thread_id, now() + interval '1 hour', now() - interval '2 hours' FROM at_employees WHERE thread_id = $1`, id)
	tm.sql(t, `UPDATE at_threads SET status = 'paused', pause_reason = 'rate_limit' WHERE id = $1`, id)
	expect("paused by the quota", quota)
	tm.sql(t, `DELETE FROM at_rate_limit_waits`)
	tm.sql(t, `UPDATE at_threads SET status = 'running', pause_reason = '' WHERE id = $1`, id)
	expect("resumed")

	tm.lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "todo"}}})
	quiet("25 hours")
	tm.sql(t, `UPDATE at_nodes SET last_seen_at = now() - interval '2 hours'`)
	expect("a quiet link is no offline node", idle)
	node := ""
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Raw(`SELECT id FROM at_nodes`).Scan(&node).Error; err != nil {
		t.Fatal(err)
	}
	tm.n.Close()
	eventually(t, "node offline", func() bool { return !tm.w.e.Gateway.Online(node) })
	eventually(t, "last seen written", func() bool {
		return tm.count(t, `SELECT count(*) FROM at_nodes WHERE last_seen_at > now() - interval '1 minute'`) == 1
	})
	quiet("25 hours")
	tm.sql(t, `UPDATE at_nodes SET last_seen_at = now() - interval '2 hours'`)
	expect("its node is away: not idle too", offline)
	tm.sql(t, `UPDATE at_threads SET status = 'done' WHERE id = $1`, id)
	expect("the task ended")
}

// TestObserverRuleGone: findings of a rule that is no more (ci, up to 2.2.4) end with the next check, whatever
// was done with them.
func TestObserverRuleGone(t *testing.T) {
	tm := startRulesTeam(t)
	for _, status := range []string{"open", "handed", "ignored"} {
		tm.sql(t, `INSERT INTO at_observer_findings (id, project_id, thread_id, source, status, severity, title, detail, dedupe_key)
			VALUES ($2, $1, $3, 'rule', $4, 'normal', 'CI 反复失败', '', 'ci:' || $4)`, tm.projectID, "of_"+status, tm.thread.ID, status)
	}
	tm.ruleFindings(t)
	if n := tm.count(t, `SELECT count(*) FROM at_observer_findings WHERE status <> 'resolved'`); n != 0 {
		t.Fatalf("%d findings of the old rule stay", n)
	}
}

// TestObserverRuleWaiting: cards and requests that wait on the user for a day are one problem for each
// task; an ignored one stays down, the next one that waits too long does not.
func TestObserverRuleWaiting(t *testing.T) {
	tm := startRulesTeam(t)
	first := tm.lead.startCall("ask_user", `{"question":"用哪个库？"}`)
	tm.lead.result(first)
	const waits = "任务 #1「Work」一直等你处理"
	if got := tm.ruleFindings(t); len(got) != 0 {
		t.Fatalf("raised at once: %v", got)
	}
	tm.sql(t, `UPDATE at_questions SET created_at = now() - interval '26 hours'`)
	tm.lead.result(tm.lead.startCall("ask_user", `{"question":"叫什么名字？"}`))
	if got := tm.ruleFindings(t); !slices.Equal(got, []string{waits}) {
		t.Fatalf("after a day: %v", got)
	}
	f := tm.home(t).Findings[0]
	if f.Detail != "用哪个库？" || f.DetailText != nil || f.ThreadNo == nil || *f.ThreadNo != 1 {
		t.Fatalf("finding %+v", f)
	}
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID+"/observer/findings/"+f.ID, map[string]any{"status": "ignored"}, nil)
	tm.sql(t, `UPDATE at_questions SET created_at = created_at - interval '26 hours'`)
	if got := tm.ruleFindings(t); len(got) != 0 {
		t.Fatalf("raised again after it was ignored: %v", got)
	}
	tm.sql(t, `UPDATE at_questions SET status = 'cancelled' WHERE text = '用哪个库？'`)
	if got := tm.ruleFindings(t); !slices.Equal(got, []string{waits}) {
		t.Fatalf("the next question: %v", got)
	}
}

// TestObserverRulesSkip: archived projects and sessions are left alone.
func TestObserverRulesSkip(t *testing.T) {
	tm := startRulesTeam(t)
	tm.sql(t, `DELETE FROM at_main_tasks`)
	tm.sql(t, `UPDATE at_threads SET started_at = now() - interval '5 hours'`)
	for _, set := range []string{`archived = TRUE`, `kind = 'session'`} {
		tm.sql(t, `UPDATE at_projects SET `+set)
		if did, err := tm.w.e.Observer.CheckRules(tm.w.ctx); err != nil || did != "" {
			t.Errorf("%s: %q %v", set, did, err)
		}
		tm.sql(t, `UPDATE at_projects SET archived = FALSE, kind = 'project'`)
	}
	if got := tm.ruleFindings(t); len(got) != 1 {
		t.Errorf("a project: %v", got)
	}
}

// TestRolesDisabled: a role the project switched off is not on the lead's list and is refused by
// name with why, its running sub-agent goes on; the setting follows a rename and forgets a deleted role.
func TestRolesDisabled(t *testing.T) {
	tm := startTeam(t)
	path := "/api/projects/" + tm.projectID
	disabled := func(names ...string) {
		t.Helper()
		var p struct {
			RolesDisabled []string `json:"roles_disabled"`
		}
		tm.b.must(200, "GET", path, nil, &p)
		if !slices.Equal(p.RolesDisabled, names) {
			t.Fatalf("roles_disabled %v, want %v", p.RolesDisabled, names)
		}
	}
	tm.b.must(200, "PATCH", path, map[string]any{"roles_disabled": []string{"dev"}}, nil)
	for _, name := range []string{"dev", "dev-1"} {
		if res := tm.lead.call("spawn_agent", map[string]any{"agent": name, "instruction": "x"}); res.Ok || !strings.Contains(text(res), "已停用：dev") {
			t.Fatalf("spawn %s: %+v", name, text(res))
		}
	}
	if res := tm.lead.call("spawn_agent", map[string]any{"agent": "ghost", "instruction": "x"}); res.Ok || strings.Contains(text(res), "停用") {
		t.Fatalf("spawn ghost: %q", text(res))
	}
	_, coord := projectChat(t, tm, tm.coordinatorConv(t), map[string]any{"content": "开个任务"})
	if res := coord.call("open_thread", map[string]any{"title": "T", "brief": "b", "roles": []string{"dev"}}); res.Ok || !strings.Contains(text(res), "已停用：dev") {
		t.Fatalf("open_thread: %q", text(res))
	}
	coord.mustCall("open_thread", map[string]any{"title": "没有开发", "brief": "b"})
	_, open := expectOpen(t, tm.w, tm.n, "lead-2")
	if sys := *open.Claude.SystemAppend; strings.Contains(sys, "- dev (") {
		t.Fatal("the lead is offered the role")
	}
	handIn(tm.dev, "做完了")
	tm.lead.expectSend("[Agent a1 · completed] 做完了")

	var body struct {
		Roles []map[string]any `json:"roles"`
	}
	save := func() {
		tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": body.Roles}, nil)
		body.Roles = nil
		tm.b.must(200, "GET", "/api/roles", nil, &body)
	}
	tm.b.must(200, "GET", "/api/roles", nil, &body)
	save()
	disabled("dev")
	i := slices.IndexFunc(body.Roles, func(r map[string]any) bool { return r["role"] == "dev" })
	body.Roles[i]["role"] = "coder"
	save()
	disabled("coder")
	body.Roles = slices.Delete(body.Roles, i, i+1)
	save()
	disabled()
	if n := tm.count(t, `SELECT count(*) FROM at_agent_runs WHERE status = ?`, core.RunCompleted); n != 1 {
		t.Fatalf("%d runs completed", n)
	}
}

// TestObserverRuleIgnoredOnce: ignoring a rule's finding lasts while its problem does; when it happens
// again it is raised, and is news, again.
func TestObserverRuleIgnoredOnce(t *testing.T) {
	tm := startRulesTeam(t)
	expect := func(what string, up, news int) {
		t.Helper()
		if got := tm.ruleFindings(t); len(got) != up {
			t.Fatalf("%s: %v, want %d", what, got, up)
		}
		if n := tm.count(t, `SELECT count(*) FROM at_feed WHERE kind = 'observer_finding'`); n != news {
			t.Fatalf("%s: %d news, want %d", what, n, news)
		}
	}
	pause := func() {
		tm.sql(t, `INSERT INTO at_rate_limit_waits (employee_id, project_id, thread_id, reset_at, created_at)
			SELECT id, project_id, thread_id, now() + interval '1 hour', now() - interval '2 hours' FROM at_employees WHERE thread_id = $1`, tm.thread.ID)
		tm.sql(t, `UPDATE at_threads SET status = 'paused', pause_reason = 'rate_limit' WHERE id = $1`, tm.thread.ID)
	}
	pause()
	expect("paused", 1, 1)
	id := tm.home(t).Findings[0].ID
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID+"/observer/findings/"+id, map[string]any{"status": "ignored"}, nil)
	expect("ignored", 0, 1)
	expect("still paused", 0, 1)
	tm.sql(t, `DELETE FROM at_rate_limit_waits`)
	tm.sql(t, `UPDATE at_threads SET status = 'running', pause_reason = '' WHERE id = $1`, tm.thread.ID)
	expect("resumed", 0, 1)
	if n := tm.count(t, `SELECT count(*) FROM at_observer_findings WHERE status = 'resolved'`); n != 1 {
		t.Fatal("the ignored finding did not end with its problem")
	}
	pause()
	expect("paused again", 1, 2)
}
