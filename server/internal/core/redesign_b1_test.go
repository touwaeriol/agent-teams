package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestWaitingItemsAllKindsAndPhase: every kind of WaitingItems (question, approval, acceptance,
// ai_request, milestones, reminder, stalled, failed, lead_down), the single grace constant,
// ai_request disappearing as soon as the user replies, and PhaseOf never disagreeing with what
// waits on the user.
func TestWaitingItemsAllKindsAndPhase(t *testing.T) {
	w := newStaffWorld(t)
	st := (&store.Store{}).On(w.s.Pool)
	w.exec(`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('c1', 'u1', 'coord', 'p1', 'coordinator')`)

	// checkInvariant verifies that store badges, WaitingItems, ThreadCounts.Waiting and PhaseOf.Group
	// all agree on the exact same numbers and thread groups.
	seen := map[string]WaitingItem{} // the first item of each kind, for the pages' tests
	checkInvariant := func(what string) []WaitingItem {
		t.Helper()
		items, err := WaitingItems(w.ctx, w.s.Pool, "u1", "p1")
		if err != nil {
			t.Fatalf("%s: WaitingItems: %v", what, err)
		}
		allItems, err := WaitingItems(w.ctx, w.s.Pool, "u1", "")
		if err != nil {
			t.Fatalf("%s: WaitingItems all: %v", what, err)
		}
		proj, err := st.ProjectOf(w.ctx, "u1", "p1")
		if err != nil {
			t.Fatalf("%s: ProjectOf: %v", what, err)
		}
		var userTotal int
		if err := store.QueryRow(w.ctx, w.s.Pool, store.UserWaiting, "u1").Scan(&userTotal); err != nil {
			t.Fatalf("%s: UserWaiting: %v", what, err)
		}
		if proj.Waiting != len(items) || userTotal != len(allItems) || len(items) != len(allItems) {
			t.Fatalf("%s: project.waiting=%d userTotal=%d items=%d all=%d", what, proj.Waiting, userTotal, len(items), len(allItems))
		}
		ts, err := Threads(w.ctx, w.s.Pool, "p1", nil)
		if err != nil {
			t.Fatal(err)
		}
		vs, err := w.s.ThreadViewsOf(w.ctx, w.s.Pool, ts)
		if err != nil {
			t.Fatal(err)
		}
		byThread := map[string]int{}
		projectLevel := 0
		for _, it := range items {
			if it.ThreadID == nil {
				projectLevel++
			} else {
				byThread[*it.ThreadID]++
			}
			name := it.Kind
			if it.DetailText.Params["error"] != "" {
				name += " failed"
			}
			if it.ThreadID == nil {
				name += " coordinator"
			}
			if _, ok := seen[name]; !ok {
				seen[name] = it
			}
		}
		sumThreads := 0
		for _, v := range vs {
			want := byThread[v.ID]
			if v.Counts.Waiting != want {
				t.Fatalf("%s: thread #%d (%s) counts.waiting=%d, items has %d", what, v.No, v.Title, v.Counts.Waiting, want)
			}
			inWaitingGroup := v.Phase.Group == "waiting"
			if (want > 0) != inWaitingGroup {
				t.Fatalf("%s: thread #%d (%s) in WaitingItems=%v (n=%d) but phase=%+v", what, v.No, v.Title, want > 0, want, v.Phase)
			}
			sumThreads += v.Counts.Waiting
		}
		if projectLevel+sumThreads != proj.Waiting {
			t.Fatalf("%s: projectLevel(%d) + sumThreads(%d) != project.waiting(%d)", what, projectLevel, sumThreads, proj.Waiting)
		}
		return items
	}

	hasKind := func(items []WaitingItem, kind string) bool {
		return slices.ContainsFunc(items, func(it WaitingItem) bool { return it.Kind == kind })
	}

	// 1. Milestones draft -> present until confirmed.
	w.tx(func(tx *Tx) error {
		return ReplaceMilestones(w.ctx, tx, "p1", []MilestoneDraft{{Title: "M1"}, {Title: "M2"}})
	})
	if items := checkInvariant("milestones draft"); !hasKind(items, WaitMilestones) {
		t.Fatalf("missing milestones: %+v", items)
	}
	w.tx(func(tx *Tx) error { _, err := ConfirmMilestones(w.ctx, tx, "p1"); return err })
	if items := checkInvariant("milestones confirmed"); hasKind(items, WaitMilestones) {
		t.Fatalf("confirmed milestones still waiting: %+v", items)
	}
	// Put another unconfirmed draft on p1 by clearing milestones_confirmed_at so we keep milestones in the mix.
	w.exec(`UPDATE at_projects SET milestones_confirmed_at = NULL WHERE id = 'p1'`)
	checkInvariant("milestones draft back")

	// 2. Question and approval cards.
	tCard := w.thread("card-thread")
	w.tx(func(tx *Tx) error {
		_, err := SetThreadStatus(w.ctx, tx, tCard.ID, "waiting", "")
		if err != nil {
			return err
		}
		if _, err := InsertQuestion(w.ctx, tx, NewQuestion{ConversationID: tCard.ID, ProjectID: "p1", ThreadID: &tCard.ID,
			Asker: "lead-1", Audience: "user", Kind: "question", Text: "选哪个方案？"}); err != nil {
			return err
		}
		if _, err = InsertQuestion(w.ctx, tx, NewQuestion{ConversationID: tCard.ID, ProjectID: "p1", ThreadID: &tCard.ID,
			Asker: "dev-1", Audience: "user", Kind: "approval", Text: "rm -rf build"}); err != nil {
			return err
		}
		_, err = InsertQuestion(w.ctx, tx, NewQuestion{ConversationID: "c1", ProjectID: "p1",
			Asker: "coordinator", Audience: "user", Kind: "question", Text: "先做哪个？"})
		return err
	})
	if items := checkInvariant("cards open"); !hasKind(items, WaitQuestion) || !hasKind(items, WaitApproval) {
		t.Fatalf("missing card kinds: %+v", items)
	}

	// 3. Acceptance: manual review (by flow or project) waits, pr/auto review without
	// error does not, pr review with merge_error does.
	tFlowReview := w.thread("flow-manual-review")
	w.tx(func(tx *Tx) error {
		if err := SetThreadFlows(w.ctx, tx, tFlowReview, flowsOf("manual"), "pr"); err != nil {
			return err
		}
		_, err := SetThreadStatus(w.ctx, tx, tFlowReview.ID, "review", "")
		return err
	})
	if items := checkInvariant("review under manual flow in pr project"); !slices.ContainsFunc(items, func(it WaitingItem) bool {
		return deref(it.ThreadID) == tFlowReview.ID && it.Kind == WaitAcceptance
	}) {
		t.Fatalf("manual flow review should wait on user: %+v", items)
	}
	w.tx(func(tx *Tx) error {
		return UpdateThread(w.ctx, tx, tFlowReview.ID, map[string]any{"flows": jsonOf(flowsOf("auto"))})
	})
	if items := checkInvariant("review under auto flow in pr project"); slices.ContainsFunc(items, func(it WaitingItem) bool {
		return deref(it.ThreadID) == tFlowReview.ID
	}) {
		t.Fatalf("an auto flow should stop waiting on user: %+v", items)
	}

	tReview := w.thread("review-thread")
	w.tx(func(tx *Tx) error {
		_, err := SetThreadStatus(w.ctx, tx, tReview.ID, "review", "")
		return err
	})
	if items := checkInvariant("review under pr policy"); slices.ContainsFunc(items, func(it WaitingItem) bool { return deref(it.ThreadID) == tReview.ID }) {
		t.Fatalf("pr review without error should not wait on user: %+v", items)
	}
	w.tx(func(tx *Tx) error {
		return UpdateThread(w.ctx, tx, tReview.ID, map[string]any{"merge_error": "冲突"})
	})
	if items := checkInvariant("review with merge_error"); !hasKind(items, WaitAcceptance) {
		t.Fatalf("missing acceptance: %+v", items)
	}

	// 4. ai_request (coordinator and thread lead): disappears after user replies in that conversation,
	// not after a platform system_post.
	tAsk := w.thread("ask-thread")
	w.tx(func(tx *Tx) error {
		_, err := SetThreadStatus(w.ctx, tx, tAsk.ID, "running", "")
		return err
	})
	var coordMsgID, leadMsgID int64
	w.exec(`INSERT INTO at_messages (id, conversation_id, role, author, kind, content) VALUES (101, 'c1', 'leader', '统筹', 'chat', '请确认预算'), (102, $1, 'leader', 'lead-3', 'chat', '请确认接口')`, tAsk.ID)
	coordMsgID, leadMsgID = 101, 102
	w.exec(`INSERT INTO at_notification_items (id, user_id, project_id, thread_id, conversation_id, collapse_key, kind, source_id, summary, url, status) VALUES
		('ntf_c', 'u1', 'p1', NULL, 'c1', 'conv:c1', 'ai_request', $1, '确认预算', $4, 'sent'),
		('ntf_t', 'u1', 'p1', $2, $2, 'conv:' || $2, 'ai_request', $3, '确认接口', $5, 'pending')`,
		fmt.Sprintf("msg:%d", coordMsgID), tAsk.ID, fmt.Sprintf("msg:%d", leadMsgID), "/projects/p1?msg=101", fmt.Sprintf("/projects/p1/threads/%d?msg=102", tAsk.No))
	items := checkInvariant("ai_requests open")
	aiCount := 0
	for _, it := range items {
		if it.Kind == WaitAIRequest {
			aiCount++
		}
	}
	if aiCount != 2 {
		t.Fatalf("want 2 ai_requests, got %d: %+v", aiCount, items)
	}
	// A scheduled system_post must not answer the request.
	w.exec(`INSERT INTO at_messages (id, conversation_id, role, author, kind, content, meta) VALUES (103, 'c1', 'user', 'system', 'chat', 'cron', '{"system_post":true}')`)
	items = checkInvariant("after system_post")
	// Real user reply in coordinator chat clears the coordinator's ai_request immediately.
	w.exec(`INSERT INTO at_messages (id, conversation_id, role, author, kind, content) VALUES (104, 'c1', 'user', 'user', 'chat', '预算批了')`)
	items = checkInvariant("after user replied to coordinator")
	for _, it := range items {
		if it.ID == "msg:101" {
			t.Fatalf("coordinator ai_request still waiting after user reply: %+v", it)
		}
	}
	// Real user reply in thread chat clears the lead's ai_request immediately.
	w.exec(`INSERT INTO at_messages (id, conversation_id, role, author, kind, content) VALUES (105, $1, 'user', 'user', 'chat', '按方案 A')`, tAsk.ID)
	items = checkInvariant("after user replied to lead")
	if hasKind(items, WaitAIRequest) {
		t.Fatalf("lead ai_request still waiting after user reply: %+v", items)
	}

	// 5. Reminder due and cleared.
	tRem := w.thread("reminder-thread")
	due := time.Now().Add(-time.Minute)
	w.tx(func(tx *Tx) error {
		if err := SetThreadReminder(w.ctx, tx, tRem.ID, &due); err != nil {
			return err
		}
		fired, err := FireDueReminders(w.ctx, tx, time.Now())
		if err != nil || len(fired) != 1 {
			t.Fatalf("fired %v %v", fired, err)
		}
		return nil
	})
	if items := checkInvariant("reminder fired"); !hasKind(items, WaitReminder) {
		t.Fatalf("missing reminder: %+v", items)
	}
	w.tx(func(tx *Tx) error { return SetThreadReminder(w.ctx, tx, tRem.ID, nil) })
	if items := checkInvariant("reminder cleared"); hasKind(items, WaitReminder) {
		t.Fatalf("cleared reminder still waiting: %+v", items)
	}

	// 6. Stalled: waits while plan is open and nothing runs; stops waiting when a run starts.
	tStall := w.thread("stalled-thread")
	w.tx(func(tx *Tx) error {
		if _, err := SetThreadStatus(w.ctx, tx, tStall.ID, "running", ""); err != nil {
			return err
		}
		return ReplacePlan(w.ctx, tx, tStall.ID, []PlanStep{{Title: "step 1", Status: "doing"}})
	})
	w.exec(`INSERT INTO at_messages (conversation_id, role, author, kind, content) VALUES ($1, 'leader', 'lead', 'chat', '卡住了')`, tStall.ID)
	now := time.Now()
	w.tx(func(tx *Tx) error {
		return UpdateThread(w.ctx, tx, tStall.ID, map[string]any{"stall_nudged_at": now.Add(-20 * time.Minute), "stalled_at": now})
	})
	if items := checkInvariant("stalled"); !hasKind(items, WaitStalled) {
		t.Fatalf("missing stalled: %+v", items)
	}
	// Spawn a sub-agent run: thread is active (runs), no longer stalled.
	var run AgentRun
	w.tx(func(tx *Tx) error {
		var err error
		run, err = InsertAgentRun(w.ctx, tx, NewAgentRun{ThreadID: tStall.ID, ProjectID: "p1", UserID: "u1", DefKind: RunDefRole,
			DefName: "dev", Spec: RunSpec{Role: store.Role{Role: "dev"}, Runtime: "claude"}, Instruction: "go"})
		return err
	})
	if items := checkInvariant("stalled has a live run"); hasKind(items, WaitStalled) {
		t.Fatalf("thread with live run still reported stalled: %+v", items)
	}
	w.exec(`UPDATE at_agent_runs SET status = 'completed' WHERE id = $1`, run.ID)
	if items := checkInvariant("run completed, stalled again"); !hasKind(items, WaitStalled) {
		t.Fatalf("expected stalled back: %+v", items)
	}

	// 7. Failed thread: within WaitingGrace -> done group, not in WaitingItems; past WaitingGrace -> waiting.
	tFail := w.thread("failed-thread")
	w.tx(func(tx *Tx) error {
		_, err := SetThreadStatus(w.ctx, tx, tFail.ID, "failed", "")
		return err
	})
	if items := checkInvariant("failed within grace"); hasKind(items, WaitFailed) {
		t.Fatalf("freshly failed thread should give coordinator grace: %+v", items)
	}
	w.exec(`UPDATE at_threads SET status_since = now() - $2::interval WHERE id = $1`,
		tFail.ID, fmt.Sprintf("%d seconds", int((WaitingGrace+time.Minute)/time.Second)))
	if items := checkInvariant("failed past grace"); !hasKind(items, WaitFailed) {
		t.Fatalf("failed thread past grace not waiting: %+v", items)
	}

	// 8. Lead down (offline / no_runtime): within WaitingGrace -> active, not in WaitingItems; past -> waiting.
	tDown := w.thread("down-thread")
	w.tx(func(tx *Tx) error {
		_, err := SetThreadStatus(w.ctx, tx, tDown.ID, "running", "")
		return err
	})
	var leadEmpID string
	if err := store.QueryRow(w.ctx, w.s.Pool, `SELECT id FROM at_employees WHERE thread_id = $1 AND tier = 'lead'`, tDown.ID).Scan(&leadEmpID); err != nil {
		t.Fatal(err)
	}
	w.tx(func(tx *Tx) error {
		_, err := tx.EmitStatus(w.ctx, StatusRow{ProjectID: "p1", ThreadID: &tDown.ID, EmployeeID: leadEmpID, Tier: "lead", Role: "lead", State: "offline"})
		return err
	})
	if items := checkInvariant("lead offline within grace"); hasKind(items, WaitLeadDown) {
		t.Fatalf("freshly offline lead should wait for grace: %+v", items)
	}
	w.exec(`UPDATE at_employee_status SET since = now() - $2::interval WHERE employee_id = $1`,
		leadEmpID, fmt.Sprintf("%d seconds", int((WaitingGrace+time.Minute)/time.Second)))
	if items := checkInvariant("lead offline past grace"); !hasKind(items, WaitLeadDown) {
		t.Fatalf("offline lead past grace not waiting: %+v", items)
	}
	// queued + no_runtime past grace also waits on the user.
	w.exec(`UPDATE at_employee_status SET state = 'queued', substate = 'no_runtime', bubble = '没有登录 Claude 的在线节点' WHERE employee_id = $1`, leadEmpID)
	items = checkInvariant("lead no_runtime past grace")
	idx := slices.IndexFunc(items, func(it WaitingItem) bool { return it.Kind == WaitLeadDown })
	if idx < 0 || !strings.Contains(items[idx].Detail, "没有登录 Claude 的在线节点") {
		t.Fatalf("no_runtime detail %+v", items)
	}
	checkWaitingWords(t, seen)
}

// checkWaitingWords: each item opens the page that has its action and says why in words the page can
// translate; the web tests use the same items (webGolden).
func checkWaitingWords(t *testing.T, seen map[string]WaitingItem) {
	t.Helper()
	urls := map[string]string{
		"question": "/projects/p1/threads/%d?card=%s", "approval": "/projects/p1/threads/%d?card=%s", "question coordinator": "/projects/p1?card=%[2]s",
		"acceptance": "/projects/p1/threads/%d?card=review", "acceptance failed": "/projects/p1/threads/%d?card=review",
		"ai_request": "/projects/p1/threads/%d?msg=102", "ai_request coordinator": "/projects/p1?msg=101", "milestones coordinator": "/projects/p1/overview",
		"reminder": "/projects/p1/threads/%d", "stalled": "/projects/p1/threads/%d", "failed": "/projects/p1/threads/%d", "lead_down": "/projects/p1/threads/%d",
	}
	for name, it := range seen {
		no, card := 0, deref(it.QuestionID)
		if it.ThreadNo != nil {
			no = *it.ThreadNo
		}
		want, ok := urls[name]
		if strings.Contains(want, "%") {
			want, _, _ = strings.Cut(fmt.Sprintf(want, no, card), "%!(EXTRA") // a url without a card
		}
		if !ok || it.URL != want {
			t.Errorf("%s opens %q, want %q", name, it.URL, want)
		}
		if it.DetailText.String() != it.Detail || it.Detail == "" || (it.TitleText != nil) != (it.Kind == WaitMilestones) {
			t.Errorf("%s: %q %+v, title %+v", name, it.Detail, it.DetailText, it.TitleText)
		}
		delete(urls, name)
		// What differs between two runs.
		conv, q := "c1", "q-"+strings.ReplaceAll(name, " ", "-")
		if it.ThreadID != nil {
			conv = fmt.Sprintf("t%d", no)
		}
		it.ID = strings.Replace(it.ID, it.ConversationID, conv, 1)
		if card != "" {
			it.ID, it.URL, it.QuestionID = strings.Replace(it.ID, card, q, 1), strings.Replace(it.URL, card, q, 1), &q
		}
		it.ConversationID, it.At = conv, time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
		seen[name] = it
	}
	if len(urls) != 0 {
		t.Errorf("not seen: %v", urls)
	}
	webGolden(t, "waiting.json", seen)
}

// TestFeedSameTxDedupeAndBatchPlan: thread lifecycle, PR open & merge, deliverable publish & version
// updates, and plan step completion all write at_feed in the same transaction without duplicates or
// spam on bulk plan updates.
func TestFeedSameTxDedupeAndBatchPlan(t *testing.T) {
	w := newStaffWorld(t)
	th := w.thread("支付模块")

	entries := func() []FeedEntry {
		t.Helper()
		list, err := ProjectChanges(w.ctx, w.s.Pool, "u1", "p1", time.Now().Add(-time.Hour), 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			if e.TitleText == nil || e.TitleText.String() != e.Title || (e.DetailText != nil) != (e.Kind == FeedStepDone) {
				t.Fatalf("not translatable: %+v", e)
			}
		}
		return list
	}
	kinds := func() string {
		t.Helper()
		list := entries()
		out := make([]string, len(list))
		for i, e := range list {
			out[len(list)-1-i] = e.Kind // chronological order
		}
		return strings.Join(out, ",")
	}

	// Rolled-back transaction leaves no feed row behind (same-tx guarantee).
	errBoom := errors.New("rollback")
	err := w.s.InTx(w.ctx, func(tx *Tx) error {
		if _, err := SetThreadStatus(w.ctx, tx, th.ID, "running", ""); err != nil {
			return err
		}
		if err := ReplacePlan(w.ctx, tx, th.ID, []PlanStep{{Title: "设计", Status: "done"}}); err != nil {
			return err
		}
		draft, err := InsertDeliverable(w.ctx, tx, NewDeliverable{ProjectID: "p1", ThreadID: &th.ID, Kind: "doc", Title: "草稿"})
		if err != nil {
			return err
		}
		if err := DeliverablePublished(w.ctx, tx, draft); err != nil {
			return err
		}
		return errBoom
	})
	if !errors.Is(err, errBoom) || len(entries()) != 0 {
		t.Fatalf("rolled-back tx left feed entries: %v %+v", err, entries())
	}

	// 1. Thread starts once; flipping running <-> waiting / paused never duplicates thread_opened.
	w.tx(func(tx *Tx) error {
		_, err := SetThreadStatus(w.ctx, tx, th.ID, "running", "")
		return err
	})
	for _, st := range []string{"waiting", "running", "paused", "running"} {
		w.tx(func(tx *Tx) error {
			_, err := SetThreadStatus(w.ctx, tx, th.ID, st, "")
			return err
		})
	}
	if got := kinds(); got != "thread_opened" {
		t.Fatalf("after start and flips: %s", got)
	}

	// 2. Plan steps: creating open steps = 0 entries; 1 step done = 1 entry; re-saving = 0;
	// 3 steps done in one ReplacePlan = 1 combined entry (no spam); manual SetMainTaskStatus = 1 entry.
	w.tx(func(tx *Tx) error {
		return ReplacePlan(w.ctx, tx, th.ID, []PlanStep{
			{Title: "建表", Status: "doing"},
			{Title: "接口", Status: "todo"},
			{Title: "前端", Status: "todo"},
			{Title: "联调", Status: "todo"},
			{Title: "测试", Status: "todo"},
		})
	})
	if got := kinds(); got != "thread_opened" {
		t.Fatalf("open plan wrote feed: %s", got)
	}
	w.tx(func(tx *Tx) error {
		return ReplacePlan(w.ctx, tx, th.ID, []PlanStep{
			{Title: "建表", Status: "done"},
			{Title: "接口", Status: "doing"},
			{Title: "前端", Status: "todo"},
			{Title: "联调", Status: "todo"},
			{Title: "测试", Status: "todo"},
		})
	})
	// Re-saving with the same done step and reordered open steps writes nothing.
	w.tx(func(tx *Tx) error {
		return ReplacePlan(w.ctx, tx, th.ID, []PlanStep{
			{Title: "建表", Status: "done"},
			{Title: "前端", Status: "doing"},
			{Title: "接口", Status: "doing"},
			{Title: "联调", Status: "todo"},
			{Title: "测试", Status: "todo"},
		})
	})
	if got := kinds(); got != "thread_opened,step_done" {
		t.Fatalf("single step + resave: %s", got)
	}
	// Bulk completing 3 steps at once produces ONE combined step_done entry, not 3.
	w.tx(func(tx *Tx) error {
		return ReplacePlan(w.ctx, tx, th.ID, []PlanStep{
			{Title: "建表", Status: "done"},
			{Title: "前端", Status: "done"},
			{Title: "接口", Status: "done"},
			{Title: "联调", Status: "done"},
			{Title: "测试", Status: "doing"},
		})
	})
	list := entries()
	if got := kinds(); got != "thread_opened,step_done,step_done" || !strings.Contains(list[0].Title, "3 个步骤") || list[0].Detail != "进度 4/5" {
		t.Fatalf("bulk plan update: %s latest=%+v", got, list[0])
	}
	// SetMainTaskStatus marks the last step done (once).
	steps, err := MainTasks(w.ctx, w.s.Pool, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	lastStep := steps[len(steps)-1]
	for range 2 {
		w.tx(func(tx *Tx) error { return SetMainTaskStatus(w.ctx, tx, th.ID, lastStep.ID, "done", false) })
	}
	if got := kinds(); got != "thread_opened,step_done,step_done,step_done" {
		t.Fatalf("after SetMainTaskStatus twice: %s", got)
	}

	// 3. Deliverable: publish v1 = 1 entry; rename = 0; v2 = 1 entry; lone image = 0.
	var dl Deliverable
	w.tx(func(tx *Tx) error {
		var err error
		dl, err = InsertDeliverable(w.ctx, tx, NewDeliverable{ProjectID: "p1", ThreadID: &th.ID, Kind: "doc",
			Title: "设计说明", Detail: map[string]any{"hosted": true, "version": 1}})
		if err != nil {
			return err
		}
		shot, err := InsertDeliverable(w.ctx, tx, NewDeliverable{ProjectID: "p1", ThreadID: &th.ID, Kind: "design",
			Title: "shot.png", Detail: map[string]any{"hosted": true, "render": "image"}})
		if err != nil {
			return err
		}
		return errors.Join(DeliverablePublished(w.ctx, tx, dl), DeliverablePublished(w.ctx, tx, shot))
	})
	renamed := "支付设计说明"
	w.tx(func(tx *Tx) error {
		_, err := UpdateDeliverable(w.ctx, tx, dl.ID, &renamed, nil)
		return err
	})
	if got := kinds(); got != "thread_opened,step_done,step_done,step_done,deliverable" {
		t.Fatalf("after deliverable v1 + rename: %s", got)
	}
	w.tx(func(tx *Tx) error {
		v2, err := UpdateDeliverable(w.ctx, tx, dl.ID, &renamed, map[string]any{"hosted": true, "version": 2})
		if err != nil {
			return err
		}
		return DeliverablePublished(w.ctx, tx, v2)
	})
	if got := kinds(); got != "thread_opened,step_done,step_done,step_done,deliverable,deliverable" || !strings.Contains(entries()[0].Title, "第 2 版") {
		t.Fatalf("after deliverable v2: %s (%+v)", got, entries()[0])
	}

	// 4. PR open, review (manual or merge_error), PR merge, thread done, thread failed (deduped across archive/unarchive).
	w.tx(func(tx *Tx) error {
		if err := MarkThreadBranch(w.ctx, tx, th.ID, "o/r", "main"); err != nil {
			return err
		}
		if err := SetThreadRepoPR(w.ctx, tx, th.ID, "o/r", 42, "https://github.com/o/r/pull/42"); err != nil {
			return err
		}
		return UpdateThread(w.ctx, tx, th.ID, map[string]any{"pr_number": 42, "pr_url": "https://github.com/o/r/pull/42", "pr_state": "open"})
	})
	// Resubmitting the same PR (pr_state open again) does not duplicate pr_opened.
	w.tx(func(tx *Tx) error {
		return UpdateThread(w.ctx, tx, th.ID, map[string]any{"pr_state": "open", "merge_error": nil})
	})
	// Project merge_policy is pr: entering review without merge_error does not record thread_review;
	// hitting a merge_error that stays in review records thread_review once; merging records pr_merged once.
	w.tx(func(tx *Tx) error {
		_, err := SetThreadStatus(w.ctx, tx, th.ID, "review", "")
		return err
	})
	for range 2 {
		w.tx(func(tx *Tx) error {
			cur, err := ThreadByID(w.ctx, tx, th.ID)
			if err != nil {
				return err
			}
			if err := UpdateThread(w.ctx, tx, th.ID, map[string]any{"merge_error": "合并冲突"}); err != nil {
				return err
			}
			return RecordThreadMergeError(w.ctx, tx, cur, "合并冲突")
		})
	}
	for range 2 {
		w.tx(func(tx *Tx) error {
			cur, err := ThreadByID(w.ctx, tx, th.ID)
			if err != nil {
				return err
			}
			if err := UpdateThread(w.ctx, tx, th.ID, map[string]any{"pr_state": "merged", "merge_error": nil}); err != nil {
				return err
			}
			return RecordPRMerged(w.ctx, tx, cur)
		})
	}
	w.tx(func(tx *Tx) error {
		_, err := SetThreadStatus(w.ctx, tx, th.ID, "done", "")
		return err
	})
	// Archiving and unarchiving back to done does not duplicate thread_done.
	w.tx(func(tx *Tx) error {
		if _, err := SetThreadStatus(w.ctx, tx, th.ID, "archived", ""); err != nil {
			return err
		}
		_, err := SetThreadStatus(w.ctx, tx, th.ID, "done", "")
		return err
	})

	thFail := w.thread("退款模块")
	for range 2 {
		w.tx(func(tx *Tx) error {
			_, err := SetThreadStatus(w.ctx, tx, thFail.ID, "failed", "")
			return err
		})
	}

	want := "thread_opened,step_done,step_done,step_done,deliverable,deliverable,pr_opened,thread_review,pr_merged,thread_done,thread_failed"
	if got := kinds(); got != want {
		t.Fatalf("feed sequence:\n got: %s\nwant: %s", got, want)
	}
	inbox, err := InboxFeed(w.ctx, w.s.Pool, "u1", 0, 20)
	if err != nil || len(inbox) != 2 || inbox[0].Kind != FeedThreadFailed || inbox[1].Kind != FeedThreadDone {
		t.Fatalf("inbox feed: %+v %v", inbox, err)
	}
}

// TestPerThreadDeliveryReviewAndFeed checks that core.AwaitsUser, ReviewsAwaitingUser,
// SetThreadStatus and UpdateThread all follow DeliveryOfThread rather than the project's
// merge_policy alone, and that ThreadView.MergePolicy says the same to older clients.
func TestPerThreadDeliveryReviewAndFeed(t *testing.T) {
	w := newStaffWorld(t)

	// Project p1 has merge_policy = 'pr'.
	// 1. Thread with a manual flow entering review awaits the user and records thread_review.
	tFlow := w.thread("flow-manual")
	w.tx(func(tx *Tx) error {
		if err := SetThreadFlows(w.ctx, tx, tFlow, flowsOf("auto", "manual"), "pr"); err != nil {
			return err
		}
		_, err := SetThreadStatus(w.ctx, tx, tFlow.ID, "review", "")
		return err
	})
	curFlow, err := ThreadByID(w.ctx, w.s.Pool, tFlow.ID)
	if err != nil || !AwaitsUser(curFlow, "pr") {
		t.Fatalf("manual flow thread should await user: %+v %v", curFlow, err)
	}
	vFlow, err := w.s.ThreadViewOf(w.ctx, w.s.Pool, curFlow)
	if err != nil || vFlow.MergePolicy != "manual" || vFlow.Delivery != (ThreadDelivery{Value: "manual", Source: "flow"}) ||
		vFlow.Phase.ID != "acceptance" || vFlow.Phase.Group != "waiting" || vFlow.Counts.Waiting != 1 {
		t.Fatalf("vFlow = %+v (err=%v)", vFlow, err)
	}

	// 2. A manual flow recorded for a thread in review under pr records thread_review in that tx.
	tSwitch := w.thread("switch-manual")
	w.tx(func(tx *Tx) error {
		_, err := SetThreadStatus(w.ctx, tx, tSwitch.ID, "review", "")
		return err
	})
	w.tx(func(tx *Tx) error {
		cur, err := LockThread(w.ctx, tx, tSwitch.ID)
		if err != nil {
			return err
		}
		return SetThreadFlows(w.ctx, tx, cur, flowsOf("manual"), "pr")
	})
	revs, err := ReviewsAwaitingUser(w.ctx, w.s.Pool, "p1")
	if err != nil || len(revs) != 2 {
		t.Fatalf("ReviewsAwaitingUser = %+v %v", revs, err)
	}

	// 3. Switch project to manual, but give a third thread an auto flow: entering review must NOT await user or record thread_review.
	w.exec(`UPDATE at_projects SET merge_policy = 'manual' WHERE id = 'p1'`)
	tAuto := w.thread("flow-auto")
	w.tx(func(tx *Tx) error {
		if err := SetThreadFlows(w.ctx, tx, tAuto, flowsOf("auto"), "manual"); err != nil {
			return err
		}
		_, err := SetThreadStatus(w.ctx, tx, tAuto.ID, "review", "")
		return err
	})
	curAuto, err := ThreadByID(w.ctx, w.s.Pool, tAuto.ID)
	if err != nil || AwaitsUser(curAuto, "manual") {
		t.Fatalf("auto thread in manual project must not await user: %+v %v", curAuto, err)
	}
	vAuto, err := w.s.ThreadViewOf(w.ctx, w.s.Pool, curAuto)
	if err != nil || vAuto.MergePolicy != "auto" || vAuto.Delivery != (ThreadDelivery{Value: "auto", Source: "flow"}) ||
		vAuto.Phase.ID != "checks" || vAuto.Phase.Group != "active" || vAuto.Counts.Waiting != 0 ||
		!strings.Contains(vAuto.Phase.Note, "平台自动合并") {
		t.Fatalf("vAuto = %+v (err=%v)", vAuto, err)
	}

	changes, err := ProjectChanges(w.ctx, w.s.Pool, "u1", "p1", time.Now().Add(-time.Hour), 20)
	if err != nil || len(changes) != 2 || changes[0].Kind != FeedThreadReview || changes[1].Kind != FeedThreadReview {
		t.Fatalf("expected exactly 2 thread_review entries (tFlow and tSwitch), got %+v %v", changes, err)
	}
}

// TestAddFeedDoesNotLockUserAcrossProjects: while project A holds an uncommitted transaction that
// wrote a feed entry, project B of the same user can change thread status (and write its own feed
// entry) without waiting on at_users, and both emit their user feed events once committed.
func TestAddFeedDoesNotLockUserAcrossProjects(t *testing.T) {
	w := newStaffWorld(t)
	w.exec(`INSERT INTO at_projects (id, user_id, name, merge_policy) VALUES ('p2', 'u1', 'B', 'pr')`)
	tA := w.thread("proj-a-thread")
	var tB Thread
	w.tx(func(tx *Tx) error {
		var err error
		tB, err = CreateThread(w.ctx, tx, NewThread{ProjectID: "p2", UserID: "u1", Title: "proj-b-thread", Brief: "b"})
		return err
	})

	entered := make(chan struct{})
	release := make(chan struct{})
	errA := make(chan error, 1)
	go func() {
		errA <- w.s.InTx(w.ctx, func(tx *Tx) error {
			if _, err := SetThreadStatus(w.ctx, tx, tA.ID, "running", ""); err != nil {
				return err
			}
			close(entered)
			<-release
			return nil
		})
	}()

	<-entered
	ctxB, cancel := context.WithTimeout(w.ctx, time.Second)
	defer cancel()
	errB := w.s.InTx(ctxB, func(tx *Tx) error {
		_, err := SetThreadStatus(ctxB, tx, tB.ID, "running", "")
		return err
	})
	close(release)
	if err := <-errA; err != nil {
		t.Fatalf("project A tx: %v", err)
	}
	if errB != nil {
		t.Fatalf("project B blocked on uncommitted project A tx: %v", errB)
	}

	evs, err := UserEventsAfter(w.ctx, w.s.Pool, "u1", 0, time.Now().Add(-time.Hour), 20)
	if err != nil {
		t.Fatal(err)
	}
	feedEvents := 0
	for _, ev := range evs {
		if ev.Type == EvFeed {
			feedEvents++
		}
	}
	if feedEvents != 2 {
		t.Fatalf("want 2 user feed events after both commits, got %d (%+v)", feedEvents, evs)
	}
}

// TestFeedStoreClockAndObserverURL: Store.Now drives AddFeed timestamps without a global map, and
// observerFeedURL uses ?finding= directly without looking up findings by title or data.
func TestFeedStoreClockAndObserverURL(t *testing.T) {
	w := newStaffWorld(t)
	fixed := time.Date(2027, 2, 3, 4, 5, 6, 0, time.UTC)
	w.s.Now = func() time.Time { return fixed }
	p1 := "p1"
	w.tx(func(tx *Tx) error {
		if _, _, err := RaiseFinding(w.ctx, tx, NewFinding{ProjectID: p1, Source: FindingFromRule, DedupeKey: "k1", Title: "同名问题"}); err != nil {
			return err
		}
		if err := AddFeed(w.ctx, tx, NewFeed{UserID: "u1", ProjectID: &p1, Kind: FeedObserver, Title: "同名问题",
			URL: "/projects/p1/observer?finding=of_explicit"}); err != nil {
			return err
		}
		return AddFeed(w.ctx, tx, NewFeed{UserID: "u1", ProjectID: &p1, Kind: FeedObserver, Title: "同名问题",
			Data: map[string]any{"finding_id": "of_ignored"}})
	})
	items, err := ProjectChanges(w.ctx, w.s.Pool, "u1", p1, fixed.Add(-time.Minute), 10)
	if err != nil || len(items) != 2 {
		t.Fatalf("items %+v %v", items, err)
	}
	if !items[0].CreatedAt.Equal(fixed) || items[0].URL != "/projects/p1/overview" || items[1].URL != "/projects/p1/overview?finding=of_explicit" {
		t.Fatalf("clock or URL normalization broken: %+v", items)
	}
}
