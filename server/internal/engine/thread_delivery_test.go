package engine_test

import (
	"cmp"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/workflows"
)

// newDeliveryCase is a running thread with an open PR whose checks pass, delivered as its flows
// (deliveries) say; its lead is live.
func newDeliveryCase(t *testing.T, flows ...string) (*acceptCase, *fakeAgent) {
	t.Helper()
	c := newAcceptCase(t, "pr", "running")
	lead, _ := expectOpen(t, c.w, c.n, "lead-1")
	c.checks("success")
	recordFlows(t, c.w, c.thread.ID, flows...)
	return c, lead
}

// follow has the lead record a flow "delivery" or "delivery/ci", as update_plan does; what it answered.
func (c *acceptCase) follow(lead *fakeAgent, spec string) string {
	delivery, ci, _ := strings.Cut(spec, "/")
	c.b.must(201, "POST", "/api/workflows", map[string]any{"name": "流程 " + spec, "delivery": delivery, "ci": cmp.Or(ci, "checks"), "steps": []map[string]any{{"id": "a", "name": "做"}}}, nil)
	return text(lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}, "flows": []string{"流程 " + spec}}))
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
		flows []string
	}{
		"a flow":                 {[]string{"auto", "manual"}},
		"a flow of a newer kind": {[]string{"later"}},
		"follow":                 {[]string{"follow", "auto"}},
	} {
		t.Run(name, func(t *testing.T) {
			c, lead := newDeliveryCase(t, s.flows...)
			c.update(t, map[string]any{"status": "review"})
			c.unmerged(t, "the merge loop")
			if err := c.w.e.Delivery.GitHubEvent(c.w.ctx, "check_suite", json.RawMessage(`{}`)); err != nil {
				t.Fatal(err)
			}
			c.unmerged(t, "a webhook")
			var f workflows.Flow
			c.b.must(201, "POST", "/api/workflows", map[string]any{"name": "快", "delivery": "auto", "steps": []map[string]any{{"id": "a", "name": "做"}}}, &f)
			steps := []map[string]string{{"title": "做", "status": "done"}}
			if res := lead.call("update_plan", map[string]any{"steps": steps, "flows": []string{"快"}}); res.Ok {
				t.Fatal("a looser flow accepted")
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

// TestPlatformOnlyReminds: whatever a thread nobody accepts is delivered as, passing checks merge and
// end nothing: the lead is reminded, to merge (auto) or to wrap up. The project's old policy does not count.
func TestPlatformOnlyReminds(t *testing.T) {
	for name, s := range map[string]struct {
		flows []string
		note  string
	}{
		"auto":        {[]string{"auto"}, "[Thread #1 · 可以合并] PR 检查已通过。"},
		"pr":          {[]string{"auto", "pr"}, "[Thread #1 · 可以收尾]"},
		"report's PR": {[]string{"report"}, "[Thread #1 · 可以收尾]"},
		"no flow":     {nil, "[Thread #1 · 可以收尾]"},
	} {
		t.Run(name, func(t *testing.T) {
			c, lead := newDeliveryCase(t, s.flows...)
			if _, err := store.Exec(c.w.ctx, c.w.e.Core.Pool, `UPDATE at_projects SET merge_policy = 'auto'`); err != nil {
				t.Fatal(err)
			}
			c.update(t, map[string]any{"status": "review"})
			lead.expectSend(s.note)
			v := c.stays(t, "review", 700*time.Millisecond)
			if n := c.mergesSent(); n != 0 || v.PRState != "open" || v.FinishReadyAt == nil {
				t.Fatalf("merges %d pr_state %q ready %v", n, v.PRState, v.FinishReadyAt)
			}
			if n := countMessages(t, c.w, c.thread.ID, "（平台）[Thread #1 · 可以%"); n != 1 {
				t.Fatalf("reminded %d times", n)
			}
		})
	}
}

// TestDeliveryToManualBeforeMerge: a manual flow recorded while merge_pr reads the checks: nothing is
// merged and merge_pr says why; the acceptance then merges it.
func TestDeliveryToManualBeforeMerge(t *testing.T) {
	c, lead := newDeliveryCase(t, "auto")
	c.update(t, map[string]any{"status": "review"})
	lead.expectSend("可以合并")
	c.setLatency(300 * time.Millisecond) // the checks take ≥ 2 requests, then the merge
	before := c.requests()
	call := lead.startCall("merge_pr", "{}")
	eventually(t, "merge_pr reads the PR", func() bool { return c.requests() > before })
	c.follow(lead, "manual")
	if res := lead.result(call); res.Ok || !strings.Contains(text(res), `delivered as manual (by workflow "流程 manual")`) {
		t.Fatalf("merge_pr %v %q", res.Ok, text(res))
	}
	c.unmerged(t, "the change")
	c.setLatency(0)
	c.accept(t)
	c.waitFor(t, "merged once accepted", func(v core.ThreadView) bool { return v.PRState == "merged" })
	if n := c.mergesSent(); n != 1 {
		t.Fatalf("merges %d", n)
	}
}

// TestDeliveryToManualDuringMerge: a merge already sent to GitHub stands and is recorded; it is no
// acceptance.
func TestDeliveryToManualDuringMerge(t *testing.T) {
	c, lead := newDeliveryCase(t, "auto")
	c.set(func(gh *fakeGitHub) { gh.mergeDelay = time.Second })
	c.update(t, map[string]any{"status": "review"})
	call := lead.startCall("merge_pr", "{}")
	eventually(t, "merge sent", func() bool { return c.mergesSent() == 1 })
	c.follow(lead, "manual")
	if res := lead.result(call); !res.Ok {
		t.Fatalf("merge_pr %q", text(res))
	}
	v := c.view(t)
	if v.PRState != "merged" || v.Status != "review" || v.MergeError != nil || c.mergesSent() != 1 {
		t.Fatalf("%s %q %q merges %d", v.Status, v.PRState, mergeError(v), c.mergesSent())
	}
}

// secondRepo adds the repository o/web to the project, changed on the thread branch.
func (c *acceptCase) secondRepo(t *testing.T) {
	t.Helper()
	var project struct {
		Repos []map[string]any `json:"repos"`
	}
	c.b.must(200, "GET", "/api/projects/"+c.thread.ProjectID, nil, &project)
	repos := []map[string]any{{"repo": "o/r", "git_connection_id": project.Repos[0]["git_connection_id"]},
		{"repo": "o/web", "git_connection_id": project.Repos[0]["git_connection_id"]}}
	c.b.must(200, "PATCH", "/api/projects/"+c.thread.ProjectID, map[string]any{"repos": repos}, nil)
	c.w.e.Orch.WarmProject(c.w.ctx, c.thread.ProjectID) // as opening a thread does
	c.gh.setRefIn("o/web", c.thread.Branch, "sha-web")
	if err := c.w.e.Core.InTx(c.w.ctx, func(tx *core.Tx) error {
		return core.MarkThreadBranch(c.w.ctx, tx, c.thread.ID, "o/web", "main")
	}); err != nil {
		t.Fatal(err)
	}
}

// secondPR gives the thread a pull request in a second repository, o/web.
func (c *acceptCase) secondPR(t *testing.T) int {
	t.Helper()
	c.secondRepo(t)
	n := c.gh.openPRByHand("o/web", c.thread.Branch, "main")
	if err := c.w.e.Core.InTx(c.w.ctx, func(tx *core.Tx) error {
		return core.SetThreadRepoPR(c.w.ctx, tx, c.thread.ID, "o/web", n, prURL("o/web", n))
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// prStates is "repo:pr_state,…" of the thread's repositories.
func prStates(v core.ThreadView) string {
	out := []string{}
	for _, r := range v.Repos {
		out = append(out, r.Repo+":"+r.PRState)
	}
	return strings.Join(out, ",")
}

// TestDeliveryToManualBetweenRepos: turned to manual while the first of two repositories' PRs is
// being merged, the second stays open for the user; the acceptance merges only that one.
func TestDeliveryToManualBetweenRepos(t *testing.T) {
	c, lead := newDeliveryCase(t, "auto")
	c.secondPR(t)
	c.set(func(gh *fakeGitHub) { gh.mergeDelay = time.Second })
	c.update(t, map[string]any{"status": "review"})
	call := lead.startCall("merge_pr", "{}")
	eventually(t, "first merge sent", func() bool { return c.mergesSent() == 1 })
	c.follow(lead, "manual")
	if res := lead.result(call); res.Ok || !strings.Contains(text(res), "delivered as manual") || !strings.Contains(text(res), "已合并：o/r#"+itoa(c.pr)) {
		t.Fatalf("merge_pr %v %q", res.Ok, text(res))
	}
	v := c.stays(t, "review", 1500*time.Millisecond)
	if prStates(v) != "o/r:merged,o/web:open" || v.PRState != "open" || c.mergesSent() != 1 {
		t.Fatalf("%s, thread %q, merges %d", prStates(v), v.PRState, c.mergesSent())
	}
	c.accept(t)
	v = c.waitFor(t, "done once accepted", func(v core.ThreadView) bool { return v.Status == "done" })
	if prStates(v) != "o/r:merged,o/web:merged" || c.mergesSent() != 2 {
		t.Fatalf("%s, merges %d", prStates(v), c.mergesSent())
	}
}

// TestDeliveryToManualWhenReady: a pr thread whose lead was already told to wrap up, and even
// called finish in this turn, does not end once it recorded a flow the user accepts.
func TestDeliveryToManualWhenReady(t *testing.T) {
	c, lead := newDeliveryCase(t, "pr")
	c.update(t, map[string]any{"status": "review"})
	lead.expectSend("（平台）[Thread #1 · 可以收尾]")
	turnStarted(lead)
	if got := text(lead.mustCall("finish", map[string]string{"summary": "做完了"})); !strings.Contains(got, "The end conditions hold") {
		t.Fatalf("finish %q", got)
	}
	c.follow(lead, "manual")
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
		if strings.Join(got, ",") != strings.Join(want, ",") || v.Delivery != (core.ThreadDelivery{Value: "manual", CI: "checks", Source: "flow"}) {
			t.Fatalf("flows %v, delivery %+v", got, v.Delivery)
		}
	}
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"workflows_disabled": []string{accept.ID}}, nil)
	refused("it follows: 快", "要验收")
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"workflows_disabled": []string{}}, nil)
	tm.lead.mustCall("update_plan", plan("要验收", " 要验收 "))
	recorded("要验收:manual")

	refused("stays delivered as manual", "快")
	refused("stays delivered as manual")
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
	c := newFlowCase(t, "report")
	path := "/api/threads/" + c.thread.ID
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
	c := newFlowCase(t, "report")
	c.b.must(201, "POST", "/api/workflows", map[string]any{"name": "写代码", "delivery": "pr", "steps": []map[string]any{{"id": "a", "name": "做"}}}, nil)
	turnStarted(c.lead)
	c.lead.mustCall("finish", map[string]string{"summary": "结论"})
	c.lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}, "flows": []string{"写代码"}})
	finalReply(c.lead, "好了")
	time.Sleep(700 * time.Millisecond)
	if st := c.status(t); st != "running" {
		t.Fatalf("status %s", st)
	}
	if got := text(c.lead.mustCall("finish", map[string]string{"summary": "结论"})); !strings.Contains(got, "call open_pr") {
		t.Fatalf("finish %q", got)
	}
}

// flowCase is a running thread with changes on its thread branch; its lead
// recorded a flow delivered as delivery (” = none) with update_plan.
func newFlowCase(t *testing.T, delivery string) *absorbedCase {
	t.Helper()
	c := newAbsorbedCase(t)
	c.changed("src/a.go", "blob-a2", "blob-a1")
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

// TestManualFlowWaitsOnUser: a manual flow: once its PR is open the thread
// waits on the user everywhere and nothing is merged; the acceptance merges it and ends the wait.
func TestManualFlowWaitsOnUser(t *testing.T) {
	c := newFlowCase(t, "manual")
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

// TestAutoFlowNeverWaits: an auto flow is merged by the lead, without the user.
func TestAutoFlowNeverWaits(t *testing.T) {
	c := newFlowCase(t, "auto")
	c.openPR(t)
	c.waits(t, false)
	c.lead.mustCall("merge_pr", map[string]any{})
	c.waits(t, false)
	if v := c.view(t); v.PRState != "merged" || v.Status != "review" || c.merges() != 1 {
		t.Fatalf("%s pr_state %q merges %d", v.Status, v.PRState, c.merges())
	}
}

// TestReportFlowNeverWaits: a report flow ends without a PR, its changes on the
// thread branch; nothing waits on the user.
func TestReportFlowNeverWaits(t *testing.T) {
	c := newFlowCase(t, "report")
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
