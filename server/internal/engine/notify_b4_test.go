package engine_test

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/auth"
	"github.com/touwaeriol/agent-teams/server/internal/blobstore/blobtest"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/github"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/notify"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// runNotificationsJob triggers the built-in "notifications" task via the admin endpoint (never
// calling Notify.Sync directly) and waits for that manual run to finish.
func runNotificationsJob(t *testing.T, tm *team) {
	t.Helper()
	var before []orchapi.JobRunView
	tm.b.must(200, "GET", "/api/admin/jobs/notifications/runs", nil, &before)
	prevTop := int64(0)
	if len(before) > 0 {
		prevTop = before[0].ID
	}
	tm.b.must(200, "POST", "/api/admin/jobs/notifications/run", nil, nil)
	eventually(t, "notifications manual run finished", func() bool {
		var runs []orchapi.JobRunView
		tm.b.must(200, "GET", "/api/admin/jobs/notifications/runs", nil, &runs)
		return len(runs) > 0 && runs[0].ID > prevTop && !runs[0].FinishedAt.IsZero()
	})
}

// TestNotificationsJobWakesOnFeedPush: the built-in "notifications" job is registered and woken at
// once by fanout when AddFeed stores a milestone completion, pushing to the user stream and Web Push.
func TestNotificationsJobWakesOnFeedPush(t *testing.T) {
	w := newWorld(t, nil)
	tm := teamIn(t, w)
	sink := newWebPushSink(t)
	w.e.Notify.HTTP = sink.srv.Client()

	var jobList []orchapi.JobView
	tm.b.must(200, "GET", "/api/admin/jobs", nil, &jobList)
	if !slices.ContainsFunc(jobList, func(j orchapi.JobView) bool { return j.Name == "notifications" && j.Kind == "builtin" }) {
		t.Fatalf("notifications job missing from /api/admin/jobs: %+v", jobList)
	}

	tm.b.must(200, "POST", "/api/me/push-devices", map[string]any{
		"platform": "web", "device_name": "Chrome", "web_push": sink.subscription(),
	}, nil)

	owner := tm.ownerID(t)
	seen := len(tm.notes(t))
	tm.inTx(t, func(tx *core.Tx) error {
		now := time.Now()
		return core.AddFeed(tm.w.ctx, tx, core.NewFeed{
			UserID: owner, ProjectID: &tm.projectID, Kind: core.FeedMilestoneDone,
			Title: "首期闭环", Detail: "全部核心任务已合并", PushAt: &now,
		})
	})

	n := tm.nextNote(t, seen, notify.OpSend)
	if n.Kind != notify.KindMilestoneDone || n.Title != "p · 里程碑完成" ||
		n.URL != "/projects/"+tm.projectID+"/overview" || !strings.Contains(n.Body, "首期闭环") {
		t.Fatalf("milestone notification %+v", n)
	}
	eventually(t, "milestone web push delivered", func() bool {
		return strings.Join(sink.ops(), ",") == "send"
	})
}

// TestNotificationsJobReconcilesGraceAndStatus: without ever calling Notify.Sync manually, running
// the "notifications" job detects waiting items whose 10-minute grace period expired (lead offline,
// failed thread) or whose employee status changed via EmitStatus, syncs at_notification_items,
// emits project waiting signals so the web badge refreshes, pushes once, and withdraws on recovery.
func TestNotificationsJobReconcilesGraceAndStatus(t *testing.T) {
	w := newWorldWith(t, nil, func(e *engine.Engine) {
		e.Notify.CoalesceWindow = 30 * time.Millisecond
		e.Notify.SweepEvery = time.Hour
	})
	tm := teamIn(t, w)
	sink := newWebPushSink(t)
	w.e.Notify.HTTP = sink.srv.Client()
	tm.b.must(200, "POST", "/api/me/push-devices", map[string]any{
		"platform": "web", "device_name": "Chrome", "web_push": sink.subscription(),
	}, nil)

	// Drain the initial RunOnStart scheduled run so manual runs below are isolated.
	eventually(t, "initial notifications run", func() bool {
		var n int
		_ = store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT count(*) FROM at_jobs WHERE name = 'notifications' AND runs >= 1 AND running_since IS NULL`).Scan(&n)
		return n == 1
	})

	// Create a running thread with no active sub-agent run so once its lead is offline past grace,
	// LeadDownAwaitsUser holds (sidebar badge = 1, waiting on user).
	owner := tm.ownerID(t)
	roles, err := w.e.Store.Roles(w.ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	var th core.Thread
	tm.inTx(t, func(tx *core.Tx) (err error) {
		th, err = core.CreateThread(w.ctx, tx, core.NewThread{ProjectID: tm.projectID, UserID: owner, Title: "Grace", Brief: "b", Roles: roles})
		if err != nil {
			return err
		}
		if _, err = core.InstantiateThread(w.ctx, tx, th, nil); err != nil {
			return err
		}
		_, err = core.SetThreadStatus(w.ctx, tx, th.ID, "running", "")
		return err
	})

	var leadEmpID string
	if err := store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT id FROM at_employees WHERE thread_id = $1 AND tier = 'lead'`, th.ID).Scan(&leadEmpID); err != nil {
		t.Fatal(err)
	}

	// 1. Lead goes offline via EmitStatus (does not call NotifyProjectWaiting). Within 10m grace: 0 waiting.
	tm.inTx(t, func(tx *core.Tx) error {
		_, err := tx.EmitStatus(w.ctx, core.StatusRow{
			ProjectID: tm.projectID, ThreadID: &th.ID, EmployeeID: leadEmpID,
			Tier: "lead", Role: "lead", State: "offline", Bubble: "节点断开",
		})
		return err
	})
	runNotificationsJob(t, tm)
	if got := tm.itemStatuses(t); got != "" {
		t.Fatalf("within grace: items=%q, want empty", got)
	}

	// 2. Grace elapsed (lead offline 2 hours): badge is 1; running notifications job pushes lead_down and emits project waiting.
	sigBefore := tm.waitingSignals(t)
	noteBefore := len(tm.notes(t))
	tm.sql(t, `UPDATE at_employee_status SET since = now() - interval '2 hours' WHERE employee_id = $1`, leadEmpID)
	if sidebar, _ := tm.waitingCounts(t); sidebar != 1 {
		t.Fatalf("sidebar badge after 2h offline = %d, want 1", sidebar)
	}
	for range 3 {
		runNotificationsJob(t, tm)
	}

	if got := tm.itemStatuses(t); got == "" {
		t.Fatalf("after 3 sweeps of notifications job: items=%q, want lead_down", got)
	}
	n := tm.nextNote(t, noteBefore, notify.OpSend)
	if n.Kind != core.WaitLeadDown || n.UnreadTotal != 1 {
		t.Fatalf("lead_down send = %+v", n)
	}
	eventually(t, "lead_down web push", func() bool { return strings.Join(sink.ops(), ",") == "send" })
	if tm.waitingSignals(t) <= sigBefore {
		t.Fatalf("expected project waiting signal on grace expiry (signals=%d, before=%d)", tm.waitingSignals(t), sigBefore)
	}
	if got := tm.itemStatuses(t); got != "lead_down=sent" {
		t.Fatalf("after 3 sweeps: items=%q, want lead_down=sent", got)
	}

	// 3. Lead recovers via EmitStatus (state = idle, no NotifyProjectWaiting): badge is 0; notifications job resolves & withdraws.
	sigBefore = tm.waitingSignals(t)
	noteBefore = len(tm.notes(t))
	tm.inTx(t, func(tx *core.Tx) error {
		_, err := tx.EmitStatus(w.ctx, core.StatusRow{
			ProjectID: tm.projectID, ThreadID: &th.ID, EmployeeID: leadEmpID,
			Tier: "lead", Role: "lead", State: "idle",
		})
		return err
	})
	if sidebar, _ := tm.waitingCounts(t); sidebar != 0 {
		t.Fatalf("sidebar badge after recovery = %d, want 0", sidebar)
	}
	runNotificationsJob(t, tm)

	d := tm.nextNote(t, noteBefore, notify.OpDismiss)
	if d.Tag != "conv:"+th.ID || d.UnreadTotal != 0 {
		t.Fatalf("lead_down dismiss = %+v", d)
	}
	eventually(t, "lead_down dismiss web push", func() bool { return strings.Join(sink.ops(), ",") == "send,dismiss" })
	if tm.waitingSignals(t) <= sigBefore {
		t.Fatalf("expected project waiting signal on lead recovery (signals=%d, before=%d)", tm.waitingSignals(t), sigBefore)
	}
	if got := tm.itemStatuses(t); got != "lead_down=resolved" {
		t.Fatalf("after recovery: items=%q, want lead_down=resolved", got)
	}

	// 4. Failed thread crossing 10m grace without any new write to at_threads also syncs and pushes via the job.
	tm.inTx(t, func(tx *core.Tx) error {
		_, err := core.SetThreadStatus(w.ctx, tx, th.ID, "failed", "")
		return err
	})
	sigBefore = tm.waitingSignals(t)
	noteBefore = len(tm.notes(t))
	tm.sql(t, `UPDATE at_threads SET status_since = now() - interval '25 minutes' WHERE id = $1`, th.ID)
	runNotificationsJob(t, tm)

	nf := tm.nextNote(t, noteBefore, notify.OpSend)
	if nf.Kind != core.WaitFailed || nf.UnreadTotal != 1 {
		t.Fatalf("failed send = %+v", nf)
	}
	if tm.waitingSignals(t) <= sigBefore {
		t.Fatalf("expected project waiting signal on failed grace expiry")
	}
}

// TestUpgradeBaselineOnlyCountsLegacyItemsOnce: upgrading an existing deployment with 5 60-day-old
// failed threads (status_since NULL), old reminders, stalled and offline leads, and pre-existing
// cards/acceptances builds a one-time baseline (counted in badge, 0 pushes; already-sent cards not
// re-sent; multi-replica and restarts idempotent) without swallowing items created right after boot.
func TestUpgradeBaselineOnlyCountsLegacyItemsOnce(t *testing.T) {
	w := newWorldWith(t, nil, func(e *engine.Engine) {
		e.Notify.CoalesceWindow = 30 * time.Millisecond
		e.Notify.SweepEvery = time.Hour
	})
	tm := teamIn(t, w)
	sink := newWebPushSink(t)
	w.e.Notify.HTTP = sink.srv.Client()
	tm.b.must(200, "POST", "/api/me/push-devices", map[string]any{
		"platform": "web", "device_name": "Chrome", "web_push": sink.subscription(),
	}, nil)

	owner := tm.ownerID(t)
	roles, err := w.e.Store.Roles(w.ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	newLegacyThread := func(title string) core.Thread {
		var th core.Thread
		tm.inTx(t, func(tx *core.Tx) (err error) {
			th, err = core.CreateThread(w.ctx, tx, core.NewThread{ProjectID: tm.projectID, UserID: owner, Title: title, Brief: "b", Roles: roles})
			if err != nil {
				return err
			}
			_, err = core.InstantiateThread(w.ctx, tx, th, nil)
			return err
		})
		return th
	}

	// Seed pre-upgrade state directly (as an upgraded DB looks before the new version boots):
	// - 5 threads failed 60 days ago with status_since = NULL
	for i := 1; i <= 5; i++ {
		th := newLegacyThread(fmt.Sprintf("旧失败-%d", i))
		tm.sql(t, `UPDATE at_threads SET status = 'failed', status_since = NULL,
			finished_at = now() - interval '60 days', updated_at = now() - interval '60 days' WHERE id = $1`, th.ID)
	}
	// - 1 old due reminder, 1 old stalled thread, 1 old offline lead
	thRem := newLegacyThread("旧提醒")
	tm.sql(t, `UPDATE at_threads SET status = 'running', reminded_at = now() - interval '3 days' WHERE id = $1`, thRem.ID)

	thStall := newLegacyThread("旧停滞")
	tm.sql(t, `UPDATE at_threads SET status = 'running', stall_nudged_at = now() - interval '2 days', stalled_at = now() - interval '2 days' WHERE id = $1`, thStall.ID)
	tm.sql(t, `INSERT INTO at_main_tasks (id, thread_id, pos, title, status) VALUES ('mt_old', $1, 0, '做', 'doing')`, thStall.ID)
	tm.sql(t, `INSERT INTO at_messages (conversation_id, role, author, kind, content, created_at) VALUES ($1, 'leader', 'lead', 'chat', '在吗', now() - interval '2 days')`, thStall.ID)

	thDown := newLegacyThread("旧离线")
	tm.sql(t, `UPDATE at_threads SET status = 'running' WHERE id = $1`, thDown.ID)
	tm.sql(t, `INSERT INTO at_employee_status (employee_id, project_id, thread_id, state, substate, bubble, bubble_kind, since, seq)
		SELECT id, project_id, thread_id, 'offline', '', '离线', 'plain', now() - interval '5 hours', 1
		FROM at_employees WHERE thread_id = $1 AND tier = 'lead'`, thDown.ID)

	// - 1 pre-upgrade question already pushed (status='sent' in at_notification_items) & 1 pre-upgrade manual acceptance already pushed
	thAcc := newLegacyThread("旧待验收")
	tm.sql(t, `UPDATE at_threads SET status = 'review', flows = '[{"id":"wf_m","name":"要验收","delivery":"manual"}]', status_since = NULL, updated_at = now() - interval '4 days' WHERE id = $1`, thAcc.ID)
	tm.sql(t, `INSERT INTO at_questions (conversation_id, id, project_id, thread_id, asker, audience, kind, text, status, created_at)
		VALUES ($1, 'q_old_sent', $2, $1, 'lead-1', 'user', 'question', '旧提问？', 'open', now() - interval '1 day')`, tm.thread.ID, tm.projectID)

	// Reset notification tables to pre-upgrade state: only q_old_sent and review:thAcc were already 'sent', and no baseline setting exists.
	tm.sql(t, `DELETE FROM at_notification_items`)
	tm.sql(t, `INSERT INTO at_notification_items (id, user_id, project_id, conversation_id, thread_id, thread_no, collapse_key, kind, source_id, summary, url, status, notified_at, created_at)
		VALUES
		('ntf_old_q', $1, $2, $3, $3, 1, 'conv:' || $3, 'question', 'q:' || $3 || ':q_old_sent', '旧提问？', '', 'sent', now() - interval '1 day', now() - interval '1 day'),
		('ntf_old_r', $1, $2, $4, $4, $5, 'conv:' || $4, 'acceptance', 'review:' || $4, '旧验收', '', 'sent', now() - interval '4 days', now() - interval '4 days')`,
		owner, tm.projectID, tm.thread.ID, thAcc.ID, thAcc.No)
	tm.sql(t, `DELETE FROM at_settings WHERE key = 'notify_waiting_baseline'`)

	// Boot two upgraded engine replicas against this pre-existing DB!
	bootReplica := func(start bool) *engine.Engine {
		rctx, rcancel := context.WithCancel(w.ctx)
		t.Cleanup(rcancel)
		box := auth.NewSecretBox(secret)
		ghClient := github.NewClient()
		kv := testKV(t)
		re, err := engine.New(engine.Deps{
			Store: w.e.Store, KV: kv, GitHub: ghClient,
			Tokens: github.NewTokens(ghClient, github.NewApps(w.e.Store, box), kv, box),
			Box:    box, Log: slog.New(slog.NewTextHandler(warnings(t), &slog.HandlerOptions{Level: slog.LevelWarn})),
			Gateway: nodegw.Config{Validate: true, PingInterval: time.Hour},
			Vault:   testVault(t), Blobs: blobtest.New(t), JobsPoll: 20 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		re.Notify.CoalesceWindow = 30 * time.Millisecond
		re.Notify.SweepEvery = time.Hour
		re.Notify.HTTP = sink.srv.Client()
		if start {
			re.Start(rctx)
		}
		return re
	}
	r1 := bootReplica(true)
	r2 := bootReplica(true)

	// Right AFTER the upgraded replicas booted, a brand-new question arrives on a separate thread
	// (firing NotifyProjectWaiting on r1): the baseline must NOT swallow this post-boot question as old,
	// nor push any of the pre-upgrade 60-day-old failed/reminded/stalled/offline threads!
	thFresh := newLegacyThread("上线后新任务")
	notesBefore := len(tm.notes(t))
	if err := r1.Core.InTx(w.ctx, func(tx *core.Tx) error {
		q, err := core.InsertQuestion(w.ctx, tx, core.NewQuestion{
			ConversationID: thFresh.ID, ProjectID: tm.projectID, ThreadID: &thFresh.ID,
			Asker: "lead-1", Audience: "user", Kind: "question", Text: "上线后的新问题？",
		})
		if err != nil {
			return err
		}
		return tx.EmitQuestion(w.ctx, q)
	}); err != nil {
		t.Fatal(err)
	}
	// Both replicas run Sweep concurrently (simulating multi-replica startup), then a 3rd replica restarts.
	var wg sync.WaitGroup
	for _, rep := range []*engine.Engine{r1, r2} {
		wg.Add(1)
		go func(e *engine.Engine) {
			defer wg.Done()
			if _, err := e.Notify.Sweep(w.ctx); err != nil {
				t.Errorf("replica sweep: %v", err)
			}
		}(rep)
	}
	wg.Wait()

	r3 := bootReplica(false)
	if _, err := r3.Notify.Sweep(w.ctx); err != nil {
		t.Fatal(err)
	}

	// Wait for the one post-boot question's coalesce push to land, then assert ZERO legacy items pushed!
	freshSend := tm.nextNote(t, notesBefore, notify.OpSend)
	time.Sleep(120 * time.Millisecond)

	var sends []notify.Notification
	for _, n := range tm.notes(t)[notesBefore:] {
		if n.Op == notify.OpSend {
			sends = append(sends, n)
		}
	}
	if len(sends) != 1 || freshSend.Tag != "conv:"+thFresh.ID || !strings.Contains(freshSend.Body, "上线后的新问题") {
		t.Fatalf("expected ONLY the 1 post-boot question to push, got %d sends: %+v", len(sends), sends)
	}

	// Badge / UnreadTotal still counts all 10 legacy items + 1 post-boot item = 11!
	unread, err := r3.Notify.UnreadTotal(w.ctx, owner)
	if err != nil || unread != 11 {
		t.Fatalf("UnreadTotal = %d (err=%v), want 11", unread, err)
	}

	// Answering the pre-upgrade already-sent question still withdraws its notification (OpDismiss).
	afterSend := len(tm.notes(t))
	tm.b.must(200, "POST", "/api/conversations/"+tm.thread.ID+"/questions/q_old_sent/answer", map[string]string{"answer": "好"}, nil)
	dismiss := tm.nextNote(t, afterSend, notify.OpDismiss)
	if dismiss.Tag != "conv:"+tm.thread.ID {
		t.Fatalf("answering pre-upgrade sent question did not dismiss: %+v", dismiss)
	}
}
