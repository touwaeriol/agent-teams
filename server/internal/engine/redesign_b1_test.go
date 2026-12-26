package engine_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/httpapi"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestWaitingOutletsAllAgree puts every waiting kind (question, approval, acceptance, ai_request,
// milestones, reminder, stalled, failed past grace, lead_down past grace) plus negative controls
// (within-grace failed/offline, archived project, muted project) into real PostgreSQL and compares
// every outlet side by side:
//   - GET /api/projects & GET /api/projects/{pid} (project badge)
//   - GET /api/projects/{pid}/home (project.waiting, waiting[], threads[].counts.waiting, phase.group)
//   - GET /api/projects/{pid}/overview (old client endpoint)
//   - GET /api/projects/{pid}/waiting (items[] plus legacy questions[] and reviews[])
//   - GET /api/projects/{pid}/threads (ThreadCounts.waiting and PhaseOf.Group)
//   - GET /api/me/waiting (cross-project inbox)
//   - GET /api/me/notifications, notify.UnreadTotal, SSE badge greeting, and at_notification_items
func TestWaitingOutletsAllAgree(t *testing.T) {
	w := newWorldWith(t, nil, func(e *engine.Engine) { e.Notify.CoalesceWindow = 30 * time.Millisecond })
	tm := teamIn(t, w) // main project (tm.projectID) with thread #1

	// Create a muted second project and an archived third project under the same user.
	var mutedProj, archivedProj httpapi.ProjectView
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "muted-proj", "merge_policy": "manual"}, &mutedProj)
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "archived-proj", "merge_policy": "manual"}, &archivedProj)

	var nSettings orchapi.NotificationSettings
	tm.b.must(200, "GET", "/api/me/notifications", nil, &nSettings)
	nSettings.Settings.MutedProjects = []string{mutedProj.ID}
	tm.b.must(200, "PUT", "/api/me/notifications", nSettings.Settings, nil)

	// Populate the archived project with an open card, then archive it (must be excluded from user totals).
	var archThread core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+archivedProj.ID+"/threads", map[string]any{"title": "arch-t", "brief": "b"}, &archThread)
	tm.inTx(t, func(tx *core.Tx) error {
		_, err := core.InsertQuestion(w.ctx, tx, core.NewQuestion{ConversationID: archThread.ID, ProjectID: archivedProj.ID,
			ThreadID: &archThread.ID, Asker: "lead-1", Audience: "user", Kind: "question", Text: "归档前的问题"})
		return err
	})
	tm.b.must(200, "PATCH", "/api/projects/"+archivedProj.ID, map[string]any{"archived": true}, nil)

	// Populate the muted project with a milestones draft (1) and a manual acceptance thread (1) => 2 waiting items.
	var mutedThread core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+mutedProj.ID+"/threads", map[string]any{"title": "muted-review", "brief": "b"}, &mutedThread)
	tm.inTx(t, func(tx *core.Tx) error {
		if err := core.ReplaceMilestones(w.ctx, tx, mutedProj.ID, []core.MilestoneDraft{{Title: "M-muted"}}); err != nil {
			return err
		}
		_, err := core.SetThreadStatus(w.ctx, tx, mutedThread.ID, "review", "")
		return err
	})
	w.e.Notify.Sync(w.ctx, mutedProj.ID)

	// In the main project (tm.projectID):
	// - coordinator: splits milestones draft (1) and calls notify_user (1) => 2 project-level items
	coordConv := tm.coordinatorConv(t)
	_, coord := projectChat(t, tm, coordConv, map[string]any{"content": "规划里程碑"})
	coord.mustCall("update_milestones", map[string]any{"milestones": []map[string]any{{"title": "一期"}, {"title": "二期"}}})
	coord.mustCall("notify_user", map[string]any{"text": "里程碑拆好了，也请确认资源预算", "summary": "确认资源预算"})

	// - thread #1 (tm.thread): lead asks a question (1), requests an approval (1), and calls notify_user (1) => 3 items on thread #1
	tm.lead.mustCall("ask_user", map[string]any{"question": "用什么缓存？", "options": []string{"Valkey", "Memcached"}})
	tm.lead.mustCall("notify_user", map[string]any{"text": "请确认上线窗口", "summary": "确认上线窗口"})
	tm.inTx(t, func(tx *core.Tx) error {
		q, err := core.InsertQuestion(w.ctx, tx, core.NewQuestion{ConversationID: tm.thread.ID, ProjectID: tm.projectID,
			ThreadID: &tm.thread.ID, Asker: "dev-1", Audience: "user", Kind: "approval", Text: "docker compose up -d"})
		if err != nil {
			return err
		}
		return tx.EmitQuestion(w.ctx, q)
	})

	// Create helper threads in tm.projectID for acceptance, reminder, stalled, failed (past & within grace), lead_down (past & within grace).
	makeThread := func(title string) core.Thread {
		t.Helper()
		var th core.Thread
		tm.inTx(t, func(tx *core.Tx) error {
			p, err := w.e.Store.ProjectOf(w.ctx, tm.ownerID(t), tm.projectID)
			if err != nil {
				return err
			}
			roles, err := w.e.Store.Roles(w.ctx, p.UserID)
			if err != nil {
				return err
			}
			th, err = core.CreateThread(w.ctx, tx, core.NewThread{ProjectID: tm.projectID, UserID: p.UserID, Title: title, Brief: "b", Roles: roles})
			if err != nil {
				return err
			}
			_, err = core.InstantiateThread(w.ctx, tx, th, nil)
			return err
		})
		return th
	}
	tAccept := makeThread("待验收任务")
	tFlowAccept := makeThread("按流程验收任务")
	tRemind := makeThread("提醒任务")
	tStall := makeThread("停住任务")
	tFailOld := makeThread("超时失败任务")
	tFailFresh := makeThread("刚失败任务")
	tDownOld := makeThread("离线过久任务")
	tDownFresh := makeThread("刚离线任务")

	pastGrace := fmt.Sprintf("%d seconds", int((core.WaitingGrace+2*time.Minute)/time.Second))
	now := time.Now()
	due := now.Add(-time.Minute)
	tm.inTx(t, func(tx *core.Tx) error {
		// tAccept: review with merge_error
		if _, err := core.SetThreadStatus(w.ctx, tx, tAccept.ID, "review", ""); err != nil {
			return err
		}
		if err := core.UpdateThread(w.ctx, tx, tAccept.ID, map[string]any{"merge_error": "需要人工解决冲突"}); err != nil {
			return err
		}
		// tFlowAccept: project merge_policy is pr, but its workflow requires manual acceptance
		if err := core.SetThreadFlows(w.ctx, tx, tFlowAccept, []core.ThreadFlow{{ID: "wf_m", Name: "需验收", Delivery: "manual"}}, "pr"); err != nil {
			return err
		}
		if _, err := core.SetThreadStatus(w.ctx, tx, tFlowAccept.ID, "review", ""); err != nil {
			return err
		}
		// tRemind: running with fired reminder
		if _, err := core.SetThreadStatus(w.ctx, tx, tRemind.ID, "running", ""); err != nil {
			return err
		}
		if err := core.SetThreadReminder(w.ctx, tx, tRemind.ID, &due); err != nil {
			return err
		}
		if _, err := core.FireDueReminders(w.ctx, tx, now); err != nil {
			return err
		}
		// tStall: running, plan open, lead spoke, stalled_at set
		if _, err := core.SetThreadStatus(w.ctx, tx, tStall.ID, "running", ""); err != nil {
			return err
		}
		if err := core.ReplacePlan(w.ctx, tx, tStall.ID, []core.PlanStep{{Title: "实现", Status: "doing"}}); err != nil {
			return err
		}
		if _, err := store.Exec(w.ctx, tx, `INSERT INTO at_messages (conversation_id, role, author, kind, content) VALUES ($1, 'leader', 'lead', 'chat', '等一下')`, tStall.ID); err != nil {
			return err
		}
		if err := core.UpdateThread(w.ctx, tx, tStall.ID, map[string]any{"stall_nudged_at": now.Add(-20 * time.Minute), "stalled_at": now}); err != nil {
			return err
		}
		// tFailOld vs tFailFresh
		if _, err := core.SetThreadStatus(w.ctx, tx, tFailOld.ID, "failed", ""); err != nil {
			return err
		}
		if _, err := core.SetThreadStatus(w.ctx, tx, tFailFresh.ID, "failed", ""); err != nil {
			return err
		}
		if _, err := store.Exec(w.ctx, tx, `UPDATE at_threads SET status_since = now() - $2::interval WHERE id = $1`, tFailOld.ID, pastGrace); err != nil {
			return err
		}
		// tDownOld vs tDownFresh
		for _, td := range []struct {
			th  core.Thread
			old bool
		}{{tDownOld, true}, {tDownFresh, false}} {
			if _, err := core.SetThreadStatus(w.ctx, tx, td.th.ID, "running", ""); err != nil {
				return err
			}
			var empID string
			if err := store.QueryRow(w.ctx, tx, `SELECT id FROM at_employees WHERE thread_id = $1 AND tier = 'lead'`, td.th.ID).Scan(&empID); err != nil {
				return err
			}
			if _, err := tx.EmitStatus(w.ctx, core.StatusRow{ProjectID: tm.projectID, ThreadID: &td.th.ID, EmployeeID: empID, Tier: "lead", Role: "lead", State: "offline"}); err != nil {
				return err
			}
			if td.old {
				if _, err := store.Exec(w.ctx, tx, `UPDATE at_employee_status SET since = now() - $2::interval WHERE employee_id = $1`, empID, pastGrace); err != nil {
					return err
				}
			}
		}
		return nil
	})
	w.e.Notify.Sync(w.ctx, tm.projectID)
	w.e.Notify.Sync(w.ctx, mutedProj.ID)

	verifyAllOutlets := func(label string, wantMain, wantMuted int) orchapi.WaitingList {
		t.Helper()
		wantTotal := wantMain + wantMuted

		// 1. GET /api/projects
		var projects []httpapi.ProjectView
		tm.b.must(200, "GET", "/api/projects", nil, &projects)
		byPID := map[string]httpapi.ProjectView{}
		sumUnarchived := 0
		for _, p := range projects {
			byPID[p.ID] = p
			if !p.Archived {
				sumUnarchived += p.Waiting
			}
		}
		if byPID[tm.projectID].Waiting != wantMain || byPID[mutedProj.ID].Waiting != wantMuted || sumUnarchived != wantTotal {
			t.Fatalf("%s: /api/projects main=%d (want %d), muted=%d (want %d), sum=%d (want %d)",
				label, byPID[tm.projectID].Waiting, wantMain, byPID[mutedProj.ID].Waiting, wantMuted, sumUnarchived, wantTotal)
		}

		// 2. GET /api/projects/{pid}, /home, /overview, /waiting, /threads for main project
		var single httpapi.ProjectView
		tm.b.must(200, "GET", "/api/projects/"+tm.projectID, nil, &single)
		home := tm.home(t)
		var ov orchapi.Overview
		tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/overview", nil, &ov)
		var pw orchapi.Waiting
		tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/waiting", nil, &pw)
		var threads []core.ThreadView
		tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/threads", nil, &threads)

		if single.Waiting != wantMain || home.Project.Waiting != wantMain || len(home.Waiting) != wantMain ||
			ov.Project.Waiting != wantMain || len(ov.Waiting.Items) != wantMain || len(pw.Items) != wantMain {
			t.Fatalf("%s: project outlets disagree: single=%d home.proj=%d home.waiting=%d ov.proj=%d ov.items=%d /waiting.items=%d (want %d)",
				label, single.Waiting, home.Project.Waiting, len(home.Waiting), ov.Project.Waiting, len(ov.Waiting.Items), len(pw.Items), wantMain)
		}
		// Legacy /waiting fields stay intact for older clients (questions + approvals, and reviews).
		wantLegacyCards, wantLegacyReviews := 0, 0
		byThreadNo := map[int]int{}
		projLevel := 0
		for _, it := range pw.Items {
			switch it.Kind {
			case core.WaitQuestion, core.WaitApproval:
				wantLegacyCards++
			case core.WaitAcceptance:
				wantLegacyReviews++
			}
			if it.ThreadNo == nil {
				projLevel++
			} else {
				byThreadNo[*it.ThreadNo]++
			}
		}
		if len(pw.Questions) != wantLegacyCards || len(pw.Reviews) != wantLegacyReviews {
			t.Fatalf("%s: legacy /waiting questions=%d (want %d) reviews=%d (want %d)",
				label, len(pw.Questions), wantLegacyCards, len(pw.Reviews), wantLegacyReviews)
		}

		// Every thread's Counts.Waiting and Phase.Group must match pw.Items.
		sumThreadCounts := 0
		for _, tv := range threads {
			wantT := byThreadNo[tv.No]
			if tv.Counts.Waiting != wantT {
				t.Fatalf("%s: thread #%d (%s) counts.waiting=%d, /waiting has %d", label, tv.No, tv.Title, tv.Counts.Waiting, wantT)
			}
			if (wantT > 0) != (tv.Phase.Group == "waiting") {
				t.Fatalf("%s: thread #%d (%s) counts.waiting=%d but phase=%+v", label, tv.No, tv.Title, tv.Counts.Waiting, tv.Phase)
			}
			sumThreadCounts += tv.Counts.Waiting
		}
		if projLevel+sumThreadCounts != wantMain {
			t.Fatalf("%s: projLevel(%d) + sumThreadCounts(%d) != %d", label, projLevel, sumThreadCounts, wantMain)
		}

		// 3. GET /api/me/waiting
		var me orchapi.WaitingList
		tm.b.must(200, "GET", "/api/me/waiting", nil, &me)
		if len(me.Items) != wantTotal {
			t.Fatalf("%s: /api/me/waiting=%d, want %d", label, len(me.Items), wantTotal)
		}

		// 4. System notifications: UnreadTotal, /api/me/notifications, SSE badge, and open notification rows.
		var notifSettings struct {
			UnreadTotal int `json:"unread_total"`
		}
		tm.b.must(200, "GET", "/api/me/notifications", nil, &notifSettings)
		unread, err := w.e.Notify.UnreadTotal(w.ctx, tm.ownerID(t))
		if err != nil {
			t.Fatal(err)
		}
		var openRows int
		if err := store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT count(*) FROM at_notification_items i
			JOIN at_projects p ON p.id = i.project_id
			WHERE i.user_id = $1 AND NOT p.archived AND i.status <> 'resolved'`, tm.ownerID(t)).Scan(&openRows); err != nil {
			t.Fatal(err)
		}
		_, greet, err := w.e.Notify.Badge(tm.ownerID(t))(w.ctx)
		if err != nil {
			t.Fatal(err)
		}
		wantGreet := fmt.Sprintf(`{"op":"badge","tag":"badge","unread_total":%d}`, wantTotal)
		if notifSettings.UnreadTotal != wantTotal || unread != wantTotal || openRows != wantTotal || string(greet) != wantGreet {
			t.Fatalf("%s: notifications disagree: api=%d UnreadTotal=%d openRows=%d greet=%s (want %d)",
				label, notifSettings.UnreadTotal, unread, openRows, string(greet), wantTotal)
		}
		return me
	}

	// Main project has all 9 kinds:
	// thread #1: question + approval + ai_request (3)
	// coordinator: milestones + ai_request (2)
	// tAccept (1) + tFlowAccept (1) + tRemind (1) + tStall (1) + tFailOld (1) + tDownOld (1) = 6
	// tFailFresh (0) + tDownFresh (0) = 0
	// Total main = 11; muted = 2 => user total = 13.
	me := verifyAllOutlets("all 9 kinds open", 11, 2)
	for _, kind := range core.WaitingKinds {
		if !slices.ContainsFunc(me.Items, func(it core.WaitingItem) bool { return it.ProjectID == tm.projectID && it.Kind == kind }) {
			t.Fatalf("missing kind %s in main project items: %+v", kind, me.Items)
		}
	}

	// Reply to both conversations (clears 2 ai_requests), confirm milestones (clears 1), clear reminder (clears 1),
	// override tFlowAccept to auto (clears 1 in main => 11 - 5 = 6), and override mutedThread in manual mutedProj to pr (clears 1 in muted => 2 - 1 = 1).
	tm.b.must(202, "POST", "/api/conversations/"+coordConv+"/messages", map[string]any{"content": "预算确认通过"}, nil)
	tm.b.must(202, "POST", "/api/conversations/"+tm.thread.ID+"/messages", map[string]any{"content": "今晚十点上线"}, nil)
	var ms core.MilestoneList
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/milestones", nil, &ms)
	tm.b.must(200, "PUT", "/api/projects/"+tm.projectID+"/milestones", map[string]any{
		"rev": ms.Rev, "items": []map[string]any{{"id": ms.Items[0].ID, "title": "一期"}, {"id": ms.Items[1].ID, "title": "二期"}}}, nil)
	tm.b.must(200, "DELETE", "/api/threads/"+tRemind.ID+"/reminder", nil, nil)
	var patchedFlow core.ThreadView
	tm.b.must(200, "PATCH", "/api/threads/"+tFlowAccept.ID, map[string]any{"delivery": "auto"}, &patchedFlow)
	if patchedFlow.MergePolicy != "auto" || patchedFlow.Delivery != (core.ThreadDelivery{Value: "auto", Source: "thread"}) ||
		patchedFlow.Phase.ID != "checks" || patchedFlow.Phase.Group != "active" {
		t.Fatalf("patchedFlow = %+v", patchedFlow)
	}
	tm.b.must(200, "PATCH", "/api/threads/"+mutedThread.ID, map[string]any{"delivery": "pr"}, nil)
	w.e.Notify.Sync(w.ctx, tm.projectID)
	w.e.Notify.Sync(w.ctx, mutedProj.ID)

	after := verifyAllOutlets("after resolving ai_requests, milestones, reminder, per-thread deliveries", 6, 1)
	for _, gone := range []string{core.WaitAIRequest, core.WaitMilestones, core.WaitReminder} {
		if slices.ContainsFunc(after.Items, func(it core.WaitingItem) bool { return it.ProjectID == tm.projectID && it.Kind == gone }) {
			t.Fatalf("kind %s still present in main project after resolution", gone)
		}
	}
}

// TestHomeFixedQueriesAnd200Threads verifies that GET /api/projects/{pid}/home (and /overview)
// returns only open threads plus the 20 latest ended ones (excluding archived), runs a strictly
// fixed number of SQL queries regardless of thread count, and measures latency at 200 threads.
func TestHomeFixedQueriesAnd200Threads(t *testing.T) {
	w := newWorldWith(t, nil, func(e *engine.Engine) {
		e.Timers.Interval = time.Hour
	})
	b := w.signUp("perf200@example.com")
	b.must(200, "GET", "/api/roles", nil, nil)
	var p httpapi.ProjectView
	b.must(201, "POST", "/api/projects", map[string]any{"name": "perf", "goal": "200 任务性能验证"}, &p)

	var userID string
	if err := store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT user_id FROM at_projects WHERE id = $1`, p.ID).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	roles, err := w.e.Store.Roles(w.ctx, userID)
	if err != nil {
		t.Fatal(err)
	}

	var stmtCount atomic.Int64
	cb := w.e.Core.Pool.Gorm(w.ctx).Callback()
	inc := func(db *gorm.DB) {
		if db.Statement != nil && db.Statement.Context != nil && httpapi.CurrentSessionHash(db.Statement.Context) != "" {
			stmtCount.Add(1)
		}
	}
	for _, err := range []error{
		cb.Query().Before("gorm:query").Register("test:home_q", inc),
		cb.Row().Before("gorm:row").Register("test:home_r", inc),
		cb.Raw().Before("gorm:raw").Register("test:home_raw", inc),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	measureHome := func() (orchapi.ProjectHome, int, time.Duration) {
		t.Helper()
		var h orchapi.ProjectHome
		before := stmtCount.Load()
		start := time.Now()
		b.must(200, "GET", "/api/projects/"+p.ID+"/home", nil, &h)
		return h, int(stmtCount.Load() - before), time.Since(start)
	}

	// Seed a rich baseline of 30 threads (5 open, 23 done/failed, 2 archived) with every feature
	// that triggers a batch query (parent, queued, plan, message, deliverable, repo PR, usage).
	seedThreads := func(from, to int) {
		t.Helper()
		var firstID *string
		err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
			for i := from; i < to; i++ {
				var srcID int64 = int64(10000 + i)
				if _, err := store.Exec(w.ctx, tx, `INSERT INTO at_conversations (id, user_id, title, project_id, kind)
					VALUES ($1, $2, 'coord', $3, 'coordinator') ON CONFLICT (id) DO NOTHING`, "coord_"+p.ID, userID, p.ID); err != nil {
					return err
				}
				if _, err := store.Exec(w.ctx, tx, `INSERT INTO at_messages (id, conversation_id, role, author, kind, content)
					VALUES ($1, $2, 'user', 'user', 'chat', '需求')`, srcID, "coord_"+p.ID); err != nil {
					return err
				}
				th, err := core.CreateThread(w.ctx, tx, core.NewThread{
					ProjectID: p.ID, UserID: userID, Title: fmt.Sprintf("任务-%03d", i),
					Brief: strings.Repeat("详细需求说明 ", 20), ParentID: firstID, SourceMessageID: &srcID, Roles: roles,
				})
				if err != nil {
					return err
				}
				if firstID == nil {
					id := th.ID
					firstID = &id
				}
				emps, err := core.InstantiateThread(w.ctx, tx, th, nil)
				if err != nil {
					return err
				}
				sessID := fmt.Sprintf("sess_perf_%d", i)
				if _, err := store.Exec(w.ctx, tx, `INSERT INTO at_agent_sessions (id, employee_id, runtime, cwd, state, thread_id)
					VALUES ($1, $2, 'claude', '/tmp', 'closed', $3)`, sessID, emps[0].ID, th.ID); err != nil {
					return err
				}
				status := "done"
				switch {
				case i%40 == 0:
					status = "queued"
				case i%13 == 0:
					status = "running"
				case i%29 == 0:
					status = "review"
				case i%50 == 49:
					status = "archived"
				}
				if status != "queued" {
					if _, err := core.SetThreadStatus(w.ctx, tx, th.ID, status, ""); err != nil {
						return err
					}
				}
				if _, err := store.Exec(w.ctx, tx, `INSERT INTO at_main_tasks (id, thread_id, pos, title, status)
					VALUES ($1, $2, 0, '步骤一', 'done'), ($3, $2, 1, '步骤二', 'doing')`,
					fmt.Sprintf("mt_%d_a", i), th.ID, fmt.Sprintf("mt_%d_b", i)); err != nil {
					return err
				}
				if _, err := store.Exec(w.ctx, tx, `INSERT INTO at_messages (conversation_id, role, author, kind, content)
					VALUES ($1, 'leader', 'lead', 'chat', '进展汇报')`, th.ID); err != nil {
					return err
				}
				if _, err := store.Exec(w.ctx, tx, `INSERT INTO at_thread_repos (thread_id, repo, base_branch, branch_created, pr_number, pr_state)
					VALUES ($1, 'o/r', 'develop', true, $2, 'open')`, th.ID, i+1); err != nil {
					return err
				}
				if _, err := store.Exec(w.ctx, tx, `INSERT INTO at_deliverables (id, project_id, thread_id, kind, title, detail)
					VALUES ($1, $2, $3, 'doc', $4, '{"hosted":true,"version":1}')`,
					fmt.Sprintf("dl_perf_%d", i), p.ID, th.ID, fmt.Sprintf("报告-%d", i)); err != nil {
					return err
				}
				if _, err := store.Exec(w.ctx, tx, `INSERT INTO at_usage (session_id, project_id, thread_id, turn_id, input_tokens, output_tokens, cost_usd)
					VALUES ($1, $2, $3, 'turn-1', 1000, 500, 0.05)`, sessID, p.ID, th.ID); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	seedThreads(0, 30)
	_, _ = func() (int, time.Duration) { _, q, d := measureHome(); return q, d }() // warm up auth/session caches
	h30, q30, d30 := measureHome()

	// Scale up to 200 threads total.
	seedThreads(30, 200)
	h200, q200, d200 := measureHome()

	var totalElapsed time.Duration
	const runs = 5
	for range runs {
		_, q, d := measureHome()
		if q != q30 {
			t.Fatalf("200 threads ran %d SQL statements, 30 threads ran %d (not fixed)", q, q30)
		}
		totalElapsed += d
	}
	avg200 := totalElapsed / runs
	t.Logf("home query count: 30 threads = %d SQL (%v), 200 threads = %d SQL (first %v, %d-run avg %v), returned %d threads",
		q30, d30, q200, d200, runs, avg200, len(h200.Threads))

	if q200 != q30 {
		t.Fatalf("query count grew with threads: 30->%d, 200->%d", q30, q200)
	}

	// Verify only open threads + at most 20 ended threads are returned, and zero archived threads.
	ended30, ended200 := 0, 0
	for _, tv := range h30.Threads {
		if tv.Status == "archived" {
			t.Fatal("archived thread on home (30)")
		}
		if core.ThreadEnded(tv.Status) {
			ended30++
		}
	}
	open200 := 0
	for _, tv := range h200.Threads {
		if tv.Status == "archived" {
			t.Fatal("archived thread on home (200)")
		}
		if core.ThreadEnded(tv.Status) {
			ended200++
		} else {
			open200++
		}
	}
	if ended30 != 20 || ended200 != 20 || open200 == 0 || len(h200.Threads) != open200+20 {
		t.Fatalf("home threads cap broken: 30->ended=%d, 200->open=%d ended=%d total=%d", ended30, open200, ended200, len(h200.Threads))
	}

	// Legacy /overview keeps the full thread list (including archived and >20 ended threads) for older clients.
	var ov orchapi.Overview
	b.must(200, "GET", "/api/projects/"+p.ID+"/overview", nil, &ov)
	if len(ov.Threads) != 200 || ov.Nodes == nil || ov.Memory == nil {
		t.Fatalf("legacy /overview threads=%d (want 200)", len(ov.Threads))
	}
}

// TestCIFailureDoesNotRecordReviewFeed verifies that failing PR checks under both auto and pr move
// the thread back to running for the lead to fix without recording a bogus thread_review ("合并未完成，等你处理"),
// whereas a genuine merge failure that keeps the thread in review awaiting the user does record thread_review.
func TestCIFailureDoesNotRecordReviewFeed(t *testing.T) {
	for _, policy := range []string{"auto", "pr"} {
		t.Run(policy, func(t *testing.T) {
			c, lead := newDeliveryCase(t, policy, "")
			c.checks("failure")
			c.update(t, map[string]any{"status": "review"})
			c.w.e.Delivery.Kick(c.w.ctx)
			lead.expectSend("CI 失败")
			c.waitFor(t, "back to running", func(v core.ThreadView) bool { return v.Status == "running" })

			var ch orchapi.ProjectChanges
			c.b.must(200, "GET", "/api/projects/"+c.thread.ProjectID+"/changes", nil, &ch)
			for _, it := range ch.Items {
				if it.Kind == core.FeedThreadReview {
					t.Fatalf("policy %s: CI failure erroneously recorded thread_review: %+v", policy, it)
				}
			}
		})
	}

	t.Run("accepted_merge_conflict_records_review", func(t *testing.T) {
		c := newAcceptCase(t, "pr", "review")
		c.checks("success")
		c.set(func(gh *fakeGitHub) { gh.mergeFail["o/r#"+itoa(c.pr)] = 409 })
		c.accept(t)
		c.waitFor(t, "merge failure reported", func(v core.ThreadView) bool { return v.PRState == "open" && v.MergeError != nil })

		var ch orchapi.ProjectChanges
		c.b.must(200, "GET", "/api/projects/"+c.thread.ProjectID+"/changes", nil, &ch)
		if !slices.ContainsFunc(ch.Items, func(it core.FeedEntry) bool { return it.Kind == core.FeedThreadReview }) {
			t.Fatalf("expected thread_review when accepted merge failed in review, got %+v", ch.Items)
		}
	})
}

// TestEndToEndChangesAndFeed exercises real MCP tools (update_plan, publish_deliverable, finish)
// and PR acceptance/merge through the HTTP API, checking GET /api/projects/{pid}/changes,
// GET /api/projects/{pid}/home and GET /api/me/feed.
func TestEndToEndChangesAndFeed(t *testing.T) {
	tm := startTeam(t)

	// Thread #1 already started when startTeam opened it -> thread_opened is recorded.
	// Lead creates a 3-step plan, then completes 2 steps in one batch call, then publishes a deliverable and finishes.
	tm.lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{
		{"title": "调研", "status": "doing"},
		{"title": "编码", "status": "todo"},
		{"title": "验证", "status": "todo"},
	}})
	tm.lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{
		{"title": "调研", "status": "done"},
		{"title": "编码", "status": "done"},
		{"title": "验证", "status": "doing"},
	}})
	tm.lead.mustCall("publish_deliverable", map[string]any{"kind": "doc", "title": "调研结论", "url": "https://example.com/doc"})
	tm.lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{
		{"title": "调研", "status": "done"},
		{"title": "编码", "status": "done"},
		{"title": "验证", "status": "done"},
	}})
	tm.b.must(200, "POST", "/api/threads/"+tm.thread.ID+"/complete", map[string]string{"summary": "全部搞定"}, nil)

	var ch orchapi.ProjectChanges
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/changes", nil, &ch)
	var kinds []string
	for _, it := range slices.Backward(ch.Items) {
		kinds = append(kinds, it.Kind)
	}
	want := "thread_opened,step_done,deliverable,step_done,thread_done"
	if got := strings.Join(kinds, ","); got != want {
		t.Fatalf("changes kinds = %s, want %s (%+v)", got, want, ch.Items)
	}
	var feed orchapi.FeedPage
	tm.b.must(200, "GET", "/api/me/feed", nil, &feed)
	if len(feed.Items) != 1 || feed.Items[0].Kind != core.FeedThreadDone || feed.Unseen != 1 {
		t.Fatalf("inbox feed = %+v", feed)
	}

	// PR open -> user accepts -> PR merged -> thread done in an acceptance project.
	ac := newAcceptCase(t, "manual", "running")
	if err := ac.w.e.Core.InTx(ac.w.ctx, func(tx *core.Tx) error {
		_, err := core.SetThreadStatus(ac.w.ctx, tx, ac.thread.ID, "review", "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ac.b.must(200, "POST", "/api/threads/"+ac.thread.ID+"/accept", map[string]any{}, nil)
	ac.waitFor(t, "accepted PR merged and thread done", func(v core.ThreadView) bool { return v.Status == "done" && v.PRState == "merged" })

	var prChanges orchapi.ProjectChanges
	ac.b.must(200, "GET", "/api/projects/"+ac.thread.ProjectID+"/changes", nil, &prChanges)
	var prKinds []string
	for _, it := range slices.Backward(prChanges.Items) {
		prKinds = append(prKinds, it.Kind)
	}
	if got := strings.Join(prKinds, ","); got != "thread_opened,pr_opened,thread_review,pr_merged,thread_done" {
		t.Fatalf("PR lifecycle changes = %s (%+v)", got, prChanges.Items)
	}
}

// TestConcurrentSetStatusNoDeadlock flips 6 threads of the same manual-acceptance project between
// review and running via real Orch.SetStatus transactions concurrently (each review transition writes
// at_feed and delivers a status report to the coordinator under LockProject), and also stresses
// concurrent InsertDeliverable calls in the same project, asserting 0 database deadlocks (40P01).
func TestConcurrentSetStatusNoDeadlock(t *testing.T) {
	w := newWorldWith(t, nil, func(e *engine.Engine) { e.Timers.Interval = time.Hour })
	tm := teamIn(t, w)
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"merge_policy": "manual"}, nil)

	const workers = 6
	const flipsPerWorker = 50 // 6 * 50 = 300 concurrent real Orch.SetStatus flips
	threadIDs := make([]string, workers)
	threadIDs[0] = tm.thread.ID
	for i := 1; i < workers; i++ {
		var tv core.ThreadView
		tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{
			"title": fmt.Sprintf("并发状态任务-%d", i+1),
			"brief": "并发压测",
		}, &tv)
		threadIDs[i] = tv.ID
	}
	// Put all 6 threads in running so flips alternate review <-> running cleanly.
	tm.inTx(t, func(tx *core.Tx) error {
		for _, id := range threadIDs {
			if _, err := core.SetThreadStatus(w.ctx, tx, id, "running", ""); err != nil {
				return err
			}
		}
		return nil
	})

	start := make(chan struct{})
	var wg sync.WaitGroup
	var deadlocks, otherErrs atomic.Int64
	var sampleErr atomic.Value
	for i, tid := range threadIDs {
		wg.Add(1)
		go func(worker int, threadID string) {
			defer wg.Done()
			<-start
			for step := range flipsPerWorker {
				next := "review"
				if step%2 == 1 {
					next = "running"
				}
				err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
					cur, err := core.LockThread(w.ctx, tx, threadID)
					if err != nil {
						return err
					}
					return w.e.Orch.SetStatus(w.ctx, tx, cur, next, "")
				})
				if err != nil {
					if strings.Contains(err.Error(), "40P01") || strings.Contains(strings.ToLower(err.Error()), "deadlock") {
						deadlocks.Add(1)
					} else {
						otherErrs.Add(1)
					}
					sampleErr.CompareAndSwap(nil, fmt.Sprintf("worker %d step %d (%s): %v", worker, step, next, err))
				}
			}
		}(i, tid)
	}
	close(start)
	wg.Wait()

	t.Logf("concurrent Orch.SetStatus (%d threads x %d flips = %d txs): deadlocks=%d otherErrs=%d",
		workers, flipsPerWorker, workers*flipsPerWorker, deadlocks.Load(), otherErrs.Load())
	if deadlocks.Load() > 0 || otherErrs.Load() > 0 {
		t.Fatalf("concurrent Orch.SetStatus failed: deadlocks=%d otherErrs=%d sample=%v",
			deadlocks.Load(), otherErrs.Load(), sampleErr.Load())
	}

	// Also stress concurrent InsertDeliverable in the same project (child table FK + AddFeed LockProject).
	startDeliv := make(chan struct{})
	var delivDeadlocks, delivErrs atomic.Int64
	for i, tid := range threadIDs {
		wg.Add(1)
		go func(worker int, threadID string) {
			defer wg.Done()
			<-startDeliv
			for step := range 20 {
				tidCopy := threadID
				err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
					_, err := core.InsertDeliverable(w.ctx, tx, core.NewDeliverable{
						ProjectID: tm.projectID, ThreadID: &tidCopy, Kind: "doc",
						Title: fmt.Sprintf("报告-%d-%d", worker, step), URL: "https://example.com/r",
					})
					return err
				})
				if err != nil {
					if strings.Contains(err.Error(), "40P01") || strings.Contains(strings.ToLower(err.Error()), "deadlock") {
						delivDeadlocks.Add(1)
					} else {
						delivErrs.Add(1)
					}
				}
			}
		}(i, tid)
	}
	close(startDeliv)
	wg.Wait()
	if delivDeadlocks.Load() > 0 || delivErrs.Load() > 0 {
		t.Fatalf("concurrent InsertDeliverable failed: deadlocks=%d otherErrs=%d", delivDeadlocks.Load(), delivErrs.Load())
	}
}

// TestPerThreadManualSwitchRecordsReviewFeed verifies N3: when a thread is already in review under
// a non-manual project policy (pr), switching that single thread to manual delivery via PATCH
// /api/threads/{tid} OR recording a stricter manual workflow via update_plan(flows) records a
// thread_review feed entry once.
func TestPerThreadManualSwitchRecordsReviewFeed(t *testing.T) {
	tm := startTeam(t) // project merge_policy defaults to "pr"

	// Create a second thread and a manual-delivery workflow enabled on the project.
	var second core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "流程转手动任务", "brief": "测试流程切换"}, &second)
	var manualFlow struct {
		ID string `json:"id"`
	}
	tm.b.must(201, "POST", "/api/workflows", map[string]any{
		"name": "需人工验收", "description": "交付要人工确认",
		"steps":              []map[string]any{{"id": "s1", "name": "实施", "instructions": "做完等人工确认"}},
		"enabled_by_default": true, "delivery": "manual",
	}, &manualFlow)
	_ = manualFlow

	// Move both threads to review while effective delivery is still "pr": 0 thread_review entries.
	tm.inTx(t, func(tx *core.Tx) error {
		if _, err := core.SetThreadStatus(tm.w.ctx, tx, tm.thread.ID, "running", ""); err != nil {
			return err
		}
		if _, err := core.SetThreadStatus(tm.w.ctx, tx, tm.thread.ID, "review", ""); err != nil {
			return err
		}
		if _, err := core.SetThreadStatus(tm.w.ctx, tx, second.ID, "review", ""); err != nil {
			return err
		}
		return nil
	})
	reviewChanges := func() []core.FeedEntry {
		t.Helper()
		var ch orchapi.ProjectChanges
		tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/changes", nil, &ch)
		var out []core.FeedEntry
		for _, it := range ch.Items {
			if it.Kind == core.FeedThreadReview {
				out = append(out, it)
			}
		}
		return out
	}
	if got := reviewChanges(); len(got) != 0 {
		t.Fatalf("entering review under pr should not record thread_review, got %+v", got)
	}

	// 1. User switches thread #2 to manual delivery (twice to ensure idempotency): 1 thread_review entry.
	tm.b.must(200, "PATCH", "/api/threads/"+second.ID, map[string]any{"delivery": "manual"}, nil)
	tm.b.must(200, "PATCH", "/api/threads/"+second.ID, map[string]any{"delivery": "manual"}, nil)
	if got := reviewChanges(); len(got) != 1 || got[0].ThreadNo == nil || *got[0].ThreadNo != second.No {
		t.Fatalf("PATCH delivery=manual in review should record 1 thread_review for #%d, got %+v", second.No, got)
	}

	// 2. Lead of thread #1 (already in review under pr) records manual workflow via update_plan: +1 thread_review entry.
	tm.lead.mustCall("update_plan", map[string]any{
		"steps": []map[string]string{{"title": "收尾", "status": "doing"}},
		"flows": []string{"需人工验收"},
	})
	if got := reviewChanges(); len(got) != 2 {
		t.Fatalf("update_plan flows=[需人工验收] in review should add thread_review (want 2 total), got %+v", got)
	}
}

// TestConcurrentOpenThreadsAndGetCoordinatorNoDeadlock reproduces a24's scenario: opening 7 threads
// concurrently on a project while concurrently polling GET /api/projects/{pid}/coordinator (both on
// brand-new projects whose coordinator does not exist yet, and via the coordinator's parallel
// open_thread tool calls), asserting zero HTTP 500s / 40P01 deadlocks.
func TestConcurrentOpenThreadsAndGetCoordinatorNoDeadlock(t *testing.T) {
	w := newWorldWith(t, nil, func(e *engine.Engine) { e.Timers.Interval = time.Hour })
	tm := teamIn(t, w)

	const rounds = 25
	const openWorkers = 7
	const coordReaders = 4
	var failures atomic.Int64
	var sample atomic.Value

	for round := range rounds {
		var p httpapi.ProjectView
		tm.b.must(201, "POST", "/api/projects", map[string]any{
			"name": fmt.Sprintf("并发开任务-%d", round),
			"goal": "并发开 7 个任务并读统筹",
		}, &p)

		// Phase A: open 7 threads concurrently while also polling GET /coordinator on even rounds;
		// on odd rounds, wait until all 7 threads are open (no coordinator row yet!) and fire
		// GET /coordinator concurrently with status transitions (matching a24's "right after opening 7 threads").
		created := make([]string, openWorkers)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range openWorkers {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-start
				var tv core.ThreadView
				code, raw := tm.b.do("POST", "/api/projects/"+p.ID+"/threads", map[string]any{
					"title": fmt.Sprintf("任务-%d", idx+1),
					"brief": "并发创建并启动",
				})
				if code != 201 {
					failures.Add(1)
					sample.CompareAndSwap(nil, fmt.Sprintf("round %d POST /threads #%d = %d: %s", round, idx+1, code, string(raw)))
					return
				}
				_ = jsonUnmarshal(raw, &tv)
				created[idx] = tv.ID
			}(i)
		}
		if round%2 == 0 {
			for r := range coordReaders {
				wg.Add(1)
				go func(reader int) {
					defer wg.Done()
					<-start
					for poll := range 3 {
						code, raw := tm.b.do("GET", "/api/projects/"+p.ID+"/coordinator", nil)
						if code != 200 {
							failures.Add(1)
							sample.CompareAndSwap(nil, fmt.Sprintf("round %d reader %d poll %d GET /coordinator = %d: %s", round, reader, poll, code, string(raw)))
						}
					}
				}(r)
			}
		}
		close(start)
		wg.Wait()

		if round%2 == 1 {
			afterOpen := make(chan struct{})
			var wgAfter sync.WaitGroup
			for idx, tid := range created {
				if tid == "" {
					continue
				}
				wgAfter.Add(1)
				go func(i int, threadID string) {
					defer wgAfter.Done()
					<-afterOpen
					if i%2 == 0 {
						code, raw := tm.b.do("POST", "/api/threads/"+threadID+"/complete", map[string]string{"summary": "完成"})
						if code != 200 {
							failures.Add(1)
							sample.CompareAndSwap(nil, fmt.Sprintf("round %d complete #%d = %d: %s", round, i, code, string(raw)))
						}
						return
					}
					_ = w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
						cur, err := core.LockThread(w.ctx, tx, threadID)
						if err != nil {
							return err
						}
						return w.e.Orch.SetStatus(w.ctx, tx, cur, "review", "")
					})
				}(idx, tid)
			}
			for r := range coordReaders {
				wgAfter.Add(1)
				go func(reader int) {
					defer wgAfter.Done()
					<-afterOpen
					code, raw := tm.b.do("GET", "/api/projects/"+p.ID+"/coordinator", nil)
					if code != 200 {
						failures.Add(1)
						sample.CompareAndSwap(nil, fmt.Sprintf("round %d post-open reader %d GET /coordinator = %d: %s", round, reader, code, string(raw)))
					}
				}(r)
			}
			close(afterOpen)
			wgAfter.Wait()
		}
	}

	if failures.Load() > 0 {
		t.Fatalf("concurrent open 7 threads + GET /coordinator had %d failures; sample: %v", failures.Load(), sample.Load())
	}
}

func jsonUnmarshal(raw []byte, out any) error { return json.Unmarshal(raw, out) }
