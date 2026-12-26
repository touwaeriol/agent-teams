package engine_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// A thread ends only through explicit calls (#103): the lead's finish (at the end of that turn),
// the user's page (complete, an accepted merge) and the coordinator's close_thread. Passing
// checks, merges, finished tasks and time only remind the lead ("可以收尾") and, when it stays
// idle, tell the coordinator once.

// endCase is an acceptCase (merge_policy pr, one open PR whose checks pass) whose lead session
// is live on the fake node; the thread is still running until review() moves it on.
func newEndCase(t *testing.T, summary string) (*acceptCase, *fakeAgent) {
	t.Helper()
	c := newAcceptCase(t, "pr", "running")
	lead, _ := expectOpen(t, c.w, c.n, "lead-1")
	c.update(t, map[string]any{"summary": summary})
	return c, lead
}

func (c *acceptCase) update(t *testing.T, set map[string]any) {
	t.Helper()
	if err := c.w.e.Core.InTx(c.w.ctx, func(tx *core.Tx) error { return core.UpdateThread(c.w.ctx, tx, c.thread.ID, set) }); err != nil {
		t.Fatal(err)
	}
}

func (c *acceptCase) row(t *testing.T) core.Thread {
	t.Helper()
	th, err := core.ThreadByID(c.w.ctx, c.w.e.Core.Pool, c.thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

// turnStarted starts a turn in the session (the lead is in the middle of it until turn_ended);
// like a real node it reports the session turn_running meanwhile.
func turnStarted(a *fakeAgent) {
	a.event("turn_started", func(ev *protocol.SessionEvent) {
		ev.TriggerMsgIds, ev.Tools = []protocol.MsgID{"m_x"}, []string{"Read"}
	})
	reportState(a, "turn_running")
}

// finalReply is the lead's last reply of a turn followed by turn_ended (the session active again).
func finalReply(a *fakeAgent, reply string) {
	a.event("text", func(e *protocol.SessionEvent) {
		final := true
		e.Text, e.Final = &reply, &final
	})
	turnEnded(a, 0, 1, 1)
	reportState(a, "active")
}

// reportState sends the node's session.state for the session (no wait: frames apply in order).
func reportState(a *fakeAgent, state protocol.SessionStateState) {
	gen := protocol.OpenGen(a.gen)
	a.send(protocol.TypeSessionState, protocol.SessionState{SessionID: protocol.SessionID(a.session), OpenGen: &gen, State: state})
}

// doneNote is the coordinator's "[Thread #n · title · done] …" note ("" while there is none).
func doneNote(t *testing.T, w *world, projectID string) string {
	t.Helper()
	var notes []string
	err := w.e.Core.Pool.Gorm(w.ctx).Table("at_messages").Where("author = 'platform' AND content LIKE ?",
		"[Thread #% · done]%").Pluck("content", &notes).Error
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) > 1 {
		t.Fatalf("coordinator told twice: %q", notes)
	}
	if len(notes) == 0 {
		return ""
	}
	return notes[0]
}

func leadReplies(t *testing.T, w *world, threadID string) []string {
	t.Helper()
	var out []string
	if err := w.e.Core.Pool.Gorm(w.ctx).Table("at_messages").Where("conversation_id = ? AND role = 'leader'", threadID).
		Order("id").Pluck("content", &out).Error; err != nil {
		t.Fatal(err)
	}
	return out
}

// finalReports are the leads' final reports (finish summaries, meta final_report) in w, oldest first.
func finalReports(t *testing.T, w *world) []string {
	t.Helper()
	var out []string
	if err := w.e.Core.Pool.Gorm(w.ctx).Table("at_messages").Where("role = 'leader' AND (meta->>'final_report')::boolean").
		Order("id").Pluck("content", &out).Error; err != nil {
		t.Fatal(err)
	}
	return out
}

// stays fails when the thread leaves status within d (a few merge loop ticks).
func (c *acceptCase) stays(t *testing.T, status string, d time.Duration) core.ThreadView {
	t.Helper()
	deadline := time.Now().Add(d)
	var v core.ThreadView
	for time.Now().Before(deadline) {
		if v = c.view(t); v.Status != status {
			t.Fatalf("thread %s, want it to stay %s", v.Status, status)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return v
}

// countMessages counts the platform's messages matching like (in conversation, "" = anywhere).
func countMessages(t *testing.T, w *world, conversation, like string) int {
	t.Helper()
	q := w.e.Core.Pool.Gorm(w.ctx).Table("at_messages").Where("content LIKE ?", like)
	if conversation != "" {
		q = q.Where("conversation_id = ?", conversation)
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return int(n)
}

// runDelivered reports that the run (by handle) had its result sent to the lead.
func runDelivered(t *testing.T, w *world, handle string) bool {
	t.Helper()
	var n int64
	if err := w.e.Core.Pool.Gorm(w.ctx).Table("at_agent_runs").Where("handle = ? AND delivered_at IS NOT NULL", handle).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n > 0
}

const readyLike = "（平台）[Thread #1 · 可以收尾]%"

// reminded waits for the n-th "可以收尾" reminder to the lead.
func (c *acceptCase) reminded(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for countMessages(t, c.w, c.thread.ID, readyLike) < n {
		if time.Now().After(deadline) {
			th := c.row(t)
			t.Fatalf("no reminder %d: status %s pr_state %q ready %v pending %v tasks %+v", n, th.Status, th.PRState,
				th.FinishNudgedAt, th.DonePendingAt, c.view(t).Counts)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := countMessages(t, c.w, c.thread.ID, readyLike); got != n {
		t.Fatalf("reminders %d, want %d", got, n)
	}
}

// finishInTurn is the lead wrapping up: finish in a turn whose end conditions hold, the final
// reply, then done.
func finishInTurn(t *testing.T, lead *fakeAgent, summary, reply string, status func() string) {
	t.Helper()
	turnStarted(lead)
	res := lead.mustCall("finish", map[string]string{"summary": summary})
	if !strings.Contains(text(res), "The end conditions hold") {
		t.Fatalf("finish result %q", text(res))
	}
	if r := finalReports(t, lead.w); len(r) == 0 || r[len(r)-1] != strings.TrimSpace(summary) {
		t.Fatalf("final report not recorded before the result: %q", r)
	}
	time.Sleep(400 * time.Millisecond)
	if st := status(); st == "done" {
		t.Fatal("done in the middle of the lead's turn")
	}
	finalReply(lead, reply)
	eventually(t, "done after the turn", func() bool { return status() == "done" })
}

func (c *acceptCase) status(t *testing.T) func() string {
	return func() string { return c.row(t).Status }
}

// TestChecksPassedOnlyRemind: checks passing (merge_policy pr) do not end the thread, however long
// it waits: the lead is reminded once (finish_ready_at, phase finishing); idle past FinishEscalate
// the coordinator is told once; the lead's finish then ends it after that turn.
func TestChecksPassedOnlyRemind(t *testing.T) {
	c, lead := newEndCase(t, "")
	c.w.e.Delivery.FinishEscalate = time.Second
	c.update(t, map[string]any{"status": "review"})
	lead.expectSend("（平台）[Thread #1 · 可以收尾]")
	v := c.stays(t, "review", 2500*time.Millisecond) // past FinishEscalate: still review
	c.reminded(t, 1)
	if v.FinishReadyAt == nil || core.PhaseOf(v).ID != "finishing" {
		t.Fatalf("ready not shown: %v %+v", v.FinishReadyAt, core.PhaseOf(v))
	}
	escalated := func() int { return countMessages(t, c.w, "", "[Thread #1 · Acc · 等组长收尾]%") }
	eventually(t, "coordinator told", func() bool { return escalated() > 0 })
	c.stays(t, "review", time.Second)
	if n := escalated(); n != 1 || c.row(t).FinishEscalatedAt == nil {
		t.Fatalf("coordinator told %d times", n)
	}
	finishInTurn(t, lead, "购物车做完了\n细节见 PR", "最终汇报：购物车做完了，PR 已开", c.status(t))
	if v := c.view(t); v.PRState != "open" || c.row(t).DonePendingAt != nil {
		t.Fatalf("after the end: pr_state %q pending %v", v.PRState, c.row(t).DonePendingAt)
	}
	if r := leadReplies(t, c.w, c.thread.ID); len(r) == 0 || r[len(r)-1] != "最终汇报：购物车做完了，PR 已开" {
		t.Fatalf("final reply not recorded: %q", r)
	}
	if note := doneNote(t, c.w, c.thread.ProjectID); !strings.HasSuffix(note, "] 购物车做完了") {
		t.Fatalf("coordinator note %q", note)
	}
	var conv string
	_ = store.QueryRow(c.w.ctx, c.w.e.Core.Pool, `SELECT conversation_id FROM at_messages WHERE content LIKE '[Thread #% · done]%'`).Scan(&conv)
	if r := newestEvent(t, c.w, conv, "[Thread #", core.EventThreadStatus); r.Event.Status != "done" || r.ref().ThreadNo != c.thread.No ||
		r.Event.Title != fmt.Sprintf("#%d %s", c.thread.No, c.thread.Title) {
		t.Fatalf("stored thread status %+v", r)
	}
}

// TestNoEscalationWhileLeadInTurn: a lead busy in a turn after the reminder is not reported.
func TestNoEscalationWhileLeadInTurn(t *testing.T) {
	c, lead := newEndCase(t, "")
	c.w.e.Delivery.FinishEscalate = 500 * time.Millisecond
	c.update(t, map[string]any{"status": "review"})
	lead.expectSend("（平台）[Thread #1 · 可以收尾]")
	turnStarted(lead)
	c.stays(t, "review", 1500*time.Millisecond)
	if n := countMessages(t, c.w, "", "[Thread #1 · Acc · 等组长收尾]%"); n != 0 || c.row(t).FinishEscalatedAt != nil {
		t.Fatalf("coordinator told during the lead's turn: %d", n)
	}
}

// TestMergedWaitsForRuns: a PR merged on GitHub while a sub-agent run is open records pr_state
// merged; ending the run only reminds the lead, the thread stays until it calls finish.
func TestMergedWaitsForRuns(t *testing.T) {
	c, lead := newEndCase(t, "总结")
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}})
	run := spawned(t, lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "补一个测试"}))
	c.update(t, map[string]any{"status": "review"})
	c.stays(t, "review", 600*time.Millisecond) // checks pass, but a run is open
	if n := countMessages(t, c.w, c.thread.ID, readyLike); n != 0 {
		t.Fatalf("reminded with a run open: %d", n)
	}
	c.set(func(gh *fakeGitHub) { gh.pulls["o/r#"+itoa(c.pr)].merged = true })
	payload, _ := json.Marshal(map[string]any{"action": "closed", "pull_request": map[string]any{"html_url": prURL("o/r", c.pr), "merged": true}})
	if err := c.w.e.Delivery.GitHubEvent(c.w.ctx, "pull_request", payload); err != nil {
		t.Fatal(err)
	}
	v := c.stays(t, "review", 600*time.Millisecond)
	if v.PRState != "merged" || v.Repos[0].PRState != "merged" {
		t.Fatalf("merged not recorded: %q %+v", v.PRState, v.Repos)
	}
	lead.mustCall("cancel_agent", map[string]any{"handle": run, "reason": "不需要了"})
	lead.expectSend("[Agent a1") // the result reaches the lead before the reminder
	c.reminded(t, 1)
	c.stays(t, "review", time.Second)
	finishInTurn(t, lead, "总结", "最终汇报", c.status(t))
}

// TestMergedWaitsForMergeQueue: a merge_branch waiting for its CI gate holds the reminder like a
// run does (its trial checks keep running, so the merge loop leaves it in ci_running).
func TestMergedWaitsForMergeQueue(t *testing.T) {
	c, _ := newEndCase(t, "总结")
	c.set(func(gh *fakeGitHub) {
		gh.checks["sha-trial"] = []map[string]any{{"name": "verify", "status": "in_progress"}}
	})
	if _, err := store.Exec(c.w.ctx, c.w.e.Core.Pool, `INSERT INTO at_merge_queue (id, thread_id, employee, repo, head_branch, head_sha,
		trial_branch, trial_sha, status, position, handle, target_branch) VALUES ('mq_x', $1, 'a1', 'o/r', 'thread/1/agent/a1', 'sha-x',
		'mq/1/mg1', 'sha-trial', 'ci_running', 1, 'mg1', 'thread/1-acc')`, c.thread.ID); err != nil {
		t.Fatal(err)
	}
	c.update(t, map[string]any{"status": "review"})
	c.stays(t, "review", 800*time.Millisecond)
	var st string
	if err := c.w.e.Core.Pool.Gorm(c.w.ctx).Table("at_merge_queue").Select("status").Where("id = 'mq_x'").Scan(&st).Error; err != nil || st != "ci_running" {
		t.Fatalf("entry %q %v (the test needs it active)", st, err)
	}
	if n := countMessages(t, c.w, c.thread.ID, readyLike); n != 0 {
		t.Fatalf("reminded with the queue busy: %d", n)
	}
	if _, err := store.Exec(c.w.ctx, c.w.e.Core.Pool, `UPDATE at_merge_queue SET status = 'merged' WHERE id = 'mq_x'`); err != nil {
		t.Fatal(err)
	}
	c.reminded(t, 1)
	c.stays(t, "review", time.Second)
}

// TestAutoMergeOnlyReminds: the platform merging the PR itself (merge_policy auto) records the
// merge and reminds the lead; it does not end the thread.
func TestAutoMergeOnlyReminds(t *testing.T) {
	c := newAcceptCase(t, "auto", "running")
	lead, _ := expectOpen(t, c.w, c.n, "lead-1")
	c.update(t, map[string]any{"summary": ""})
	c.checks("success")
	c.update(t, map[string]any{"status": "review"})
	c.waitFor(t, "merged", func(v core.ThreadView) bool { return v.PRState == "merged" })
	lead.expectSend("（平台）[Thread #1 · 可以收尾] 任务的结束条件已经满足（PR 已合并")
	c.stays(t, "review", 1500*time.Millisecond)
	c.reminded(t, 1)
	finishInTurn(t, lead, "合并了", "最终汇报：合并了", c.status(t))
}

// TestFinishThenFinalReply: finish on a thread without changes keeps the turn going: the final
// reply written after it is recorded, then the thread is done (coordinator gets the summary).
func TestFinishThenFinalReply(t *testing.T) {
	tm := startTeam(t)
	handIn(tm.dev, "查完了")
	tm.lead.expectSend("[Agent a1 · completed]")
	planDone(tm.lead)
	status := func() string { st, _ := threadStatus(tm); return st }
	finishInTurn(t, tm.lead, "调研结论：方案 A\n细节", "最终汇报：方案 A 更好", status)
	if r := leadReplies(t, tm.w, tm.thread.ID); len(r) < 2 || r[len(r)-2] != "调研结论：方案 A\n细节" || r[len(r)-1] != "最终汇报：方案 A 更好" {
		t.Fatalf("final reply not recorded: %q", r)
	}
	if note := doneNote(t, tm.w, tm.projectID); !strings.HasSuffix(note, "] 调研结论：方案 A") {
		t.Fatalf("coordinator note %q", note)
	}
}

// TestCompleteDuringLeadTurn: the user marking a thread done on the page ends it at once, even
// in the middle of the lead's turn.
func TestCompleteDuringLeadTurn(t *testing.T) {
	tm := startTeam(t)
	turnStarted(tm.lead)
	tm.b.must(200, "POST", "/api/threads/"+tm.thread.ID+"/complete", map[string]any{}, nil)
	if st, _ := threadStatus(tm); st != "done" {
		t.Fatalf("status %s", st)
	}
	ctx, cancel := tm.w.waitCtx()
	defer cancel()
	if _, err := tm.n.Wait(ctx, protocol.TypeSessionClose, tm.lead.mine); err != nil {
		t.Fatal(err)
	}
}

// A thread back in running (failed checks, a reject) with its PRs open goes back to review when
// its lead calls finish or open_pr again; a missing CI stays in review for the user.

func (c *acceptCase) checks(conclusion string) {
	c.set(func(gh *fakeGitHub) {
		gh.checks["sha-thread"] = []map[string]any{{"name": "verify", "status": "completed", "conclusion": conclusion}}
	})
}

// TestResubmitAfterCIFail: review → failed checks → running (lead told) → the lead fixes CI and
// calls finish → review again; finish reads the checks itself, so with them passing the thread
// ends when that turn ends.
func TestResubmitAfterCIFail(t *testing.T) {
	c, lead := newEndCase(t, "总结")
	c.checks("failure")
	c.update(t, map[string]any{"status": "review"})
	lead.expectSend("[Thread #1 · CI 失败]")
	c.waitFor(t, "back to running", func(v core.ThreadView) bool { return v.Status == "running" })
	c.checks("success") // the lead fixed CI
	turnStarted(lead)
	res := lead.mustCall("finish", map[string]string{"summary": "修好了 CI"})
	if !strings.Contains(text(res), "resubmitted for acceptance") || !strings.Contains(text(res), "left for a person to merge") ||
		!strings.Contains(text(res), "The end conditions hold") {
		t.Fatalf("finish result %q", text(res))
	}
	v := c.view(t)
	if v.Status != "review" || v.PRState != "open" || v.MergeError != nil {
		t.Fatalf("after finish: %s %q %v", v.Status, v.PRState, mergeError(v))
	}
	c.stays(t, "review", 600*time.Millisecond) // the lead is still in its turn
	finalReply(lead, "最终汇报：CI 修好了")
	c.waitFor(t, "done after the turn", func(v core.ThreadView) bool { return v.Status == "done" })
}

// TestFinishRereadsChecks: a ready mark from passing checks does not let finish through once the
// checks run again: finish reads them itself, drops the mark and says what is missing.
func TestFinishRereadsChecks(t *testing.T) {
	c, lead := newEndCase(t, "")
	c.update(t, map[string]any{"status": "review"})
	c.reminded(t, 1)
	c.set(func(gh *fakeGitHub) {
		gh.checks["sha-thread"] = []map[string]any{{"name": "verify", "status": "in_progress"}}
	})
	turnStarted(lead)
	res := lead.mustCall("finish", map[string]string{"summary": "总结"})
	if !strings.Contains(text(res), "cannot end yet: the PR checks have not passed yet") {
		t.Fatalf("finish result %q", text(res))
	}
	if th := c.row(t); th.DonePendingAt != nil || th.FinishNudgedAt != nil {
		t.Fatalf("stale ready let through: pending %v ready %v", th.DonePendingAt, th.FinishNudgedAt)
	}
	finalReply(lead, "等 CI")
	c.stays(t, "review", 800*time.Millisecond)
}

// TestFinishBeforeChecksPass: finish while the PR checks still run records the summary and says
// what is missing; the turn's end ends nothing, the passing checks only remind the lead.
func TestFinishBeforeChecksPass(t *testing.T) {
	c, lead := newEndCase(t, "")
	c.set(func(gh *fakeGitHub) {
		gh.checks["sha-thread"] = []map[string]any{{"name": "verify", "status": "in_progress"}}
	})
	c.update(t, map[string]any{"status": "review"})
	turnStarted(lead)
	res := lead.mustCall("finish", map[string]string{"summary": "等 CI"})
	if !strings.Contains(text(res), "cannot end yet: the PR checks have not passed yet") {
		t.Fatalf("finish result %q", text(res))
	}
	if r := finalReports(t, c.w); len(r) != 0 {
		t.Fatalf("blocked finish recorded a final report: %q", r)
	}
	finalReply(lead, "等 CI 结果")
	c.stays(t, "review", 800*time.Millisecond)
	c.checks("success")
	c.reminded(t, 1)
	c.stays(t, "review", 800*time.Millisecond)
	finishInTurn(t, lead, "CI 过了", "最终汇报", c.status(t))
}

// TestResubmitAfterReject: manual acceptance rejected → running → open_pr again resubmits (no
// ErrPRExists) → review → the user accepts → merged and done.
func TestResubmitAfterReject(t *testing.T) {
	c := newAcceptCase(t, "manual", "review")
	lead, _ := expectOpen(t, c.w, c.n, "lead-1")
	c.checks("success")
	if v := c.reject(t); v.Status != "running" {
		t.Fatalf("after reject: %s", v.Status)
	}
	lead.expectSend("验收未通过")
	res := lead.mustCall("open_pr", map[string]any{"title": "Acc", "body": "改好了"})
	if !strings.Contains(text(res), "resubmitted for acceptance") {
		t.Fatalf("open_pr result %q", text(res))
	}
	if v := c.view(t); v.Status != "review" || v.Counts.Waiting != 1 {
		t.Fatalf("after open_pr: %s waiting %d", v.Status, v.Counts.Waiting)
	}
	c.reject(t)
	lead.expectSend("验收未通过")
	res = lead.mustCall("finish", map[string]string{"summary": "又改好了"})
	if got := text(res); !strings.Contains(got, "waiting for the user's acceptance on the page") || strings.Contains(got, "可以收尾") ||
		strings.Contains(got, "cannot end yet") {
		t.Fatalf("finish result %q", text(res))
	}
	if r := leadReplies(t, c.w, c.thread.ID); len(r) == 0 || r[len(r)-1] != "又改好了" || len(finalReports(t, c.w)) != 1 {
		t.Fatalf("waiting for acceptance: final report not recorded: %q", r)
	}
	c.accept(t)
	v := c.waitFor(t, "merged", func(v core.ThreadView) bool { return v.Status == "done" })
	if v.PRState != "merged" {
		t.Fatalf("pr_state %q", v.PRState)
	}
}

// TestAcceptWaitsForLeadTurn: the user's accepted merge lands while the lead is in a turn
// (session turn_running); the thread ends at that turn's end, not in the middle of it.
func TestAcceptWaitsForLeadTurn(t *testing.T) {
	c := newAcceptCase(t, "manual", "review")
	lead, _ := expectOpen(t, c.w, c.n, "lead-1")
	c.checks("success")
	turnStarted(lead)
	c.accept(t)
	c.waitFor(t, "merged", func(v core.ThreadView) bool { return v.PRState == "merged" })
	c.stays(t, "review", 400*time.Millisecond)
	finalReply(lead, "最终汇报")
	eventually(t, "done after the turn", func() bool { return c.row(t).Status == "done" })
}

// TestCIMissingStaysInReview: no check ever appears and on_missing = fail (block): the thread stays in
// review with merge_error for the user (waiting), the lead is not told to fix it.
func TestCIMissingStaysInReview(t *testing.T) {
	c, lead := newEndCase(t, "总结")
	c.b.must(200, "PATCH", "/api/projects/"+c.thread.ProjectID, map[string]any{"delivery": map[string]any{
		"ci": map[string]any{"mode": "checks", "appear_timeout_s": 1, "on_missing": "fail"}}}, nil)
	c.set(func(gh *fakeGitHub) { gh.checks["sha-thread"] = []map[string]any{} }) // no CI on the repository
	c.update(t, map[string]any{"status": "review"})
	v := c.waitFor(t, "missing CI recorded", func(v core.ThreadView) bool { return v.MergeError != nil })
	if !strings.Contains(mergeError(v), "没有出现项目要求的 CI 检查") || v.Counts.Waiting != 1 {
		t.Fatalf("merge_error %q waiting %d", mergeError(v), v.Counts.Waiting)
	}
	c.stays(t, "review", 800*time.Millisecond)
	expectNone(t, c.n, protocol.TypeSessionSend, 300*time.Millisecond, func(f nodetest.Frame) bool {
		return lead.mine(f) && strings.Contains(string(f.Body), "CI 失败")
	})
	var ch orchapi.ProjectChanges
	c.b.must(200, "GET", "/api/projects/"+c.thread.ProjectID+"/changes", nil, &ch)
	var reviews []core.FeedEntry
	for _, it := range ch.Items {
		if it.Kind == core.FeedThreadReview {
			reviews = append(reviews, it)
		}
	}
	if len(reviews) != 1 || reviews[0].Detail != mergeError(v) || !strings.Contains(reviews[0].Title, "合并未完成") {
		t.Fatalf("ciMissing should record exactly 1 thread_review feed entry, got %+v", reviews)
	}
}

// TestFinishThenNewRunDoesNotEnd (#102): the lead calls finish while the end conditions hold,
// then spawns a review run in the same turn. Neither that turn's end nor the run's end and the
// lead's next turn end the thread: the finish lasted one turn. The lead is reminded and ends it
// with a new finish.
func TestFinishThenNewRunDoesNotEnd(t *testing.T) {
	c, lead := newEndCase(t, "总结")
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}})
	c.update(t, map[string]any{"status": "review"})
	c.reminded(t, 1)
	turnStarted(lead)
	if res := lead.mustCall("finish", map[string]string{"summary": "总结"}); !strings.Contains(text(res), "The end conditions hold") {
		t.Fatalf("finish result %q", text(res))
	}
	eventually(t, "end requested", func() bool { return c.row(t).DonePendingAt != nil })
	run := spawned(t, lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "再审一遍"}))
	finalReply(lead, "补派了审查，结果回来后出最终汇报")
	eventually(t, "request dropped", func() bool { return c.row(t).DonePendingAt == nil })
	eventually(t, "ready mark dropped", func() bool { return c.row(t).FinishNudgedAt == nil })
	c.stays(t, "review", 800*time.Millisecond)
	turnStarted(lead)
	lead.mustCall("cancel_agent", map[string]any{"handle": run, "reason": "审完了"})
	finalReply(lead, "审完了")
	lead.expectSend("[Agent a1")
	c.reminded(t, 2) // ready again: reminded again
	c.stays(t, "review", time.Second)
	finishInTurn(t, lead, "总结", "最终汇报：审查通过", c.status(t))
	if r := leadReplies(t, c.w, c.thread.ID); r[len(r)-1] != "最终汇报：审查通过" {
		t.Fatalf("final reply %q", r)
	}
}

// TestMergedThenRunDoesNotEnd: the PR is merged on GitHub during the lead's turn and the lead
// spawns a run in that turn; the run's end and the lead's turns never end the thread by themselves.
func TestMergedThenRunDoesNotEnd(t *testing.T) {
	c, lead := newEndCase(t, "总结")
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}})
	turnStarted(lead)
	c.set(func(gh *fakeGitHub) { gh.pulls["o/r#"+itoa(c.pr)].merged = true })
	payload, _ := json.Marshal(map[string]any{"action": "closed", "pull_request": map[string]any{"html_url": prURL("o/r", c.pr), "merged": true}})
	if err := c.w.e.Delivery.GitHubEvent(c.w.ctx, "pull_request", payload); err != nil {
		t.Fatal(err)
	}
	if th := c.row(t); th.Status == "done" || th.DonePendingAt != nil || th.PRState != "merged" || th.FinishNudgedAt != nil {
		t.Fatalf("merged in the lead's turn: %s pending %v %q ready %v", th.Status, th.DonePendingAt, th.PRState, th.FinishNudgedAt)
	}
	run := spawned(t, lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "补文档"}))
	finalReply(lead, "PR 合并了，补派了文档任务")
	c.stays(t, "running", 800*time.Millisecond)
	if n := countMessages(t, c.w, c.thread.ID, readyLike); n != 0 {
		t.Fatalf("reminded with a run open: %d", n)
	}
	turnStarted(lead)
	lead.mustCall("cancel_agent", map[string]any{"handle": run, "reason": "文档写好了"})
	finalReply(lead, "文档写好了")
	lead.expectSend("[Agent a1") // the result reaches the lead before the reminder
	c.reminded(t, 1)
	c.stays(t, "running", time.Second)
	finishInTurn(t, lead, "总结", "最终汇报：都合并了", c.status(t))
}

// TestReadOnlyFinishThenRework (#102): a thread without changes whose lead calls finish and then
// sends a run more work in the same turn does not end with that turn, nor when the run's result
// comes back and the lead's next turn ends. The lead is reminded once the run is done (its finish
// was blocked and said so) and a new finish ends it.
func TestReadOnlyFinishThenRework(t *testing.T) {
	tm := startTeam(t)
	handIn(tm.dev, "查完了")
	tm.lead.expectSend("[Agent a1 · completed]")
	planDone(tm.lead)
	turnStarted(tm.lead)
	tm.lead.mustCall("finish", map[string]string{"summary": "调研结论"})
	tm.lead.mustCall("message_agent", map[string]any{"handle": "a1", "text": "再核对一个数据"})
	finalReply(tm.lead, "补派了核对，结果回来后出最终汇报")
	tm.dev.expectSend("再核对一个数据")
	handIn(tm.dev, "核对过了")
	tm.lead.expectSend("[Agent a1 · completed] 核对过了")
	turnStarted(tm.lead)
	finalReply(tm.lead, "核对过了")
	tm.lead.expectSend("（平台）[Thread #1 · 可以收尾]")
	time.Sleep(1500 * time.Millisecond)
	if st, _ := threadStatus(tm); st == "done" {
		t.Fatal("ended without a finish in the turn")
	}
	status := func() string { st, _ := threadStatus(tm); return st }
	finishInTurn(t, tm.lead, "调研结论", "最终汇报：数据核对无误", status)
	if r := leadReplies(t, tm.w, tm.thread.ID); r[len(r)-1] != "最终汇报：数据核对无误" {
		t.Fatalf("final reply %q", r)
	}
}

// TestReadOnlyFinishThenReworkEscalates: on a thread without changes, a finish followed by new
// work in the same turn is followed up like a PR's wrap-up: the run's end reminds the lead once, and
// idle past FinishEscalate the coordinator is told once. Nothing ends the thread.
func TestReadOnlyFinishThenReworkEscalates(t *testing.T) {
	tm := startTeam(t)
	tm.w.e.Delivery.FinishEscalate = time.Second
	handIn(tm.dev, "查完了")
	tm.lead.expectSend("[Agent a1 · completed]")
	planDone(tm.lead)
	turnStarted(tm.lead)
	tm.lead.mustCall("finish", map[string]string{"summary": "调研结论"})
	tm.lead.mustCall("message_agent", map[string]any{"handle": "a1", "text": "再核对一个数据"})
	finalReply(tm.lead, "补派了核对")
	tm.dev.expectSend("再核对一个数据")
	handIn(tm.dev, "核对过了")
	tm.lead.expectSend("[Agent a1")
	tm.lead.expectSend("（平台）[Thread #1 · 可以收尾]")
	escalated := func() int { return countMessages(t, tm.w, "", "[Thread #1 · % · 等组长收尾]%") }
	eventually(t, "coordinator told", func() bool { return escalated() > 0 })
	time.Sleep(time.Second)
	if n, r := escalated(), countMessages(t, tm.w, tm.thread.ID, readyLike); n != 1 || r != 1 {
		t.Fatalf("coordinator told %d times, reminders %d", n, r)
	}
	if st, _ := threadStatus(tm); st == "done" {
		t.Fatal("ended by itself")
	}
}

// TestMergedWithoutWebhook: a PR a person merged on GitHub is noticed by the poll alone (no
// webhook): pr_state becomes merged while an open run holds the wrap-up, and once the lead
// cancels it the lead is reminded (the thread does not end).
func TestMergedWithoutWebhook(t *testing.T) {
	c, lead := newEndCase(t, "总结")
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}})
	run := spawned(t, lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "补一个测试"}))
	c.update(t, map[string]any{"status": "review"})
	c.set(func(gh *fakeGitHub) { gh.pulls["o/r#"+itoa(c.pr)].merged = true })
	v := c.waitFor(t, "merged recorded", func(v core.ThreadView) bool { return v.PRState == "merged" })
	if v.Status != "review" || v.Repos[0].PRState != "merged" {
		t.Fatalf("after the merge: status %s repos %+v", v.Status, v.Repos)
	}
	c.stays(t, "review", 600*time.Millisecond)
	if n := countMessages(t, c.w, c.thread.ID, readyLike); n != 0 {
		t.Fatalf("reminded with a run open: %d", n)
	}
	lead.mustCall("cancel_agent", map[string]any{"handle": run, "reason": "不需要了"})
	lead.expectSend("[Agent a1") // the result reaches the lead before the reminder
	c.reminded(t, 1)
	c.stays(t, "review", 800*time.Millisecond)
}

// TestEndNoteSurvivesDeadlock: the thread's end reports to the coordinator inside the ending
// transaction (a savepoint); when that report is picked as a deadlock victim (40P01) — another
// transaction holds the coordinator's row and waits for the project row the ending transaction
// already holds — the thread still ends and the coordinator still gets its note, sent after the
// commit in a transaction of its own.
func TestEndNoteSurvivesDeadlock(t *testing.T) {
	c, lead := newEndCase(t, "购物车做完了")
	c.update(t, map[string]any{"status": "review"})
	c.reminded(t, 1)
	turnStarted(lead)
	lead.mustCall("finish", map[string]string{"summary": "购物车做完了"})
	eventually(t, "end pending", func() bool { return c.row(t).DonePendingAt != nil })
	coord, _, err := c.w.e.Orch.EnsureCoordinator(c.w.ctx, c.row(t).UserID, c.thread.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	db := c.w.e.Core.Pool.SQL()
	other, err := db.BeginTx(c.w.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback() }()
	var pid int
	if err := other.QueryRow(`SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Exec(`SELECT 1 FROM at_employees WHERE id = $1 FOR UPDATE`, coord.ID); err != nil {
		t.Fatal(err)
	}
	replied := make(chan struct{})
	go func() { defer close(replied); finalReply(lead, "最终汇报：购物车做完了") }()
	// The ending transaction (project row held since its first event) now waits on the coordinator's row.
	eventually(t, "end waits on the coordinator row", func() bool {
		var n int
		_ = db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))`, pid).Scan(&n)
		return n > 0
	})
	// Close the cycle: the other side now waits for the project row. The ending transaction waited
	// first, so its report is the deadlock victim; the other side gets the row once it commits.
	if _, err := other.Exec(`SELECT 1 FROM at_projects WHERE id = $1 FOR UPDATE`, c.thread.ProjectID); err != nil {
		t.Fatalf("other side: %v", err)
	}
	if err := other.Rollback(); err != nil {
		t.Fatal(err)
	}
	c.waitFor(t, "done", func(v core.ThreadView) bool { return v.Status == "done" })
	eventually(t, "coordinator note after the deadlock", func() bool { return strings.HasSuffix(doneNote(t, c.w, c.thread.ProjectID), "] 购物车做完了") })
	<-replied
}

// newQuietEndCase is newEndCase whose merge loop runs only when kicked (open_pr, a turn's end):
// no periodic pass hides what a kick does or does not do.
func newQuietEndCase(t *testing.T) (*acceptCase, *fakeAgent) {
	t.Helper()
	c := newAcceptCaseWith(t, "pr", "running", func(e *engine.Engine) { e.Delivery.PollInterval = time.Hour })
	lead, _ := expectOpen(t, c.w, c.n, "lead-1")
	c.update(t, map[string]any{"summary": "总结"})
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}})
	return c, lead
}

// noReminder fails when the lead got a "可以收尾" reminder while the thread stays in status.
func (c *acceptCase) noReminder(t *testing.T, status, why string) {
	t.Helper()
	c.stays(t, status, 800*time.Millisecond)
	if n := countMessages(t, c.w, c.thread.ID, readyLike); n != 0 {
		t.Fatalf("reminded %s: %d", why, n)
	}
}

// TestNoReminderInOpenPRTurn (#123): open_pr passing its checks in the lead's turn does not
// remind it then (it spawns a run in that turn), nor when that turn ends with the run open, nor
// while the run's result is on its way and in the turn it wakes; the end of that turn does.
func TestNoReminderInOpenPRTurn(t *testing.T) {
	c, lead := newQuietEndCase(t)
	turnStarted(lead)
	c.update(t, map[string]any{"status": "review"})
	c.w.e.Delivery.Kick(c.w.ctx) // what open_pr does
	c.noReminder(t, "review", "in the open_pr turn")
	run := spawned(t, lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "合并、部署"}))
	finalReply(lead, "a1 在做合并和部署")
	c.noReminder(t, "review", "with a run open")
	turnStarted(lead)
	lead.mustCall("cancel_agent", map[string]any{"handle": run, "reason": "做完了"})
	finalReply(lead, "等 a1 的结果")
	c.noReminder(t, "review", "before the run's result reached the lead")
	lead.expectSend("[Agent a1")
	turnStarted(lead)
	c.w.e.Delivery.Kick(c.w.ctx) // a merge loop pass in the woken turn
	c.noReminder(t, "review", "in the turn the result woke")
	finalReply(lead, "收到结果")
	c.reminded(t, 1)
}

// TestFinishInResultTurnNotReminded (#123): a run's result wakes the lead after its PR was
// merged; no reminder comes in that turn, the lead finishes in it and the thread ends after it.
func TestFinishInResultTurnNotReminded(t *testing.T) {
	c, lead := newQuietEndCase(t)
	run := spawned(t, lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "合并 PR"}))
	c.update(t, map[string]any{"status": "review"})
	c.set(func(gh *fakeGitHub) { gh.pulls["o/r#"+itoa(c.pr)].merged = true })
	payload, _ := json.Marshal(map[string]any{"action": "closed", "pull_request": map[string]any{"html_url": prURL("o/r", c.pr), "merged": true}})
	if err := c.w.e.Delivery.GitHubEvent(c.w.ctx, "pull_request", payload); err != nil {
		t.Fatal(err)
	}
	lead.mustCall("cancel_agent", map[string]any{"handle": run, "reason": "合并了"})
	c.w.e.Delivery.Kick(c.w.ctx)
	c.noReminder(t, "review", "before the run's result reached the lead")
	// The result is sent and the lead not in its turn yet: a merge loop pass then must not remind.
	eventually(t, "result sent", func() bool { return runDelivered(t, c.w, run) })
	c.w.e.Delivery.Kick(c.w.ctx)
	c.noReminder(t, "review", "with the result on its way to the lead")
	lead.expectSend("[Agent a1")
	turnStarted(lead)
	c.w.e.Delivery.Kick(c.w.ctx)
	c.noReminder(t, "review", "in the turn the result woke")
	finishInTurn(t, lead, "总结", "最终汇报：合并了", c.status(t))
	if n := countMessages(t, c.w, c.thread.ID, readyLike); n != 0 {
		t.Fatalf("reminded: %d", n)
	}
}

// TestFinishRecordsMergeItReads: a PR merged on GitHub that the merge loop has not seen yet is
// recorded by finish reading the checks (pr_state merged on the thread too), so it ends the thread.
func TestFinishRecordsMergeItReads(t *testing.T) {
	c, lead := newQuietEndCase(t)
	c.update(t, map[string]any{"status": "review"})
	c.w.e.Delivery.Kick(c.w.ctx)
	c.reminded(t, 1)
	c.set(func(gh *fakeGitHub) { gh.pulls["o/r#"+itoa(c.pr)].merged = true })
	finishInTurn(t, lead, "总结", "最终汇报：合并了", c.status(t))
	if v := c.view(t); v.PRState != "merged" || v.Repos[0].PRState != "merged" {
		t.Fatalf("merge not recorded: %q %+v", v.PRState, v.Repos)
	}
}

// TestStalledLeadReminded: a lead whose turn ends with the plan open and nothing that would wake
// it (its run delivered, no schedule, merge or card) is reminded once after StallGrace (phase
// lead_idle, 进行中); stopped again after it, a grace period later the coordinator is told once and the
// thread reads stalled (等你处理). The lead's next turn end clears both marks.
func TestStalledLeadReminded(t *testing.T) {
	tm := startTeam(t)
	tm.w.e.Delivery.StallGrace = 700 * time.Millisecond
	handIn(tm.dev, "做完了")
	tm.lead.expectSend("[Agent a1 · completed]")
	turnStarted(tm.lead)
	finalReply(tm.lead, "CI 还在跑，我在后台等结果")
	row := func() core.Thread {
		th, err := core.ThreadByID(tm.w.ctx, tm.w.e.Core.Pool, tm.thread.ID)
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	phase := func() string {
		v, err := tm.w.e.Core.ThreadViewOf(tm.w.ctx, tm.w.e.Core.Pool, row())
		if err != nil {
			t.Fatal(err)
		}
		return core.PhaseOf(v).ID
	}
	if p := phase(); p != "lead_idle" {
		t.Fatalf("phase %s right after the turn", p)
	}
	tm.lead.expectSend("（平台）[Thread #1 · 停住了]")
	told := func() int { return countMessages(t, tm.w, "", "[Thread #1 · % · 组长停住了]%") }
	turnStarted(tm.lead) // the reminder wakes the lead, which stops again without doing anything
	finalReply(tm.lead, "好的")
	eventually(t, "coordinator told", func() bool { return told() > 0 })
	eventually(t, "stalled", func() bool { return phase() == "stalled" })
	time.Sleep(1500 * time.Millisecond)
	if n, r := told(), countMessages(t, tm.w, tm.thread.ID, "（平台）[Thread #1 · 停住了]%"); n != 1 || r != 1 {
		t.Fatalf("coordinator told %d times, reminders %d", n, r)
	}
	turnStarted(tm.lead)
	finalReply(tm.lead, "继续推进")
	if th := row(); th.StallNudgedAt != nil || th.StalledAt != nil || phase() != "lead_idle" {
		t.Fatalf("marks after the next turn: %v %v (%s)", th.StallNudgedAt, th.StalledAt, phase())
	}
}

// TestStallNotRemindedWhenWoken: nothing reminds a lead that has something to wake it or whose
// plan is done: a scheduled wake-up, a card for the user, the plan done.
func TestStallNotRemindedWhenWoken(t *testing.T) {
	cases := map[string]func(tm *team){
		"schedule": func(tm *team) {
			tm.lead.mustCall("schedule_create", map[string]any{"name": "等 CI", "message": "看 CI", "in_minutes": 10})
		},
		"card":      func(tm *team) { tm.lead.startCall("ask_user", `{"question":"选哪个？"}`) },
		"plan done": func(tm *team) { planDone(tm.lead) },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			tm := startTeam(t)
			tm.w.e.Delivery.StallGrace = 300 * time.Millisecond
			handIn(tm.dev, "做完了")
			tm.lead.expectSend("[Agent a1 · completed]")
			turnStarted(tm.lead)
			setup(tm)
			finalReply(tm.lead, "先这样")
			time.Sleep(1500 * time.Millisecond)
			if n := countMessages(t, tm.w, tm.thread.ID, "（平台）[Thread #1 · 停住了]%"); n != 0 {
				t.Fatalf("reminded %d times", n)
			}
		})
	}
}

// TestStallNotRemindedWithBackgroundTasks (#155): a lead whose turn ends while its session still runs
// a background task (session.state background_tasks) is waiting, not stalled: the count reaches the
// thread view, the phase is bg_tasks, no reminder comes and earlier stall marks are cleared. Once
// the node reports no task any more the last-resort reminder works as before.
func TestStallNotRemindedWithBackgroundTasks(t *testing.T) {
	tm := startTeam(t)
	tm.w.e.Delivery.StallGrace = 300 * time.Millisecond
	handIn(tm.dev, "做完了")
	tm.lead.expectSend("[Agent a1 · completed]")
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Table("at_threads").Where("id = ?", tm.thread.ID).Update("stall_nudged_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	gen := protocol.OpenGen(tm.lead.gen)
	state := func(s protocol.SessionStateState, bg *int) {
		tm.lead.send(protocol.TypeSessionState, protocol.SessionState{SessionID: protocol.SessionID(tm.lead.session), OpenGen: &gen, State: s, BackgroundTasks: bg})
	}
	one := 1
	turnStarted(tm.lead)
	state("turn_running", &one) // run_in_background started in the turn
	tm.lead.event("text", func(e *protocol.SessionEvent) {
		reply, final := "CI 在后台跑，结束后继续", true
		e.Text, e.Final = &reply, &final
	})
	turnEnded(tm.lead, 0, 1, 1)
	state("active", &one)
	view := func() core.ThreadView {
		th, err := core.ThreadByID(tm.w.ctx, tm.w.e.Core.Pool, tm.thread.ID)
		if err != nil {
			t.Fatal(err)
		}
		v, err := tm.w.e.Core.ThreadViewOf(tm.w.ctx, tm.w.e.Core.Pool, th)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	eventually(t, "background task in the view", func() bool { v := view(); return v.LeadBackgroundTasks == 1 && core.PhaseOf(v).ID == "bg_tasks" })
	eventually(t, "stall mark cleared", func() bool { return view().StallNudgedAt == nil })
	time.Sleep(1200 * time.Millisecond)
	if n := countMessages(t, tm.w, tm.thread.ID, "（平台）[Thread #1 · 停住了]%"); n != 0 {
		t.Fatalf("reminded %d times while the background task ran", n)
	}
	state("active", nil) // the task ended (the runtime's own turn is not modelled here)
	eventually(t, "no background task", func() bool { return view().LeadBackgroundTasks == 0 })
	tm.lead.expectSend("（平台）[Thread #1 · 停住了]")
}
