package engine_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// newMergeCase is a thread in review delivered as auto whose PR's checks pass; the merge loop runs
// only when kicked, so nothing but the test acts on the PR.
func newMergeCase(t *testing.T) (*acceptCase, *fakeAgent) {
	t.Helper()
	c := newAcceptCaseWith(t, "auto", "running", func(e *engine.Engine) { e.Delivery.PollInterval = time.Hour })
	lead, _ := expectOpen(t, c.w, c.n, "lead-1")
	c.checks("success")
	c.update(t, map[string]any{"status": "review", "summary": ""})
	return c, lead
}

// TestMergePR: the lead merges its thread's PR, once however often it calls; the thread goes on until
// it calls finish, and a lead that does not is reminded to wrap up.
func TestMergePR(t *testing.T) {
	c, lead := newMergeCase(t)
	turnStarted(lead)
	for range 2 {
		if got := text(lead.mustCall("merge_pr", map[string]any{})); !strings.Contains(got, "The PR is merged") || !strings.Contains(got, "call finish") {
			t.Fatalf("merge_pr %q", got)
		}
	}
	v := c.view(t)
	if v.Status != "review" || v.PRState != "merged" || v.Repos[0].PRState != "merged" || c.mergesSent() != 1 {
		t.Fatalf("%s %q %+v merges %d", v.Status, v.PRState, v.Repos, c.mergesSent())
	}
	finalReply(lead, "合并了")
	lead.expectSend("（平台）[Thread #1 · 可以收尾] 任务的结束条件已经满足（PR 已合并")
	c.reminded(t, 1)
	finishInTurn(t, lead, "合并了", "最终汇报：合并了", c.status(t))
}

// TestMergedByAPersonWhenReady: a lead told to merge whose PR a person merged on GitHub is told to wrap up.
func TestMergedByAPersonWhenReady(t *testing.T) {
	c, lead := newDeliveryCase(t, "auto")
	c.update(t, map[string]any{"status": "review"})
	lead.expectSend("[Thread #1 · 可以合并]")
	c.set(func(gh *fakeGitHub) { gh.pulls["o/r#"+itoa(c.pr)].merged = true })
	c.mergedWebhook(t)
	lead.expectSend("[Thread #1 · 可以收尾] 任务的结束条件已经满足（PR 已合并")
	if got := text(lead.mustCall("merge_pr", map[string]any{})); !strings.Contains(got, "The PR is merged") || c.mergesSent() != 0 {
		t.Fatalf("merge_pr %q merges %d", got, c.mergesSent())
	}
}

func (c *acceptCase) mergedWebhook(t *testing.T) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"action": "closed", "pull_request": map[string]any{"html_url": prURL("o/r", c.pr), "merged": true}})
	if err := c.w.e.Delivery.GitHubEvent(c.w.ctx, "pull_request", payload); err != nil {
		t.Fatal(err)
	}
}

// TestMergePRRefused: merge_pr merges nothing and says why (and who merges) unless the thread is
// delivered as auto, in review, with an open PR whose checks pass and no question open.
func TestMergePRRefused(t *testing.T) {
	red := []map[string]any{{"name": "verify", "status": "completed", "conclusion": "failure"}}
	for name, s := range map[string]struct {
		set    map[string]any
		before func(c *acceptCase)
		want   []string
	}{
		"pr":      {set: map[string]any{"flows": flowsJSON("auto", "pr")}, want: []string{`delivered as pr (by workflow "pr")`, "A person merges"}},
		"manual":  {set: map[string]any{"flows": flowsJSON("manual")}, want: []string{`delivered as manual (by workflow "manual")`, "The user accepts"}},
		"report":  {set: map[string]any{"flows": flowsJSON("report"), "pr_number": nil}, want: []string{`delivered as report (by workflow "report")`, "no PR is needed"}},
		"no flow": {set: map[string]any{"flows": flowsJSON()}, want: []string{"delivered as pr (no workflow is recorded)", "A person merges"}},
		"running": {set: map[string]any{"status": "running"}, want: []string{"the thread is running, not in review", "open_pr"}},
		"no PR":   {set: map[string]any{"pr_number": nil}, want: []string{"no PR yet", "open_pr"}},
		"closed":  {set: map[string]any{"pr_state": "closed"}, want: []string{"the PR is closed"}},
		"checks running": {before: func(c *acceptCase) { c.setChecks([]map[string]any{{"name": "verify", "status": "in_progress"}}) },
			want: []string{"仍在运行", `GitHub CI: checks (by workflow "auto")`}},
		"checks failed": {before: func(c *acceptCase) { c.setChecks(red) }, want: []string{"没有通过", "verify：failure"}},
		"checks missing": {before: func(c *acceptCase) {
			c.setChecks([]map[string]any{})
			c.b.must(200, "PATCH", "/api/projects/"+c.thread.ProjectID, map[string]any{"delivery": map[string]any{"ci": map[string]any{"appear_timeout_s": 0, "on_missing": "fail"}}}, nil)
		}, want: []string{"没有出现项目要求的 CI 检查"}},
		"a conflict": {before: func(c *acceptCase) { c.set(func(gh *fakeGitHub) { gh.mergeFail["o/r#"+itoa(c.pr)] = 409 }) },
			want: []string{"合并冲突（409）", "o/r#"}},
		"no permission": {before: func(c *acceptCase) { c.set(func(gh *fakeGitHub) { gh.mergeFail["o/r#"+itoa(c.pr)] = 403 }) },
			want: []string{"没有权限（403）", "o/r#"}},
	} {
		t.Run(name, func(t *testing.T) {
			c, lead := newMergeCase(t)
			if s.set != nil {
				c.update(t, s.set)
			}
			if s.before != nil {
				s.before(c)
			}
			res := lead.call("merge_pr", map[string]any{})
			for _, w := range s.want {
				if res.Ok || !strings.Contains(text(res), w) {
					t.Fatalf("ok %v %q, want %q", res.Ok, text(res), w)
				}
			}
			if pr, _ := c.gh.prOf("o/r", c.thread.Branch); pr.merged || c.view(t).PRState == "merged" {
				t.Fatal("merged")
			}
		})
	}
}

func (c *acceptCase) setChecks(checks []map[string]any) {
	c.set(func(gh *fakeGitHub) { gh.checks["sha-thread"] = checks })
}

// TestMergePRWaitsForAnswers: refused while a question card waits for the user.
func TestMergePRWaitsForAnswers(t *testing.T) {
	c, lead := newMergeCase(t)
	lead.mustCall("ask_user", map[string]any{"question": "现在合并吗？", "options": []string{"合并", "先不合并"}})
	if res := lead.call("merge_pr", map[string]any{}); res.Ok || !strings.Contains(text(res), "1 question") || c.mergesSent() != 0 {
		t.Fatalf("ok %v %q", res.Ok, text(res))
	}
}

// TestQuestionWhileMerging: a card opened while merge_pr reads the checks stops the lead's merge; the
// user's own acceptance goes ahead whatever is asked.
func TestQuestionWhileMerging(t *testing.T) {
	c, lead := newMergeCase(t)
	reading, asked := make(chan struct{}), make(chan struct{})
	c.once(isChecks("sha-thread"), func() { close(reading); <-asked })
	call := lead.startCall("merge_pr", "{}")
	<-reading
	lead.mustCall("ask_user", map[string]any{"question": "现在合并吗？", "options": []string{"合并", "先不合并"}})
	close(asked)
	if res := lead.result(call); res.Ok || !strings.Contains(text(res), "a question card") || c.mergesSent() != 0 {
		t.Fatalf("ok %v %q merges %d", res.Ok, text(res), c.mergesSent())
	}
	c.accept(t)
	c.waitFor(t, "merged for the user", func(v core.ThreadView) bool { return v.PRState == "merged" })
}

// TestResubmitRemindsAgain: a rejected PR resubmitted before the platform looked at the thread again is
// reminded of anew once its checks pass.
func TestResubmitRemindsAgain(t *testing.T) {
	c, lead := newMergeCase(t)
	c.update(t, map[string]any{"status": "running", "finish_nudged_at": time.Now().Add(-time.Hour), "finish_escalated_at": time.Now()})
	lead.mustCall("open_pr", map[string]any{"title": "改", "body": "改好了"})
	lead.expectSend("[Thread #1 · 可以合并]")
	if row := c.row(t); row.FinishNudgedAt == nil || time.Since(*row.FinishNudgedAt) > time.Minute || row.FinishEscalatedAt != nil {
		t.Fatalf("nudged %v escalated %v", row.FinishNudgedAt, row.FinishEscalatedAt)
	}
}

// TestMergePRIgnoresChecks: a flow that does not wait for GitHub CI lets the lead merge at once.
func TestMergePRIgnoresChecks(t *testing.T) {
	for _, mode := range []string{"background", "off"} {
		t.Run(mode, func(t *testing.T) {
			c, lead := newMergeCase(t)
			recordFlows(t, c.w, c.thread.ID, "auto/"+mode)
			c.checks("failure")
			if got := text(lead.mustCall("merge_pr", map[string]any{})); !strings.Contains(got, "GitHub CI: "+mode+` (by workflow "auto/`+mode+`"). `) {
				t.Fatalf("merge_pr %q", got)
			}
			if v := c.view(t); v.PRState != "merged" {
				t.Fatalf("pr_state %q", v.PRState)
			}
		})
	}
}

// TestMergePRPartly: one repository's PR merged and the other refused: merge_pr says which is which;
// called again it merges only what is left.
func TestMergePRPartly(t *testing.T) {
	c, lead := newMergeCase(t)
	web := "o/web#" + itoa(c.secondPR(t))
	c.set(func(gh *fakeGitHub) { gh.mergeFail[web] = 405 })
	res := lead.call("merge_pr", map[string]any{})
	if res.Ok || !strings.Contains(text(res), "405") || !strings.Contains(text(res), "已合并：o/r#"+itoa(c.pr)+"；还没合并："+web) {
		t.Fatalf("ok %v %q", res.Ok, text(res))
	}
	if v := c.view(t); prStates(v) != "o/r:merged,o/web:open" || v.PRState != "open" {
		t.Fatalf("%s, thread %q", prStates(v), v.PRState)
	}
	c.set(func(gh *fakeGitHub) { delete(gh.mergeFail, web) })
	lead.mustCall("merge_pr", map[string]any{})
	if v := c.view(t); prStates(v) != "o/r:merged,o/web:merged" || v.PRState != "merged" || c.mergesSent() != 3 {
		t.Fatalf("%s, thread %q, merges %d", prStates(v), v.PRState, c.mergesSent())
	}
}

// TestMergePRWithAcceptance: the user accepts and GitHub's webhook arrives while the lead merges:
// nobody gets an error, the PR is recorded once, and the acceptance ends the thread.
func TestMergePRWithAcceptance(t *testing.T) {
	for name, delay := range map[string]time.Duration{"accepted before the merge is sent": 0, "accepted while it is merged": time.Second} {
		t.Run(name, func(t *testing.T) {
			c, lead := newMergeCase(t)
			c.set(func(gh *fakeGitHub) { gh.mergeDelay = delay })
			if delay == 0 {
				c.setLatency(300 * time.Millisecond)
			}
			turnStarted(lead)
			before := c.requests()
			call := lead.startCall("merge_pr", "{}")
			eventually(t, "merge_pr at work", func() bool { return c.requests() > before && (delay == 0 || c.mergesSent() == 1) })
			c.accept(t)
			if delay > 0 {
				eventually(t, "merged on GitHub", func() bool { pr, _ := c.gh.prOf("o/r", c.thread.Branch); return pr.merged })
				c.mergedWebhook(t)
			}
			if res := lead.result(call); !res.Ok {
				t.Fatalf("merge_pr %q", text(res))
			}
			finalReply(lead, "合并了")
			v := c.waitFor(t, "done", func(v core.ThreadView) bool { return v.Status == "done" })
			if v.PRState != "merged" || v.MergeError != nil {
				t.Fatalf("%q %q", v.PRState, mergeError(v))
			}
			var merged int64
			if err := c.w.e.Core.Pool.Gorm(c.w.ctx).Table("at_feed").Where("thread_id = ? AND kind = 'pr_merged'", c.thread.ID).Count(&merged).Error; err != nil || merged != 1 {
				t.Fatalf("recorded %d times %v", merged, err)
			}
		})
	}
}

// TestFinishBeforeMerge: finish does not end a thread delivered as auto with its PR unmerged: it says
// to call merge_pr; a finish asked for with leave_pr_open is taken back by one without it.
func TestFinishBeforeMerge(t *testing.T) {
	c, lead := newMergeCase(t)
	turnStarted(lead)
	lead.mustCall("finish", map[string]any{"summary": "做完了", "leave_pr_open": true})
	got := text(lead.mustCall("finish", map[string]any{"summary": "做完了"}))
	if !strings.Contains(got, "Call merge_pr") || !strings.Contains(got, "leave_pr_open=true") || strings.Contains(got, "The end conditions hold") {
		t.Fatalf("finish %q", got)
	}
	finalReply(lead, "好了")
	if v := c.stays(t, "review", 700*time.Millisecond); v.PRState != "open" || c.mergesSent() != 0 {
		t.Fatalf("%q merges %d", v.PRState, c.mergesSent())
	}
}

// TestFinishLeavingPROpen: with leave_pr_open the thread ends as one delivered as pr does, once the
// checks pass, and the final report says the PR was left; elsewhere it changes nothing.
func TestFinishLeavingPROpen(t *testing.T) {
	const kept = "PR 未合并，按要求留着"
	leave := map[string]any{"summary": "做完了", "leave_pr_open": true}
	t.Run("auto", func(t *testing.T) {
		c, lead := newMergeCase(t)
		c.setChecks([]map[string]any{{"name": "verify", "status": "in_progress"}})
		if got := text(lead.mustCall("finish", leave)); !strings.Contains(got, "the PR checks have not passed yet") {
			t.Fatalf("finish %q", got)
		}
		c.checks("success")
		turnStarted(lead)
		if got := text(lead.mustCall("finish", leave)); !strings.Contains(got, "The end conditions hold") {
			t.Fatalf("finish %q", got)
		}
		if r := finalReports(t, c.w); len(r) != 1 || !strings.HasPrefix(r[0], "做完了\n") || !strings.Contains(r[0], kept) {
			t.Fatalf("final report %q", r)
		}
		finalReply(lead, "好了")
		v := c.waitFor(t, "done", func(v core.ThreadView) bool { return v.Status == "done" })
		if v.PRState != "open" || c.mergesSent() != 0 {
			t.Fatalf("%q merges %d", v.PRState, c.mergesSent())
		}
	})
	t.Run("merged on GitHub before finish", func(t *testing.T) {
		c, lead := newMergeCase(t)
		c.set(func(gh *fakeGitHub) { gh.pulls["o/r#"+itoa(c.pr)].merged = true }) // its webhook is late
		if got := text(lead.mustCall("finish", leave)); !strings.Contains(got, "The end conditions hold") {
			t.Fatalf("finish %q", got)
		}
		if r := finalReports(t, c.w); len(r) != 1 || r[0] != "做完了" {
			t.Fatalf("final report %q", r)
		}
	})
	for delivery, want := range map[string]string{"pr": "The end conditions hold", "manual": "waiting for the user's acceptance"} {
		t.Run(delivery, func(t *testing.T) {
			c, lead := newMergeCase(t)
			recordFlows(t, c.w, c.thread.ID, delivery)
			if got := text(lead.mustCall("finish", leave)); !strings.Contains(got, want) {
				t.Fatalf("finish %q", got)
			}
			if r := finalReports(t, c.w); len(r) != 1 || strings.Contains(r[0], kept) {
				t.Fatalf("final report %q", r)
			}
		})
	}
}

// TestLeftOpenThenAnotherPR: a pull request opened in the turn that asked to end the thread takes that request back.
func TestLeftOpenThenAnotherPR(t *testing.T) {
	c, lead := newMergeCase(t)
	turnStarted(lead)
	lead.mustCall("finish", map[string]any{"summary": "做完了", "leave_pr_open": true})
	c.secondRepo(t)
	lead.mustCall("open_pr", map[string]any{"title": "页面", "body": "补上"})
	finalReply(lead, "好了")
	c.stays(t, "review", 700*time.Millisecond)
}

// TestUnmergedEscalates: a lead that does not merge after the reminder is reported once, as the merge
// being its to do.
func TestUnmergedEscalates(t *testing.T) {
	c, lead := newDeliveryCase(t, "auto")
	c.w.e.Delivery.FinishEscalate = time.Second
	c.update(t, map[string]any{"status": "review"})
	lead.expectSend("[Thread #1 · 可以合并]")
	const like = "[Thread #1 · Acc · 等组长收尾]%由组长合并%没有合并收尾%"
	eventually(t, "coordinator told", func() bool { return countMessages(t, c.w, "", like) > 0 })
	c.stays(t, "review", time.Second)
	if n := countMessages(t, c.w, "", like); n != 1 || c.mergesSent() != 0 {
		t.Fatalf("told %d times, merges %d", n, c.mergesSent())
	}
}

// TestDeliverySaid: update_plan and open_pr tell the lead how the thread is delivered, by which flow,
// and what comes next.
func TestDeliverySaid(t *testing.T) {
	for delivery, s := range map[string]struct{ plan, pr []string }{
		"auto":   {[]string{`delivered as auto (by workflow "流程")`, "call merge_pr"}, []string{`delivered as auto (by workflow "流程")`, "可以合并", "merge_pr"}},
		"manual": {[]string{`delivered as manual (by workflow "流程")`, "The user accepts"}, []string{`delivered as manual (by workflow "流程")`, "waiting for the user's acceptance"}},
		"":       {[]string{"plan updated (1 steps)"}, []string{"delivered as pr (no workflow is recorded)", "left for a person to merge"}},
	} {
		t.Run(delivery, func(t *testing.T) {
			c := newAbsorbedCase(t)
			c.changed("src/a.go", "blob-a2", "blob-a1")
			plan := map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}}
			if delivery != "" {
				c.b.must(201, "POST", "/api/workflows", map[string]any{"name": "流程", "delivery": delivery, "steps": []map[string]any{{"id": "a", "name": "做"}}}, nil)
				plan["flows"] = []string{"流程"}
			}
			check := func(tool string, args map[string]any, want []string) {
				t.Helper()
				got := text(c.lead.mustCall(tool, args))
				for _, w := range want {
					if !strings.Contains(got, w) {
						t.Fatalf("%s %q lacks %q", tool, got, w)
					}
				}
			}
			check("update_plan", plan, s.plan)
			check("open_pr", map[string]any{"title": "改", "body": "完成"}, s.pr)
		})
	}
}

// TestUpgradeGivesTheLeadMergePR: a lead's session opened before the platform had merge_pr is
// reopened with it by the reminder that finds it idle.
func TestUpgradeGivesTheLeadMergePR(t *testing.T) {
	c := newAcceptCase(t, "auto", "running")
	lead, first := expectOpen(t, c.w, c.n, "lead-1")
	c.checks("success")
	lead.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: first.SessionID, MsgID: first.FirstMessage.MsgID})
	if _, err := store.Exec(c.w.ctx, c.w.e.Core.Pool, `UPDATE at_agent_sessions SET state = 'active', in_turn = false,
		controls = jsonb_set(controls, '{tools}', (controls->'tools') - 'merge_pr') WHERE id = $1`, lead.session); err != nil {
		t.Fatal(err)
	}
	c.update(t, map[string]any{"status": "review"})
	again, open := expectOpen(t, c.w, c.n, "lead-1")
	if again.session != lead.session || open.Resume == nil || !strings.Contains(open.FirstMessage.Text, "可以合并") ||
		!slices.ContainsFunc(open.PlatformTools, func(d protocol.PlatformToolSpec) bool { return string(d.Name) == "merge_pr" }) {
		t.Fatalf("reopened as %s, resume %v, first %q", again.session, open.Resume, open.FirstMessage.Text)
	}
	again.mustCall("merge_pr", map[string]any{})
}
