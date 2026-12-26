package engine_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/workflows"
)

// newDeliveryCase is a running thread with an open PR whose checks pass, in a project with
// policy, delivered as choice (the user's, ” = none) and flows (deliveries) say; its lead is live.
func newDeliveryCase(t *testing.T, policy, choice string, flows ...string) (*acceptCase, *fakeAgent) {
	t.Helper()
	c := newAcceptCase(t, policy, "running")
	lead, _ := expectOpen(t, c.w, c.n, "lead-1")
	c.checks("success")
	fs := []core.ThreadFlow{}
	for _, d := range flows {
		fs = append(fs, core.ThreadFlow{ID: "wf_" + d, Name: d, Delivery: d})
	}
	raw, _ := json.Marshal(fs)
	c.update(t, map[string]any{"delivery": choice, "flows": string(raw)})
	return c, lead
}

func (c *acceptCase) deliver(t *testing.T, as string) core.ThreadView {
	t.Helper()
	var v core.ThreadView
	c.b.must(200, "PATCH", "/api/threads/"+c.thread.ID, map[string]any{"delivery": as}, &v)
	return v
}

func (c *acceptCase) mergesSent() int {
	c.gh.mu.Lock()
	defer c.gh.mu.Unlock()
	return c.gh.mergesSent
}

func (c *acceptCase) requests() int {
	c.gh.mu.Lock()
	defer c.gh.mu.Unlock()
	return c.gh.requests
}

// unmerged lets the merge loop run a while and fails when it merged or ended the thread.
func (c *acceptCase) unmerged(t *testing.T, after string) {
	t.Helper()
	v := c.stays(t, "review", 700*time.Millisecond)
	if n := c.mergesSent(); n != 0 || v.PRState != "open" || v.FinishReadyAt != nil {
		t.Fatalf("after %s: merges %d pr_state %q ready %v", after, n, v.PRState, v.FinishReadyAt)
	}
}

// TestManualNeverMergedAutomatically: however a thread comes to be delivered as manual, the merge
// loop, a check webhook, the lead's finish, a resubmission and naming a looser flow merge nothing;
// only the user's acceptance does, once.
func TestManualNeverMergedAutomatically(t *testing.T) {
	for name, s := range map[string]struct {
		policy, choice string
		flows          []string
	}{
		"the project":            {"manual", "", nil},
		"the thread":             {"auto", "manual", []string{"auto"}},
		"a flow":                 {"auto", "", []string{"auto", "manual"}},
		"a report's PR":          {"manual", "", []string{"report"}},
		"follow":                 {"manual", "", []string{"follow", "auto"}},
		"a flow of a newer kind": {"auto", "", []string{"later"}},
	} {
		t.Run(name, func(t *testing.T) {
			c, lead := newDeliveryCase(t, s.policy, s.choice, s.flows...)
			c.update(t, map[string]any{"status": "review"})
			c.unmerged(t, "the merge loop")
			if err := c.w.e.Delivery.GitHubEvent(c.w.ctx, "check_suite", json.RawMessage(`{}`)); err != nil {
				t.Fatal(err)
			}
			c.unmerged(t, "a webhook")
			var f workflows.Flow
			c.b.must(201, "POST", "/api/workflows", map[string]any{"name": "快", "delivery": "auto", "steps": []map[string]any{{"id": "a", "name": "做"}}}, &f)
			steps := []map[string]string{{"title": "做", "status": "done"}}
			if s.choice == "" || len(s.flows) == 0 {
				if res := lead.call("update_plan", map[string]any{"steps": steps, "flows": []string{"快"}}); res.Ok {
					t.Fatal("a looser flow accepted")
				}
			}
			lead.mustCall("update_plan", map[string]any{"steps": steps})
			if got := text(lead.mustCall("finish", map[string]string{"summary": "做完了"})); !strings.Contains(got, "waiting for the user's acceptance") {
				t.Fatalf("finish %q", got)
			}
			c.unmerged(t, "finish")
			c.reject(t)
			lead.expectSend("验收未通过")
			lead.mustCall("open_pr", map[string]any{"title": "Acc", "body": "改好了"})
			c.unmerged(t, "a resubmission")
			c.accept(t)
			c.waitFor(t, "merged once accepted", func(v core.ThreadView) bool { return v.PRState == "merged" })
			if n := c.mergesSent(); n != 1 {
				t.Fatalf("merges %d", n)
			}
		})
	}
}

// TestThreadDeliveryAhead: auto and pr chosen for a thread or by its flows go ahead of the
// project; the PR of a report thread goes by it.
func TestThreadDeliveryAhead(t *testing.T) {
	for name, s := range map[string]struct {
		policy, choice string
		flows          []string
		merges         int
	}{
		"thread auto":   {"manual", "auto", nil, 1},
		"flow auto":     {"manual", "", []string{"auto"}, 1},
		"report's PR":   {"auto", "report", nil, 1},
		"thread pr":     {"auto", "pr", []string{"manual"}, 0},
		"flow pr":       {"auto", "", []string{"auto", "pr"}, 0},
		"report, by pr": {"pr", "", []string{"report"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newDeliveryCase(t, s.policy, s.choice, s.flows...)
			c.update(t, map[string]any{"status": "review"})
			v := c.waitFor(t, "ready", func(v core.ThreadView) bool { return v.FinishReadyAt != nil })
			if n := c.mergesSent(); n != s.merges || (v.PRState == "merged") != (s.merges == 1) || v.Status != "review" {
				t.Fatalf("merges %d pr_state %q status %s", n, v.PRState, v.Status)
			}
		})
	}
}

// TestDeliveryToAuto: an acceptance the user turns into auto is merged at once by the platform;
// that merge is no acceptance, so the lead still wraps up.
func TestDeliveryToAuto(t *testing.T) {
	c, lead := newDeliveryCase(t, "manual", "")
	c.update(t, map[string]any{"status": "review"})
	c.unmerged(t, "the merge loop")
	c.deliver(t, "auto")
	c.waitFor(t, "merged", func(v core.ThreadView) bool { return v.PRState == "merged" })
	lead.expectSend("（平台）[Thread #1 · 可以收尾]")
	c.stays(t, "review", 500*time.Millisecond)
	if n := c.mergesSent(); n != 1 {
		t.Fatalf("merges %d", n)
	}
}

// TestDeliveryToManualBeforeMerge: turned to manual (the thread, or its project) while the loop is
// reading the checks for an automatic merge, nothing is merged; the acceptance then merges it.
func TestDeliveryToManualBeforeMerge(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, c *acceptCase){
		"thread": func(t *testing.T, c *acceptCase) { c.deliver(t, "manual") },
		"project": func(t *testing.T, c *acceptCase) {
			c.b.must(200, "PATCH", "/api/projects/"+c.thread.ProjectID, map[string]any{"merge_policy": "manual"}, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newDeliveryCase(t, "auto", "")
			c.setLatency(300 * time.Millisecond) // the checks take ≥ 2 requests, then the merge
			before := c.requests()
			c.update(t, map[string]any{"status": "review"})
			eventually(t, "the loop reads the PR", func() bool { return c.requests() > before })
			change(t, c)
			time.Sleep(2 * time.Second) // the step in flight gets past its checks
			c.unmerged(t, "the change")
			c.setLatency(0)
			c.accept(t)
			c.waitFor(t, "merged once accepted", func(v core.ThreadView) bool { return v.PRState == "merged" })
			if n := c.mergesSent(); n != 1 {
				t.Fatalf("merges %d", n)
			}
		})
	}
}

// TestDeliveryToManualDuringMerge: a merge already sent to GitHub stands and is recorded; it is no
// acceptance.
func TestDeliveryToManualDuringMerge(t *testing.T) {
	c, _ := newDeliveryCase(t, "auto", "")
	c.set(func(gh *fakeGitHub) { gh.mergeDelay = time.Second })
	c.update(t, map[string]any{"status": "review"})
	eventually(t, "merge sent", func() bool { return c.mergesSent() == 1 })
	c.deliver(t, "manual")
	v := c.waitFor(t, "recorded", func(v core.ThreadView) bool { return v.PRState == "merged" })
	if v.Status != "review" || v.MergeError != nil || c.mergesSent() != 1 {
		t.Fatalf("%s %q merges %d", v.Status, mergeError(v), c.mergesSent())
	}
}

// TestDeliveryToManualBetweenRepos: turned to manual while the first of two repositories' PRs is
// being merged, the second stays open for the user; the acceptance merges only that one.
func TestDeliveryToManualBetweenRepos(t *testing.T) {
	c, _ := newDeliveryCase(t, "auto", "")
	var project struct {
		Repos []map[string]any `json:"repos"`
	}
	c.b.must(200, "GET", "/api/projects/"+c.thread.ProjectID, nil, &project)
	repos := []map[string]any{{"repo": "o/r", "git_connection_id": project.Repos[0]["git_connection_id"]},
		{"repo": "o/web", "git_connection_id": project.Repos[0]["git_connection_id"]}}
	c.b.must(200, "PATCH", "/api/projects/"+c.thread.ProjectID, map[string]any{"repos": repos}, nil)
	c.w.e.Orch.WarmProject(c.w.ctx, c.thread.ProjectID) // as opening a thread does
	c.gh.setRefIn("o/web", c.thread.Branch, "sha-web")
	n := c.gh.openPRByHand("o/web", c.thread.Branch, "main")
	if err := c.w.e.Core.InTx(c.w.ctx, func(tx *core.Tx) error {
		if err := core.MarkThreadBranch(c.w.ctx, tx, c.thread.ID, "o/web", "main"); err != nil {
			return err
		}
		return core.SetThreadRepoPR(c.w.ctx, tx, c.thread.ID, "o/web", n, prURL("o/web", n))
	}); err != nil {
		t.Fatal(err)
	}
	states := func(v core.ThreadView) string {
		out := []string{}
		for _, r := range v.Repos {
			out = append(out, r.Repo+":"+r.PRState)
		}
		return strings.Join(out, ",")
	}
	c.set(func(gh *fakeGitHub) { gh.mergeDelay = time.Second })
	c.update(t, map[string]any{"status": "review"})
	eventually(t, "first merge sent", func() bool { return c.mergesSent() == 1 })
	c.deliver(t, "manual")
	c.waitFor(t, "first merge recorded", func(v core.ThreadView) bool { return states(v) == "o/r:merged,o/web:open" })
	v := c.stays(t, "review", 1500*time.Millisecond)
	if states(v) != "o/r:merged,o/web:open" || v.PRState != "open" || c.mergesSent() != 1 {
		t.Fatalf("%s, thread %q, merges %d", states(v), v.PRState, c.mergesSent())
	}
	c.accept(t)
	v = c.waitFor(t, "done once accepted", func(v core.ThreadView) bool { return v.Status == "done" })
	if states(v) != "o/r:merged,o/web:merged" || c.mergesSent() != 2 {
		t.Fatalf("%s, merges %d", states(v), c.mergesSent())
	}
}

// TestDeliveryToManualWhenReady: a pr thread whose lead was already told to wrap up, and even
// called finish in this turn, does not end once the user wants to accept it.
func TestDeliveryToManualWhenReady(t *testing.T) {
	c, lead := newDeliveryCase(t, "pr", "")
	c.update(t, map[string]any{"status": "review"})
	lead.expectSend("（平台）[Thread #1 · 可以收尾]")
	turnStarted(lead)
	if got := text(lead.mustCall("finish", map[string]string{"summary": "做完了"})); !strings.Contains(got, "The end conditions hold") {
		t.Fatalf("finish %q", got)
	}
	c.deliver(t, "manual")
	finalReply(lead, "好了")
	c.waitFor(t, "no longer ready", func(v core.ThreadView) bool { return v.FinishReadyAt == nil })
	c.unmerged(t, "the turn")
	c.accept(t)
	c.waitFor(t, "done once accepted", func(v core.ThreadView) bool { return v.Status == "done" && v.PRState == "merged" })
}

// TestRecordedFlowsStay: a recorded flow keeps its delivery when it is edited, turned off or
// deleted, also when update_plan names it again (once however often); a new name must be one the
// project follows, and none may loosen the delivery.
func TestRecordedFlowsStay(t *testing.T) {
	tm := startTeam(t)
	dropTemplates(t, tm)
	add := func(name, delivery string) workflows.Flow {
		var f workflows.Flow
		tm.b.must(201, "POST", "/api/workflows", map[string]any{"name": name, "delivery": delivery, "steps": []map[string]any{{"id": "a", "name": "做"}}}, &f)
		return f
	}
	accept, fast := add("要验收", "manual"), add("快", "auto")
	plan := func(names ...string) map[string]any {
		return map[string]any{"steps": []map[string]string{{"title": "做", "status": "todo"}}, "flows": append([]string{}, names...)}
	}
	refused := func(why string, names ...string) {
		t.Helper()
		if res := tm.lead.call("update_plan", plan(names...)); res.Ok || !strings.Contains(text(res), why) {
			t.Fatalf("%v: %q", names, text(res))
		}
	}
	recorded := func(want ...string) {
		t.Helper()
		var v core.ThreadView
		tm.b.must(200, "GET", "/api/threads/"+tm.thread.ID, nil, &v)
		var got []string
		for _, f := range v.Flows {
			got = append(got, f.Name+":"+f.Delivery)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") || v.Delivery != (core.ThreadDelivery{Value: "manual", Source: "flow"}) {
			t.Fatalf("flows %v, delivery %+v", got, v.Delivery)
		}
	}
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"workflows_disabled": []string{accept.ID}}, nil)
	refused("it follows: 快", "要验收")
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"workflows_disabled": []string{}}, nil)
	tm.lead.mustCall("update_plan", plan("要验收", " 要验收 "))
	recorded("要验收:manual")

	refused("ask the user", "快")
	refused("ask the user")
	tm.b.must(200, "PUT", "/api/workflows/"+accept.ID, map[string]any{"name": "要验收", "delivery": "auto", "steps": accept.Steps}, nil)
	tm.lead.mustCall("update_plan", plan("要验收"))
	recorded("要验收:manual")
	tm.b.must(204, "DELETE", "/api/workflows/"+accept.ID, nil, nil)
	tm.lead.mustCall("update_plan", plan("要验收", "快"))
	recorded("要验收:manual", "快:auto")
	add("要验收", "auto") // another flow of that name
	tm.lead.mustCall("update_plan", plan("要验收"))
	recorded("要验收:manual")
	tm.b.must(204, "DELETE", "/api/workflows/"+fast.ID, nil, nil)
	refused("follows no workflow", "没有的")
}

// TestReportEndsOnItsBranch: a report thread with changes on its thread branch ends without a PR
// once its plan is done; the branch outlives the end and the archive, stays on the thread and is
// named in the final report.
func TestReportEndsOnItsBranch(t *testing.T) {
	c := newAbsorbedCase(t)
	c.changed("src/a.go", "blob-a2", "blob-a1")
	path := "/api/threads/" + c.thread.ID
	c.b.must(200, "PATCH", path, map[string]any{"delivery": "report"}, nil)
	step := func(status string) {
		c.lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "查", "status": status}}})
	}
	step("doing")
	if res := c.lead.call("finish", map[string]string{"summary": "结论"}); res.Ok {
		t.Fatalf("finished with the plan open: %q", text(res))
	}
	step("done")
	turnStarted(c.lead)
	if got := text(c.lead.mustCall("finish", map[string]string{"summary": "结论"})); !strings.Contains(got, "The end conditions hold") || !strings.Contains(got, c.thread.Branch) {
		t.Fatalf("finish %q", got)
	}
	if r := finalReports(t, c.w); len(r) != 1 || !strings.HasPrefix(r[0], "结论\n") || !strings.Contains(r[0], "没有开 PR，留在任务分支 "+c.thread.Branch+"（o/r）") {
		t.Fatalf("final report %q", r)
	}
	finalReply(c.lead, "好了")
	eventually(t, "done", func() bool { return c.status(t) == "done" })
	c.b.must(200, "POST", path+"/archive", nil, nil)
	time.Sleep(500 * time.Millisecond) // the cleanup after the end
	if _, ok := c.gh.refIn("o/r", c.thread.Branch); !ok {
		t.Fatal("thread branch deleted")
	}
	var v core.ThreadView
	c.b.must(200, "GET", path, nil, &v)
	if v.Branch != c.thread.Branch || v.PRNumber != nil || len(v.Repos) != 1 || v.Repos[0].Repo != "o/r" {
		t.Fatalf("thread %+v", v)
	}
}

// TestReportTakenBackInTurn: no longer a report when the turn that called finish ends, the thread
// does not end with changes and no PR.
func TestReportTakenBackInTurn(t *testing.T) {
	c := newAbsorbedCase(t)
	c.changed("src/a.go", "blob-a2", "blob-a1")
	path := "/api/threads/" + c.thread.ID
	c.b.must(200, "PATCH", path, map[string]any{"delivery": "report"}, nil)
	turnStarted(c.lead)
	c.lead.mustCall("finish", map[string]string{"summary": "结论"})
	c.b.must(200, "PATCH", path, map[string]any{"delivery": ""}, nil)
	finalReply(c.lead, "好了")
	time.Sleep(700 * time.Millisecond)
	if st := c.status(t); st != "running" {
		t.Fatalf("status %s", st)
	}
	if got := text(c.lead.mustCall("finish", map[string]string{"summary": "结论"})); !strings.Contains(got, "call open_pr") {
		t.Fatalf("finish %q", got)
	}
}

// flowCase is a running thread with changes on its thread branch in a project with policy; its lead
// recorded a flow delivered as delivery (” = none) with update_plan.
func newFlowCase(t *testing.T, policy, delivery string) *absorbedCase {
	t.Helper()
	c := newAbsorbedCase(t)
	c.changed("src/a.go", "blob-a2", "blob-a1")
	c.b.must(200, "PATCH", "/api/projects/"+c.view(t).ProjectID, map[string]any{"merge_policy": policy}, nil)
	plan := map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}}
	if delivery != "" {
		c.b.must(201, "POST", "/api/workflows", map[string]any{"name": "流程", "delivery": delivery, "steps": []map[string]any{{"id": "a", "name": "做"}}}, nil)
		plan["flows"] = []string{"流程"}
	}
	c.lead.mustCall("update_plan", plan)
	return c
}

func (c *absorbedCase) view(t *testing.T) core.ThreadView {
	t.Helper()
	var v core.ThreadView
	c.b.must(200, "GET", "/api/threads/"+c.thread.ID, nil, &v)
	return v
}

func (c *absorbedCase) merges() int {
	c.gh.mu.Lock()
	defer c.gh.mu.Unlock()
	return c.gh.mergesSent
}

// waits checks every place that says whether the thread's acceptance waits on the user: 等你处理
// (all projects and this one), the badges of the project and the thread, the thread's phase and
// the open notification.
func (c *absorbedCase) waits(t *testing.T, want bool) {
	t.Helper()
	n, kinds := 0, ""
	if want {
		n, kinds = 1, "acceptance"
	}
	list := func(items []core.WaitingItem) string {
		var out []string
		for _, it := range items {
			out = append(out, it.Kind)
		}
		return strings.Join(out, ",")
	}
	v := c.view(t)
	var mine orchapi.WaitingList
	c.b.must(200, "GET", "/api/me/waiting", nil, &mine)
	var page orchapi.Waiting
	c.b.must(200, "GET", "/api/projects/"+v.ProjectID+"/waiting", nil, &page)
	var p struct{ Waiting int }
	c.b.must(200, "GET", "/api/projects/"+v.ProjectID, nil, &p)
	if list(mine.Items) != kinds || list(page.Items) != kinds || p.Waiting != n || v.Counts.Waiting != n || (v.Phase.ID == "acceptance") != want {
		t.Fatalf("waits %v: mine %q page %q project %d thread %d phase %s", want, list(mine.Items), list(page.Items), p.Waiting, v.Counts.Waiting, v.Phase.ID)
	}
	eventually(t, "the notification follows", func() bool {
		var open int64
		err := c.w.e.Core.Pool.Gorm(c.w.ctx).Table("at_notification_items").
			Where("thread_id = ? AND kind = 'acceptance' AND status <> 'resolved'", c.thread.ID).Count(&open).Error
		return err == nil && int(open) == n
	})
}

func (c *absorbedCase) openPR(t *testing.T) {
	t.Helper()
	c.lead.mustCall("open_pr", map[string]any{"title": "改", "body": "完成"})
}

// TestManualFlowWaitsOnUser: a manual flow in an auto project: once its PR is open the thread
// waits on the user everywhere and nothing is merged; the acceptance merges it and ends the wait.
func TestManualFlowWaitsOnUser(t *testing.T) {
	c := newFlowCase(t, "auto", "manual")
	c.waits(t, false)
	c.openPR(t)
	time.Sleep(700 * time.Millisecond) // a few loop ticks
	c.waits(t, true)
	if v := c.view(t); v.Status != "review" || v.PRState != "open" || c.merges() != 0 {
		t.Fatalf("%s pr_state %q merges %d", v.Status, v.PRState, c.merges())
	}
	c.b.must(200, "POST", "/api/threads/"+c.thread.ID+"/accept", nil, nil)
	eventually(t, "done", func() bool { return c.status(t) == "done" })
	c.waits(t, false)
	if v := c.view(t); v.PRState != "merged" || c.merges() != 1 {
		t.Fatalf("pr_state %q merges %d", v.PRState, c.merges())
	}
}

// TestAutoFlowNeverWaits: an auto flow in a manual project is merged without the user.
func TestAutoFlowNeverWaits(t *testing.T) {
	c := newFlowCase(t, "manual", "auto")
	c.openPR(t)
	c.waits(t, false)
	eventually(t, "merged", func() bool { return c.view(t).PRState == "merged" })
	c.waits(t, false)
	if c.merges() != 1 {
		t.Fatalf("merges %d", c.merges())
	}
}

// TestReportFlowNeverWaits: a report flow in a manual project ends without a PR, its changes on the
// thread branch; nothing waits on the user.
func TestReportFlowNeverWaits(t *testing.T) {
	c := newFlowCase(t, "manual", "report")
	turnStarted(c.lead)
	c.lead.mustCall("finish", map[string]string{"summary": "结论"})
	c.waits(t, false)
	finalReply(c.lead, "好了")
	eventually(t, "done", func() bool { return c.status(t) == "done" })
	c.waits(t, false)
	if v := c.view(t); v.PRNumber != nil || c.merges() != 0 {
		t.Fatalf("PR %v merges %d", v.PRNumber, c.merges())
	}
	if _, ok := c.gh.refIn("o/r", c.thread.Branch); !ok {
		t.Fatal("thread branch deleted")
	}
}

// TestProjectPolicyChange: a new merge_policy reaches a thread in review that follows the project at
// once, without the periodic pass; one delivered by its flow or by the user's choice is left alone.
func TestProjectPolicyChange(t *testing.T) {
	for name, s := range map[string]struct {
		flow, choice string
		follows      bool
	}{"follows": {"", "", true}, "follow flow": {"follow", "", true}, "flow": {"manual", "", false}, "choice": {"", "manual", false}} {
		t.Run(name, func(t *testing.T) {
			c := newFlowCase(t, "pr", s.flow)
			c.b.must(200, "PATCH", "/api/threads/"+c.thread.ID, map[string]any{"delivery": s.choice}, nil)
			c.openPR(t)
			pid := c.view(t).ProjectID
			c.waits(t, !s.follows)
			policy := func(p string) {
				c.b.must(200, "PATCH", "/api/projects/"+pid, map[string]any{"merge_policy": p}, nil)
			}
			reviews := func() (n int64) {
				if err := c.w.e.Core.Pool.Gorm(c.w.ctx).Table("at_feed").Where("thread_id = ? AND kind = ?", c.thread.ID, core.FeedThreadReview).Count(&n).Error; err != nil {
					t.Fatal(err)
				}
				return n
			}
			policy("manual")
			c.waits(t, true)
			if n := reviews(); n != 1 {
				t.Fatalf("thread_review entries %d", n)
			}
			policy("auto")
			if !s.follows {
				time.Sleep(700 * time.Millisecond)
				c.waits(t, true)
				if c.merges() != 0 {
					t.Fatalf("merges %d", c.merges())
				}
				return
			}
			eventually(t, "merged", func() bool { return c.view(t).PRState == "merged" })
			c.waits(t, false)
		})
	}
}
