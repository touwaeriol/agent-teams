package engine_test

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/workflows"
)

// What a thread's lead does about GitHub CI is set in its recorded workflows (#188). The platform only passes it on:
// whatever the mode, it waits for no check, reads none and tells nobody of a failure.

var (
	running = []map[string]any{{"name": "verify", "status": "in_progress"}}
	red     = []map[string]any{{"name": "verify", "status": "completed", "conclusion": "failure", "html_url": "https://ci/9"}}
)

var ciModes = []string{"checks", "background", "off"}

// checksUnread fails when the platform asked GitHub for checks.
func checksUnread(t *testing.T, gh *fakeGitHub) {
	t.Helper()
	gh.mu.Lock()
	defer gh.mu.Unlock()
	if gh.checkReads != 0 {
		t.Fatalf("the platform read the checks %d times", gh.checkReads)
	}
}

// ciNotes counts what any chat was told about a failed CI.
func ciNotes(t *testing.T, w *world) int64 {
	t.Helper()
	var n int64
	if err := w.e.Core.Pool.Gorm(w.ctx).Table("at_messages").Where("author = 'platform' AND content LIKE '%CI 失败%'").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// TestPlatformIgnoresCI: with failing or running checks everywhere a run's branch is merged at once, the
// reminder comes, the lead's merge, the user's acceptance and finish go through, in every mode alike.
func TestPlatformIgnoresCI(t *testing.T) {
	for _, ci := range ciModes {
		for state, checks := range map[string][]map[string]any{"failed": red, "running": running} {
			name := ci + " " + state
			t.Run(name+" merge_branch", func(t *testing.T) {
				c := newBranchMergeCase(t)
				recordFlows(t, c.w, c.thread.ID, "pr/"+ci)
				c.gh.mu.Lock()
				c.gh.anyChecks = checks
				c.gh.mu.Unlock()
				if out := mergeResult(t, c.lead.mustCall("merge_branch", map[string]any{"source": "feature/x"})); out.Status != protocol.MergeBranchResultStatusMerged {
					t.Fatalf("result %+v", out)
				}
				c.w.e.Delivery.Tick(c.w.ctx)
				checksUnread(t, c.gh)
			})
			t.Run(name+" merge_pr", func(t *testing.T) {
				c, lead := newDeliveryCase(t, "auto/"+ci)
				c.setChecks(checks)
				c.update(t, map[string]any{"status": "review"})
				lead.expectSend("[Thread #1 · 可以合并] PR 已开好")
				lead.mustCall("merge_pr", map[string]any{})
				finishInTurn(t, lead, "合并了", "最终汇报：合并了", c.status(t))
				checksUnread(t, c.gh)
				if n := ciNotes(t, c.w); n != 0 {
					t.Fatalf("%d notes about CI", n)
				}
			})
			t.Run(name+" finish", func(t *testing.T) {
				c, lead := newDeliveryCase(t, "pr/"+ci)
				c.setChecks(checks)
				c.update(t, map[string]any{"status": "review"})
				lead.expectSend("[Thread #1 · 可以收尾]")
				finishInTurn(t, lead, "做完了", "好了", c.status(t))
				checksUnread(t, c.gh)
			})
			t.Run(name+" acceptance", func(t *testing.T) {
				c := newAcceptCase(t, "manual/"+ci, "review")
				c.setChecks(checks)
				c.accept(t)
				c.waitFor(t, "merged", func(v core.ThreadView) bool { return v.PRState == "merged" })
				checksUnread(t, c.gh)
			})
		}
	}
}

// TestNoReminderWhileTheLeadWaits: a lead that waits for the checks in a background command, or set itself a
// wake-up, is neither reminded to wrap up nor reported to the coordinator; without either it is.
func TestNoReminderWhileTheLeadWaits(t *testing.T) {
	quiet := func(t *testing.T, c *acceptCase, lead *fakeAgent, wait, stop func()) {
		t.Helper()
		c.w.e.Delivery.FinishEscalate = 300 * time.Millisecond
		told := func() int { return countMessages(t, c.w, "", "[Thread #1 · Acc · 等组长收尾]%") }
		wait()
		c.update(t, map[string]any{"status": "review"})
		if v := c.stays(t, "review", time.Second); v.FinishReadyAt != nil {
			t.Fatal("reminded while it waits")
		}
		stop()
		lead.expectSend("可以收尾")
		wait() // reminded, it waits again: not reported
		n := told()
		c.stays(t, "review", time.Second)
		if got := told(); got != n || n > 0 {
			t.Fatalf("reported %d times", got)
		}
		stop()
		eventually(t, "reported once idle", func() bool { return told() == 1 })
	}
	t.Run("background command", func(t *testing.T) {
		c, lead := newDeliveryCase(t, "pr")
		tasks := func(n int) func() {
			return func() {
				lead.runsTasks(n)
				eventually(t, "background tasks", func() bool { return c.view(t).LeadBackgroundTasks == n })
			}
		}
		quiet(t, c, lead, tasks(1), tasks(0))
	})
	t.Run("wake-up", func(t *testing.T) {
		c, lead := newDeliveryCase(t, "pr")
		quiet(t, c, lead, func() { c.wakeUp(lead, map[string]any{"in_minutes": 60}) }, func() {
			c.fireWakeUps(t)
			lead.expectSend("看 PR 的检查")
		})
	})
}

func (c *acceptCase) wakeUp(lead *fakeAgent, when map[string]any) {
	when["name"], when["message"] = "看 CI", "看 PR 的检查"
	lead.mustCall("schedule_create", when)
}

// fireWakeUps lets the schedules set so far fire now.
func (c *acceptCase) fireWakeUps(t *testing.T) {
	t.Helper()
	tm := &team{w: c.w}
	var ids []string
	if err := c.w.e.Core.Pool.Gorm(c.w.ctx).Table("at_schedules").Where("status = 'active'").Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		t.Fatalf("schedules %v %v", ids, err)
	}
	for _, id := range ids {
		dueNow(t, tm, id)
	}
	fireDue(t, tm)
}

func (a *fakeAgent) runsTasks(n int) {
	gen := protocol.OpenGen(a.gen)
	a.send(protocol.TypeSessionState, protocol.SessionState{SessionID: protocol.SessionID(a.session), OpenGen: &gen,
		State: protocol.SessionStateStateActive, BackgroundTasks: &n})
}

// mergeLoopByHand keeps the merge loop from running by itself: the test calls Delivery.Tick. A long PollInterval is
// not enough, the loop still runs once about two seconds after the start.
func mergeLoopByHand(t *testing.T, e *engine.Engine) {
	t.Helper()
	if _, err := store.Exec(context.Background(), e.Core.Pool, `INSERT INTO at_jobs (name, kind, paused) VALUES ('merge-queue', 'builtin', TRUE)`); err != nil {
		t.Fatal(err)
	}
}

// tickedCase is a running thread with an open PR whose wrap-up is looked at by the test's own ticks only.
func tickedCase(t *testing.T, flow string) (*acceptCase, *fakeAgent) {
	t.Helper()
	c := newAcceptCaseWith(t, flow, "running", func(e *engine.Engine) { mergeLoopByHand(t, e) })
	lead, _ := expectOpen(t, c.w, c.n, "lead-1")
	c.w.e.Delivery.FinishEscalate = time.Second
	return c, lead
}

// TestNoReportWhenAWaitEnds: a lead reminded before it waited longer than FinishEscalate is not reported when the
// wait ends and its turn has not started: the time counts from there, and not while the wake-up is on its way.
func TestNoReportWhenAWaitEnds(t *testing.T) {
	start := func(t *testing.T, wait func(c *acceptCase, lead *fakeAgent)) (*acceptCase, *fakeAgent, func(when string, want int)) {
		c, lead := tickedCase(t, "pr")
		reported := func(when string, want int) {
			t.Helper()
			c.w.e.Delivery.Tick(c.w.ctx)
			if n := countMessages(t, c.w, "", "[Thread #1 · Acc · 等组长收尾]%"); n != want {
				t.Fatalf("%s: reported %d times, want %d", when, n, want)
			}
		}
		c.update(t, map[string]any{"status": "review"})
		reported("reminded", 0)
		lead.expectSend("可以收尾")
		wait(c, lead)
		time.Sleep(1200 * time.Millisecond)
		reported("waiting", 0)
		return c, lead, reported
	}
	wakeUp := func(c *acceptCase, lead *fakeAgent) { c.wakeUp(lead, map[string]any{"in_minutes": 20}) }
	t.Run("wake-up", func(t *testing.T) {
		c, lead, reported := start(t, wakeUp)
		c.fireWakeUps(t)
		reported("fired", 0)
		time.Sleep(1200 * time.Millisecond)
		reported("on its way", 0)
		lead.expectSend("看 PR 的检查")
		eventually(t, "delivered", func() bool {
			return countMessages(t, c.w, "", "%看 PR 的检查%") > 0 && undelivered(t, c) == 0
		})
		reported("delivered", 0)
		time.Sleep(1200 * time.Millisecond)
		reported("idle after it", 1)
	})
	t.Run("wake-up of a closed session", func(t *testing.T) {
		c, lead, reported := start(t, wakeUp)
		closeSessionNow(t, c.w, lead.session)
		c.fireWakeUps(t)
		reported("fired", 0)
		time.Sleep(1200 * time.Millisecond)
		reported("opening", 0)
		c.w.e.Delivery.LeadWaitMax = 500 * time.Millisecond // it never arrives
		reported("lost", 1)
	})
	t.Run("background command", func(t *testing.T) {
		tasks := func(c *acceptCase, lead *fakeAgent, n int) {
			lead.runsTasks(n)
			eventually(t, "background tasks", func() bool { return c.view(t).LeadBackgroundTasks == n })
		}
		c, lead, reported := start(t, func(c *acceptCase, lead *fakeAgent) { tasks(c, lead, 1) })
		tasks(c, lead, 0)
		reported("ended", 0)
		time.Sleep(1200 * time.Millisecond)
		reported("idle after it", 1)
	})
}

func undelivered(t *testing.T, c *acceptCase) (n int64) {
	t.Helper()
	if err := c.w.e.Core.Pool.Gorm(c.w.ctx).Table("at_messages").Where("conversation_id = ? AND delivered_at IS NULL AND content LIKE '%看 PR 的检查%'", c.thread.ID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// TestWhatIsNoWaitForChecks: a background process that never ends (a dev server) and a recurring schedule hold the
// reminder only as a wait for the checks can: not once the PR is merged, not under another CI mode, not for
// ever, and a recurring schedule never.
func TestWhatIsNoWaitForChecks(t *testing.T) {
	server := func(t *testing.T, c *acceptCase, lead *fakeAgent) {
		lead.runsTasks(1)
		eventually(t, "background task", func() bool { return c.view(t).LeadBackgroundTasks == 1 })
	}
	cron := func(_ *testing.T, c *acceptCase, lead *fakeAgent) {
		c.wakeUp(lead, map[string]any{"cron": "0 * * * *"})
	}
	once := func(_ *testing.T, c *acceptCase, lead *fakeAgent) { c.wakeUp(lead, map[string]any{"in_minutes": 60}) }
	merged := func(c *acceptCase) { c.set(func(gh *fakeGitHub) { gh.pulls["o/r#"+itoa(c.pr)].merged = true }) }
	none := func(*acceptCase) {}
	for name, s := range map[string]struct {
		flow   string
		runs   func(*testing.T, *acceptCase, *fakeAgent)
		before func(*acceptCase)
	}{
		"dev server, merged":        {"pr", server, merged},
		"wake-up, merged":           {"pr", once, merged},
		"cron, merged":              {"pr", cron, merged},
		"cron, checks":              {"pr", cron, none},
		"dev server, CI off":        {"pr/off", server, none},
		"dev server, CI background": {"pr/background", server, none},
		"dev server, too long":      {"pr", server, func(c *acceptCase) { c.w.e.Delivery.LeadWaitMax = time.Millisecond }},
	} {
		t.Run(name, func(t *testing.T) {
			c, lead := tickedCase(t, s.flow)
			s.runs(t, c, lead)
			s.before(c)
			c.update(t, map[string]any{"status": "review"})
			for range 2 { // the first finds the PR merged
				c.w.e.Delivery.Tick(c.w.ctx)
			}
			lead.expectSend("可以收尾")
		})
	}
}

// TestPRConflictGoesBack: a PR that conflicts with its base is no CI matter: the lead gets it back, finish and
// merge_pr say so.
func TestPRConflictGoesBack(t *testing.T) {
	c, lead := tickedCase(t, "auto")
	c.update(t, map[string]any{"status": "review", "summary": ""})
	c.set(func(gh *fakeGitHub) { gh.conflicting = true })
	if res := lead.call("merge_pr", map[string]any{}); res.Ok || !strings.Contains(text(res), "PR 与基准分支有冲突，无法合并：o/r") {
		t.Fatalf("merge_pr %v %q", res.Ok, text(res))
	}
	recordFlows(t, c.w, c.thread.ID, "pr")
	if got := text(lead.mustCall("finish", map[string]string{"summary": "做完了"})); !strings.Contains(got, "cannot end yet: PR 与基准分支有冲突") {
		t.Fatalf("finish %q", got)
	}
	c.w.e.Delivery.Tick(c.w.ctx)
	lead.expectSend("[Thread #1 · PR 有冲突]")
	if v := c.view(t); v.Status != "running" || c.mergesSent() != 0 {
		t.Fatalf("%s merges %d", v.Status, c.mergesSent())
	}
}

// TestChecksReadForThePage: GET checks asks GitHub then and there; what cannot be read is an empty list.
func TestChecksReadForThePage(t *testing.T) {
	c := newAcceptCase(t, "pr", "running")
	read := func() []core.CheckView {
		t.Helper()
		var got []core.CheckView
		c.b.must(200, "GET", "/api/threads/"+c.thread.ID+"/checks", nil, &got)
		return got
	}
	c.w.e.Delivery.ChecksTTL = 0 // each reads anew
	c.setChecks(red)
	if got := read(); len(got) != 1 || got[0].Name != "verify" || got[0].Conclusion != "failure" || got[0].URL != "https://ci/9" {
		t.Fatalf("%+v", got)
	}
	empty := func(when string) {
		t.Helper()
		if got := read(); got == nil || len(got) != 0 {
			t.Fatalf("%s: %+v", when, got)
		}
	}
	c.w.e.Delivery.ChecksTimeout = 200 * time.Millisecond
	c.setLatency(2 * time.Second)
	start := time.Now()
	empty("GitHub does not answer in time")
	if took := time.Since(start); took > time.Second {
		t.Fatalf("answered after %v", took)
	}
	c.setLatency(0)
	c.w.e.Delivery.ChecksTimeout = 5 * time.Second
	for _, status := range []int{403, 500} { // 403: the App may not read checks
		c.set(func(gh *fakeGitHub) {
			gh.intercept = func(w http.ResponseWriter, r *http.Request) bool {
				if !strings.HasSuffix(r.URL.Path, "/check-runs") {
					return false
				}
				w.WriteHeader(status)
				return true
			}
		})
		empty(fmt.Sprint(status))
	}
	c.set(func(gh *fakeGitHub) { gh.intercept = nil })
	if got := read(); len(got) != 1 {
		t.Fatalf("readable again: %+v", got)
	}
	if _, err := store.Exec(c.w.ctx, c.w.e.Core.Pool, `UPDATE at_thread_repos SET pr_number = NULL WHERE thread_id = $1`, c.thread.ID); err != nil {
		t.Fatal(err)
	}
	empty("no pull request")
}

// TestChecksShared: requests at the same time share one read, and its answer serves for ChecksTTL.
func TestChecksShared(t *testing.T) {
	c := newAcceptCase(t, "pr", "running")
	c.setChecks(red)
	reads := func() (n int) { c.set(func(gh *fakeGitHub) { n = gh.checkReads }); return n }
	c.setLatency(100 * time.Millisecond)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if got := c.w.e.Delivery.PRChecks(c.w.ctx, c.row(t)); len(got) != 1 {
				t.Errorf("%+v", got)
			}
		})
	}
	wg.Wait()
	c.setLatency(0)
	c.b.must(200, "GET", "/api/threads/"+c.thread.ID+"/checks", nil, nil)
	if n := reads(); n != 1 {
		t.Fatalf("%d reads", n)
	}
}

// TestFlowRecordedWithoutCI: a flow 2.2.4 recorded has no ci: checks, in the view and for the lead, whatever mode
// its project still stores.
func TestFlowRecordedWithoutCI(t *testing.T) {
	c := newBranchMergeCase(t)
	for _, q := range []string{`UPDATE at_threads SET flows = '[{"id": "wf", "name": "旧", "delivery": "auto"}]'`,
		`UPDATE at_projects SET delivery = jsonb_set(delivery, '{ci,mode}', '"background"')`} {
		if _, err := store.Exec(c.w.ctx, c.w.e.Core.Pool, q); err != nil {
			t.Fatal(err)
		}
	}
	var v core.ThreadView
	c.b.must(200, "GET", "/api/threads/"+c.thread.ID, nil, &v)
	if v.Delivery != (core.ThreadDelivery{Value: "auto", CI: "checks", Source: "flow"}) || v.Flows[0].CI != "checks" {
		t.Fatalf("%+v %+v", v.Delivery, v.Flows)
	}
}

// TestDeliveryAndCIFromDifferentFlows: the delivery and the CI mode are each the strictest of the recorded
// flows; update_plan and open_pr name the flow behind each, and other flows may loosen only the CI mode.
func TestDeliveryAndCIFromDifferentFlows(t *testing.T) {
	c := newAbsorbedCase(t)
	c.changed("src/a.go", "blob-a2", "blob-a1")
	add := func(name, delivery, ci string) {
		c.b.must(201, "POST", "/api/workflows", map[string]any{"name": name, "delivery": delivery, "ci": ci, "steps": []map[string]any{{"id": "a", "name": "做"}}}, nil)
	}
	add("验收", "manual", "off")
	add("快", "auto", "background")
	plan := func(names ...string) map[string]any {
		return map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}, "flows": names}
	}
	says := func(got string) {
		t.Helper()
		for _, want := range []string{`delivered as manual (by workflow "验收")`, `GitHub CI: background (by workflow "快"). Do not wait for GitHub CI`} {
			if !strings.Contains(got, want) {
				t.Fatalf("%q lacks %q", got, want)
			}
		}
	}
	says(text(c.lead.mustCall("update_plan", plan("验收", "快"))))
	if v := c.view(t); v.Delivery != (core.ThreadDelivery{Value: "manual", CI: "background", Source: "flow"}) {
		t.Fatalf("%+v", v.Delivery)
	}
	if res := c.lead.call("update_plan", plan("快")); res.Ok || !strings.Contains(text(res), "stays delivered as manual") {
		t.Fatalf("ok %v %q", res.Ok, text(res))
	}
	// The CI mode is the lead's own business: it may change either way.
	if got := text(c.lead.mustCall("update_plan", plan("验收"))); !strings.Contains(got, `GitHub CI: off (by workflow "验收")`) {
		t.Fatalf("%q", got)
	}
	says(text(c.lead.mustCall("update_plan", plan("验收", "快"))))
	says(text(c.lead.mustCall("open_pr", map[string]any{"title": "改", "body": "改好了"})))
}

// TestCIPrompt: the prompts of a lead reopened, and of a run started, after the flow was recorded say what
// its workflow asks about GitHub CI and which one does; a member is told only when the thread does not wait for it.
func TestCIPrompt(t *testing.T) {
	for _, s := range []struct{ ci, lead, member string }{
		{"checks", "Before you merge or wrap up, see the PR's GitHub checks pass yourself", ""},
		{"background", "Do not wait for GitHub CI", "does not wait for GitHub CI"},
		{"off", "Neither look at GitHub CI nor wait for it", "does not wait for GitHub CI"},
	} {
		t.Run(s.ci, func(t *testing.T) {
			rt := startRunTeam(t)
			recordFlows(t, rt.w, rt.thread.ID, "pr/"+s.ci)
			check := func(o protocol.SessionOpen, want string) {
				t.Helper()
				head := "## GitHub CI: " + s.ci + ` (by workflow "pr/` + s.ci + `")`
				got := *o.Claude.SystemAppend
				if strings.Contains(got, head) != (want != "") || !strings.Contains(got, want) || (want == "" && strings.Contains(got, "## GitHub CI")) {
					t.Fatalf("prompt lacks %q %q (or has it)", head, want)
				}
			}
			_, a1, open := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "做", ReadOnly: true})
			check(open, s.member)
			handIn(a1, "好了")
			rt.lead.expectSend("[Agent a1 · completed]")
			rt.b.must(200, "POST", "/api/threads/"+rt.thread.ID+"/complete", map[string]any{}, nil)
			rt.b.must(202, "POST", "/api/conversations/"+rt.thread.ID+"/messages", map[string]any{"content": "再看看"}, nil)
			_, open = expectOpen(t, rt.w, rt.n, "lead-1")
			check(open, s.lead)
		})
	}
}

// TestWorkflowCI: a flow's ci is checks unless given; an update without it (an older client) keeps it; an
// unknown one is refused; the templates ask for checks.
func TestWorkflowCI(t *testing.T) {
	b := newWorld(t, nil).signUp("wf-ci@example.com")
	flow := func(ci string) map[string]any {
		m := map[string]any{"name": "流程", "steps": []map[string]any{{"id": "a", "name": "做"}}}
		if ci != "" {
			m["ci"] = ci
		}
		return m
	}
	var f workflows.Flow
	is := func(want string) {
		t.Helper()
		if f.CI != want {
			t.Fatalf("ci %q, want %q", f.CI, want)
		}
	}
	b.must(201, "POST", "/api/workflows", flow(""), &f)
	is("checks")
	for _, ci := range []string{"background", "", "off", ""} {
		want := cmp.Or(ci, f.CI)
		b.must(200, "PUT", "/api/workflows/"+f.ID, flow(ci), &f)
		is(want)
	}
	b.must(422, "PUT", "/api/workflows/"+f.ID, flow("later"), nil)
	var list struct{ Workflows []workflows.Flow }
	b.must(200, "GET", "/api/workflows", nil, &list)
	for _, w := range list.Workflows {
		if want := map[bool]string{true: "off", false: "checks"}[w.ID == f.ID]; w.CI != want {
			t.Errorf("%s: %q, want %q", w.Name, w.CI, want)
		}
	}
	for _, tpl := range workflows.Templates() {
		if tpl.CI != "checks" {
			t.Errorf("template %s: %q", tpl.Key, tpl.CI)
		}
	}
}

// TestWorkflowNoDelivery: a flow may have no delivery step. It has one unless no_delivery says otherwise; an update
// without no_delivery keeps it as it is, but a client that does not know it (2.2.4 too) gives the step back by
// choosing pr, auto or manual.
func TestWorkflowNoDelivery(t *testing.T) {
	w := newWorld(t, nil)
	b := w.signUp("wf-none@example.com")
	var f workflows.Flow
	body := func(kv ...any) map[string]any {
		m := map[string]any{"name": "流程", "steps": []map[string]any{{"id": "a", "name": "做"}}}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	is := func(when, delivery, ci string, none bool) {
		t.Helper()
		if f.Delivery != delivery || f.CI != ci || f.NoDelivery != none {
			t.Fatalf("%s: %s %s %v, want %s %s %v", when, f.Delivery, f.CI, f.NoDelivery, delivery, ci, none)
		}
	}
	put := func(kv ...any) { t.Helper(); b.must(200, "PUT", "/api/workflows/"+f.ID, body(kv...), &f) }
	b.must(201, "POST", "/api/workflows", body("no_delivery", true, "delivery", "manual"), &f)
	is("created without", "report", "off", true)
	put()
	is("not given", "report", "off", true)
	put("delivery", "report")
	is("report from an older client", "report", "off", true)
	put("delivery", "auto")
	is("auto from an older client", "auto", "checks", false)
	put("no_delivery", true, "delivery", "auto", "ci", "checks")
	is("taken away", "report", "off", true)
	put("no_delivery", false)
	is("added back", "pr", "checks", false)
	put("no_delivery", true)

	// After a rollback 2.2.4 writes delivery only.
	for _, c := range []struct {
		delivery string
		none     bool
	}{{"report", true}, {"manual", false}} {
		if _, err := store.Exec(w.ctx, w.e.Core.Pool, `UPDATE at_workflows SET delivery = $2 WHERE id = $1`, f.ID, c.delivery); err != nil {
			t.Fatal(err)
		}
		var list struct{ Workflows []workflows.Flow }
		b.must(200, "GET", "/api/workflows", nil, &list)
		for _, x := range list.Workflows {
			if x.ID == f.ID && (x.Delivery != c.delivery || x.NoDelivery != c.none) {
				t.Fatalf("2.2.4 saved %s: %+v", c.delivery, x)
			}
		}
	}
	f = workflows.Flow{}
	b.must(201, "POST", "/api/workflows", map[string]any{"name": "另一个", "steps": body()["steps"]}, &f)
	is("created", "pr", "checks", false)
	for _, tpl := range workflows.Templates() {
		if tpl.NoDelivery {
			t.Errorf("template %s has no delivery step", tpl.Key)
		}
	}
}

// TestFinishWithoutDeliveryStep: a thread that works by such a flow alone ends with finish, its changes left on
// the thread branch; with another flow that one decides, and the first cannot loosen it.
func TestFinishWithoutDeliveryStep(t *testing.T) {
	c := newAbsorbedCase(t)
	c.changed("src/a.go", "blob-a2", "blob-a1")
	for name, extra := range map[string]map[string]any{"日常": {"no_delivery": true}, "验收": {"delivery": "manual"}} {
		m := map[string]any{"name": name, "steps": []map[string]any{{"id": "a", "name": "做"}}}
		for k, v := range extra {
			m[k] = v
		}
		c.b.must(201, "POST", "/api/workflows", m, nil)
	}
	plan := func(names ...string) map[string]any {
		return map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}, "flows": names}
	}
	got := text(c.lead.mustCall("update_plan", plan("日常")))
	for _, want := range []string{`delivered as report (workflow "日常" has no delivery step)`, `GitHub CI: off (workflow "日常" has no delivery step)`} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q lacks %q", got, want)
		}
	}
	turnStarted(c.lead)
	if got := text(c.lead.mustCall("finish", map[string]string{"summary": "做完了"})); !strings.Contains(got, "has no delivery step, so no PR is needed") || !strings.Contains(got, "The end conditions hold") {
		t.Fatalf("finish %q", got)
	}
	if r := finalReports(t, c.w); len(r) != 1 || !strings.Contains(r[0], "这个任务的流程没有交付步骤，改动没有开 PR，留在任务分支 "+c.thread.Branch) {
		t.Fatalf("final report %q", r)
	}
	if got := text(c.lead.mustCall("update_plan", plan("日常", "验收"))); !strings.Contains(got, `delivered as manual (by workflow "验收")`) {
		t.Fatalf("%q", got)
	}
	if res := c.lead.call("update_plan", plan("日常")); res.Ok || !strings.Contains(text(res), "stays delivered as manual") {
		t.Fatalf("loosened: %v %q", res.Ok, text(res))
	}
}

// TestFinishWithoutChanges: a thread that changed no code ends with finish, however its flow delivers.
func TestFinishWithoutChanges(t *testing.T) {
	for _, flow := range []string{"", "pr", "auto", "manual", "report", "none"} {
		t.Run(flow, func(t *testing.T) {
			tm := startTeam(t)
			handIn(tm.dev, "查完了")
			tm.lead.expectSend("[Agent a1 · completed]")
			planDone(tm.lead)
			if flow != "" {
				recordFlows(t, tm.w, tm.thread.ID, flow)
			}
			finishInTurn(t, tm.lead, "结论", "好了", func() string { st, _ := threadStatus(tm); return st })
		})
	}
}
