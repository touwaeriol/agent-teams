package engine_test

import (
	"cmp"
	"net/http"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/workflows"
)

// How a thread treats GitHub CI comes from its recorded workflows, never from the project (#188); what
// each mode does to a run's merge, the reminders and the failures is in the other files of this package.

// projectCI stores a CI mode on every project, as 2.2.4 did.
func projectCI(t *testing.T, w *world, mode string) {
	t.Helper()
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `UPDATE at_projects SET delivery = jsonb_set(delivery, '{ci,mode}', to_jsonb($1::text))`, mode); err != nil {
		t.Fatal(err)
	}
}

func isMethod(method, pathPart string) func(r *http.Request) bool {
	return func(r *http.Request) bool { return r.Method == method && strings.Contains(r.URL.Path, pathPart) }
}

// during holds the first request matching when, runs do meanwhile and lets it go on.
func (c *acceptCase) during(when func(r *http.Request) bool, start, do func()) {
	reached, done := make(chan struct{}), make(chan struct{})
	c.once(when, func() { close(reached); <-done })
	start()
	<-reached
	do()
	close(done)
}

// TestProjectCIModeNotRead: without a recorded flow a thread waits for the checks, whatever mode its
// project still stores: the merge of a run's branch and the pull request.
func TestProjectCIModeNotRead(t *testing.T) {
	t.Run("merge_branch", func(t *testing.T) {
		c := newBranchMergeCase(t, "")
		projectCI(t, c.w, "background")
		if out := mergeResult(t, c.lead.mustCall("merge_branch", map[string]any{"source": "feature/x"})); out.Status != protocol.MergeBranchResultStatusCiRunning {
			t.Fatalf("result %+v", out)
		}
	})
	t.Run("pull request", func(t *testing.T) {
		c, lead := newDeliveryCase(t)
		projectCI(t, c.w, "off")
		c.setChecks(running)
		c.update(t, map[string]any{"status": "review"})
		c.unmerged(t, "running checks")
		c.checks("success")
		lead.expectSend("[Thread #1 · 可以收尾] 任务的结束条件已经满足（PR 检查已通过")
	})
}

// TestFlowRecordedWithoutCIWaits: a flow 2.2.4 recorded has no ci: checks, also in the view.
func TestFlowRecordedWithoutCIWaits(t *testing.T) {
	c := newBranchMergeCase(t, "")
	projectCI(t, c.w, "background")
	if _, err := store.Exec(c.w.ctx, c.w.e.Core.Pool, `UPDATE at_threads SET flows = '[{"id": "wf", "name": "旧", "delivery": "auto"}]'`); err != nil {
		t.Fatal(err)
	}
	var v core.ThreadView
	c.b.must(200, "GET", "/api/threads/"+c.thread.ID, nil, &v)
	if v.Delivery != (core.ThreadDelivery{Value: "auto", CI: "checks", Source: "flow"}) || v.Flows[0].CI != "checks" {
		t.Fatalf("%+v %+v", v.Delivery, v.Flows)
	}
	if out := mergeResult(t, c.lead.mustCall("merge_branch", map[string]any{"source": "feature/x"})); out.Status != protocol.MergeBranchResultStatusCiRunning {
		t.Fatalf("result %+v", out)
	}
}

// TestCIOffWatchesNothing: under off a run's branch is merged at once and its commit is not watched.
func TestCIOffWatchesNothing(t *testing.T) {
	c := newBranchMergeCase(t, "off")
	c.gh.mu.Lock()
	c.gh.anyChecks = red
	c.gh.mu.Unlock()
	if out := mergeResult(t, c.lead.mustCall("merge_branch", map[string]any{"source": "feature/x"})); out.Status != protocol.MergeBranchResultStatusMerged {
		t.Fatalf("result %+v", out)
	}
	if n := openWatches(t, c.w); n != 0 {
		t.Fatalf("%d commits watched", n)
	}
}

// TestCIOffReminder: under off the reminder does not claim the checks passed.
func TestCIOffReminder(t *testing.T) {
	c, lead := newDeliveryCase(t, "pr/off")
	c.setChecks(red)
	c.update(t, map[string]any{"status": "review"})
	if note := lead.expectSend("可以收尾"); !strings.Contains(note.Text, "不看 GitHub CI") || strings.Contains(note.Text, "检查已通过") {
		t.Fatalf("reminder %q", note.Text)
	}
}

// TestDeliveryAndCIFromDifferentFlows: the delivery and the CI mode are each the strictest of the recorded
// flows; update_plan and open_pr name the flow behind each, and other flows may loosen neither.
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
		for _, want := range []string{`delivered as manual (by workflow "验收")`, `GitHub CI: background (by workflow "快"). Nothing waits`} {
			if !strings.Contains(got, want) {
				t.Fatalf("%q lacks %q", got, want)
			}
		}
	}
	says(text(c.lead.mustCall("update_plan", plan("验收", "快"))))
	if v := c.view(t); v.Delivery != (core.ThreadDelivery{Value: "manual", CI: "background", Source: "flow"}) {
		t.Fatalf("%+v", v.Delivery)
	}
	res := c.lead.call("update_plan", plan("验收"))
	if got := text(res); res.Ok || !strings.Contains(got, "GitHub CI from background to off") || strings.Contains(got, "the delivery from") ||
		!strings.Contains(got, `with GitHub CI background (by workflow "快")`) {
		t.Fatalf("ok %v %q", res.Ok, got)
	}
	res = c.lead.call("update_plan", plan("快"))
	if got := text(res); res.Ok || !strings.Contains(got, "the delivery from manual to auto") || strings.Contains(got, "GitHub CI from") {
		t.Fatalf("ok %v %q", res.Ok, got)
	}
	says(text(c.lead.mustCall("open_pr", map[string]any{"title": "改", "body": "改好了"})))
}

// TestCITightenedWhileMerging: a flow that waits for the checks, recorded while merge_pr is at work under
// background: what is not sent yet is not merged; the lead is reminded once the checks pass.
func TestCITightenedWhileMerging(t *testing.T) {
	c, lead := newMergeCase(t)
	recordFlows(t, c.w, c.thread.ID, "auto/background")
	c.setChecks(running)
	var call string
	c.during(isMethod("GET", "/pulls/"), func() { call = lead.startCall("merge_pr", "{}") }, func() { c.follow(lead, "auto/checks") })
	if res := lead.result(call); res.Ok || !strings.Contains(text(res), "对 GitHub CI 更严的流程") || !strings.Contains(text(res), "再次调用 merge_pr") || c.mergesSent() != 0 {
		t.Fatalf("ok %v %q merges %d", res.Ok, text(res), c.mergesSent())
	}
	if res := lead.call("merge_pr", map[string]any{}); res.Ok || !strings.Contains(text(res), `GitHub CI: checks (by workflow "流程 auto/checks")`) {
		t.Fatalf("ok %v %q", res.Ok, text(res))
	}
	c.checks("success")
	c.w.e.Delivery.Tick(c.w.ctx)
	lead.expectSend("[Thread #1 · 可以合并] PR 检查已通过")
	lead.mustCall("merge_pr", map[string]any{})
}

// TestCITightenedWhileAccepted: the same while the user's acceptance is carried out: the acceptance stays
// and the platform merges once the checks pass.
func TestCITightenedWhileAccepted(t *testing.T) {
	c, lead := newMergeCase(t)
	recordFlows(t, c.w, c.thread.ID, "pr/background")
	c.setChecks(running)
	c.during(isMethod("GET", "/pulls/"), func() { c.accept(t) }, func() { c.follow(lead, "pr/checks") })
	if v := c.stays(t, "review", 700*time.Millisecond); v.PRState != "accepting" || v.MergeError != nil || c.mergesSent() != 0 {
		t.Fatalf("%q %q merges %d", v.PRState, mergeError(v), c.mergesSent())
	}
	c.checks("success")
	c.w.e.Delivery.Tick(c.w.ctx)
	c.waitFor(t, "merged once the checks pass", func(v core.ThreadView) bool { return v.PRState == "merged" })
}

// TestCITightenedAfterFinish: finish went through without the checks, then the same turn records a flow that
// waits for them: the thread does not end before they pass.
func TestCITightenedAfterFinish(t *testing.T) {
	c, lead := newDeliveryCase(t, "pr/background")
	c.setChecks(running)
	c.update(t, map[string]any{"status": "review"})
	lead.expectSend("可以收尾")
	turnStarted(lead)
	if got := text(lead.mustCall("finish", map[string]string{"summary": "做完了"})); !strings.Contains(got, "The end conditions hold") {
		t.Fatalf("finish %q", got)
	}
	c.follow(lead, "pr/checks")
	finalReply(lead, "好了")
	c.unmerged(t, "the turn")
	c.checks("success")
	lead.expectSend("（PR 检查已通过")
}

// TestCITightenedWhileMergingBranch: recorded while merge_branch trial-merges, the flow holds for that merge:
// it waits for CI. The other way round (the first flow recorded, background) it no longer waits.
func TestCITightenedWhileMergingBranch(t *testing.T) {
	for _, s := range []struct {
		before, now string
		want        protocol.MergeBranchResultStatus
	}{
		{"background", "checks", protocol.MergeBranchResultStatusCiRunning},
		{"", "background", protocol.MergeBranchResultStatusMerged},
	} {
		t.Run(s.now, func(t *testing.T) {
			c := newTickedMergeCase(t, s.before)
			a := &acceptCase{gh: c.gh}
			var call string
			a.during(isMethod("POST", "/merges"), func() { call = c.lead.startCall("merge_branch", `{"source": "feature/x"}`) },
				func() { recordFlows(t, c.w, c.thread.ID, "pr/"+s.now) })
			if out := mergeResult(t, c.lead.result(call)); out.Status != s.want {
				t.Fatalf("result %+v", out)
			}
			if n := openWatches(t, c.w); (n > 0) != (s.now == "background") {
				t.Fatalf("%d commits watched", n)
			}
		})
	}
}

// TestCIPrompt: the prompts of a lead reopened, and of a run started, after the flow was recorded say how
// the thread treats GitHub CI and which workflow decides it; a thread that waits for it has no such section.
func TestCIPrompt(t *testing.T) {
	for _, s := range []struct{ ci, lead, member string }{
		{"background", "GitHub CI runs in the background", "GitHub CI is a backstop"},
		{"off", "The platform does not read GitHub CI for this thread", "The platform does not read GitHub CI for this thread"},
		{"checks", "", ""},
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
// unknown one is refused; the templates wait for the checks.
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
