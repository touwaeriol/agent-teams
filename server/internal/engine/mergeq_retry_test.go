package engine_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestMergeInterruptedRedrivenByScan: an entry left in "merging" after an interrupted run is not
// touched while its lease is fresh, then re-driven by the periodic merge-queue scan once the lease
// expires (without any enqueue kick) until the merge finishes.
func TestMergeInterruptedRedrivenByScan(t *testing.T) {
	gh, ghSrv := newFakeGitHub(t)
	nowMu := atomic.Int64{}
	base := time.Now().UTC()
	nowMu.Store(base.UnixNano())
	w := newWorldWith(t, ghSrv, func(e *engine.Engine) {
		e.Delivery.PollInterval = 80 * time.Millisecond
		e.Delivery.MergeLease = 2 * time.Minute
		e.Delivery.MaxMergeAttempts = 3
		e.Delivery.Now = func() time.Time { return time.Unix(0, nowMu.Load()).UTC() }
	})
	b := w.signUp("mq-scan@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "web", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	n := w.connect(node.Token, nodetest.Options{})
	events := b.stream("/api/projects/"+project.ID+"/events?topics=merge,task", "")

	var thread core.ThreadView
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Scan", "brief": "测试中断重驱"}, &thread)
	lead, _ := expectOpen(t, w, n, "lead-1")
	answerPrepares(t, w, n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "实现", "status": "doing"}}})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "写代码", "main": "实现"})
	dev, devOpen := expectOpen(t, w, n, "dev-1")
	answerPrepares(t, w, n)
	dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev.session), MsgID: devOpen.FirstMessage.MsgID})
	completeWithPush(t, w, gh, n, dev, "t1", "sha-dev-1")
	lead.expectSend("[Task t1 · dev-1 · done]")

	// Pause the background merge job while simulating an interrupted "merging" lease.
	if err := w.e.Jobs.SetPaused(w.ctx, "merge-queue", true); err != nil {
		t.Fatal(err)
	}
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t1"})
	queue, err := core.MergeQueue(w.ctx, w.e.Core.Pool, thread.ID, true)
	if err != nil || len(queue) != 1 {
		t.Fatalf("queue: %+v %v", queue, err)
	}
	entryID := queue[0].ID
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `UPDATE at_merge_queue SET status = 'merging', attempts = 1, updated_at = $2 WHERE id = $1`,
		entryID, base); err != nil {
		t.Fatal(err)
	}

	// While the lease is still fresh (30 s < 2 min), a scan leaves the in-progress entry alone.
	nowMu.Store(base.Add(30 * time.Second).UnixNano())
	w.e.Delivery.Tick(w.ctx)
	got, err := core.MergeByID(w.ctx, w.e.Core.Pool, entryID)
	if err != nil || got.Status != "merging" || got.Attempts != 1 {
		t.Fatalf("fresh lease was preempted: %+v %v", got, err)
	}

	// Past the lease (3 min > 2 min), unpausing the periodic scan (no Kick) re-drives the entry to completion.
	nowMu.Store(base.Add(3 * time.Minute).UnixNano())
	if err := w.e.Jobs.SetPaused(w.ctx, "merge-queue", false); err != nil {
		t.Fatal(err)
	}
	events.wait(t, "merge", `"id":"`+entryID+`"`, `"status":"merged"`)
	events.wait(t, "task", `"id":"t1"`, `"status":"done"`)
	lead.expectSend("[Merge · t1 · dev-1 · merged]")
	got, err = core.MergeByID(w.ctx, w.e.Core.Pool, entryID)
	if err != nil || got.Attempts != 2 {
		t.Fatalf("expected attempts=2 after recovery, got %+v %v", got, err)
	}
}

// TestMergeExceedsMaxAttemptsNotifiesLeadAndManualRetry: transient failures back off by attempts
// (not re-claimed before 1× / 2× RetryBackoff), stop at MaxMergeAttempts, clean up orphan trial
// branches, tell the lead which step got stuck and how to retry, and manual enqueue_merge succeeds.
func TestMergeExceedsMaxAttemptsNotifiesLeadAndManualRetry(t *testing.T) {
	gh, rawSrv := newFakeGitHub(t)
	var failMerges atomic.Bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMerges.Load() && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/merges") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"message":"Service Unavailable"}`))
			return
		}
		rawSrv.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)

	nowMu := atomic.Int64{}
	base := time.Now().UTC()
	nowMu.Store(base.UnixNano())
	w := newWorldWith(t, proxy, func(e *engine.Engine) {
		e.Delivery.PollInterval = time.Hour // stepped deterministically via Tick + clock
		e.Delivery.MergeLease = 2 * time.Minute
		e.Delivery.RetryBackoff = 2 * time.Minute
		e.Delivery.MaxMergeAttempts = 3
		e.Delivery.Now = func() time.Time { return time.Unix(0, nowMu.Load()).UTC() }
	})
	if err := w.e.Jobs.SetPaused(w.ctx, "merge-queue", true); err != nil {
		t.Fatal(err)
	}
	b := w.signUp("mq-exhaust@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "web", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	n := w.connect(node.Token, nodetest.Options{})
	events := b.stream("/api/projects/"+project.ID+"/events?topics=merge,task", "")

	var thread core.ThreadView
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Retry", "brief": "测试退避重试上限与手动重试"}, &thread)
	lead, _ := expectOpen(t, w, n, "lead-1")
	answerPrepares(t, w, n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "实现", "status": "doing"}}})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "写功能", "main": "实现"})
	dev, devOpen := expectOpen(t, w, n, "dev-1")
	answerPrepares(t, w, n)
	dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev.session), MsgID: devOpen.FirstMessage.MsgID})
	completeWithPush(t, w, gh, n, dev, "t1", "sha-dev-1")
	lead.expectSend("[Task t1 · dev-1 · done]")

	// 1) Transient 503 with increasing backoff (2m after attempt 1, 4m after attempt 2 = 6m total).
	failMerges.Store(true)
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t1"})
	q1, _ := core.MergeQueue(w.ctx, w.e.Core.Pool, thread.ID, true)
	e1ID := q1[0].ID

	// Attempt 1 at t=0 fails with 503 → back to queued with attempts=1.
	w.e.Delivery.Tick(w.ctx)
	if got, _ := core.MergeByID(w.ctx, w.e.Core.Pool, e1ID); got.Status != "queued" || got.Attempts != 1 || got.Error == "" {
		t.Fatalf("after attempt 1: %+v", got)
	}
	// At t=1m (< 1×2m backoff), Tick must NOT re-claim the entry.
	nowMu.Store(base.Add(time.Minute).UnixNano())
	w.e.Delivery.Tick(w.ctx)
	if got, _ := core.MergeByID(w.ctx, w.e.Core.Pool, e1ID); got.Status != "queued" || got.Attempts != 1 {
		t.Fatalf("claimed inside 1st backoff window: %+v", got)
	}

	// At t=2m (>= 1×2m backoff), Attempt 2 runs and fails → attempts=2.
	nowMu.Store(base.Add(2 * time.Minute).UnixNano())
	w.e.Delivery.Tick(w.ctx)
	if got, _ := core.MergeByID(w.ctx, w.e.Core.Pool, e1ID); got.Status != "queued" || got.Attempts != 2 {
		t.Fatalf("after attempt 2: %+v", got)
	}
	// At t=5m (3m since attempt 2 < 2×2m backoff), Tick must NOT re-claim the entry.
	nowMu.Store(base.Add(5 * time.Minute).UnixNano())
	w.e.Delivery.Tick(w.ctx)
	if got, _ := core.MergeByID(w.ctx, w.e.Core.Pool, e1ID); got.Status != "queued" || got.Attempts != 2 {
		t.Fatalf("claimed inside 2nd backoff window: %+v", got)
	}

	// At t=6m (>= 2×2m since attempt 2), Attempt 3 hits MaxMergeAttempts → cancelled + lead alerted.
	nowMu.Store(base.Add(6 * time.Minute).UnixNano())
	w.e.Delivery.Tick(w.ctx)
	events.wait(t, "merge", `"id":"`+e1ID+`"`, `"status":"cancelled"`)
	note := lead.expectSend("超时")
	if !strings.Contains(note.Text, "重试 3 次仍未成功") || !strings.Contains(note.Text, "卡在：试合并失败") ||
		!strings.Contains(note.Text, "enqueue_merge(task_id=t1)") {
		t.Fatalf("unexpected lead alert: %q", note.Text)
	}
	if taskStatus(t, w, thread.ID, "t1") != "blocked" {
		t.Fatalf("t1 status = %s, want blocked", taskStatus(t, w, thread.ID, "t1"))
	}

	// Manual retry via enqueue_merge(task_id) once GitHub recovers.
	failMerges.Store(false)
	res := lead.mustCall("enqueue_merge", map[string]any{"task_id": "t1"})
	if !strings.Contains(text(res), "merge queue") {
		t.Fatalf("manual retry enqueue_merge: %q", text(res))
	}
	w.e.Delivery.Tick(w.ctx) // queued → ci_running
	w.e.Delivery.Tick(w.ctx) // ci_running → merged
	events.wait(t, "task", `"id":"t1"`, `"status":"done"`)
	lead.expectSend("[Merge · t1 · dev-1 · merged]")

	// 2) Lease expiry at MaxMergeAttempts cleans up orphan mq/<no>/<id> even when trial_branch="",
	//    alerts lead with stuck step, and manual retry succeeds.
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "补测试", "main": "实现"})
	dev.expectSend("[Task t2")
	completeWithPush(t, w, gh, n, dev, "t2", "sha-dev-2")
	lead.expectSend("[Task t2 · dev-1 · done]")
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t2"})
	q2, _ := core.MergeQueue(w.ctx, w.e.Core.Pool, thread.ID, true)
	orphanTrial := "mq/1/" + q2[0].ID
	gh.setRef(orphanTrial, "sha-orphan")
	tStart := base.Add(10 * time.Minute)
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `UPDATE at_merge_queue SET status = 'merging', attempts = 3, trial_branch = '', updated_at = $2 WHERE id = $1`,
		q2[0].ID, tStart); err != nil {
		t.Fatal(err)
	}
	nowMu.Store(tStart.Add(3 * time.Minute).UnixNano())
	w.e.Delivery.Tick(w.ctx)
	events.wait(t, "merge", `"id":"`+q2[0].ID+`"`, `"status":"cancelled"`)
	if _, exists := gh.ref(orphanTrial); exists {
		t.Fatalf("orphan trial branch %s was not deleted on exhaustion", orphanTrial)
	}
	note2 := lead.expectSend("超时")
	if !strings.Contains(note2.Text, "合并租约已过期") || !strings.Contains(note2.Text, "enqueue_merge(task_id=t2)") {
		t.Fatalf("unexpected lease-expiry alert: %q", note2.Text)
	}

	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t2"})
	w.e.Delivery.Tick(w.ctx)
	w.e.Delivery.Tick(w.ctx)
	events.wait(t, "task", `"id":"t2"`, `"status":"done"`)
	lead.expectSend("[Merge · t2 · dev-1 · merged]")
}

// TestEnqueueBlockedTaskAndNoCommitReasons covers:
//  1. open_pr distinguishes running/in-review tasks, submitted-but-unenqueued tasks, and done tasks with no commits;
//  2. mergedUnchanged says "本次没有新提交", adding "未生成讨论串分支" only while no thread branch exists;
//  3. enqueue_merge on a blocked task whose member pushed directly merges those commits (#85), while
//     a member branch sitting behind an advanced thread branch (ahead==0) is skipped as unchanged.
func TestEnqueueBlockedTaskAndNoCommitReasons(t *testing.T) {
	gh, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	b := w.signUp("mq-85@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "web", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	b.must(200, "PATCH", "/api/projects/"+project.ID, map[string]any{"delivery": map[string]any{"gates": map[string]any{"review": false}}}, nil)
	n := w.connect(node.Token, nodetest.Options{})
	events := b.stream("/api/projects/"+project.ID+"/events?topics=merge,task,thread", "")

	var thread core.ThreadView
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Integrate", "brief": "集成 PR"}, &thread)
	lead, _ := expectOpen(t, w, n, "lead-1")
	answerPrepares(t, w, n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "集成", "status": "done"}}})

	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "只读核查", "main": "集成"})
	dev, devOpen := expectOpen(t, w, n, "dev-1")
	answerPrepares(t, w, n)
	dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev.session), MsgID: devOpen.FirstMessage.MsgID})

	// While t1 is still running: open_pr reports "还在进行或审查中".
	prRunning := lead.call("open_pr", map[string]any{"title": "集成 PR", "body": "完成"})
	if prRunning.Ok || !strings.Contains(text(prRunning), "t1") || !strings.Contains(text(prRunning), "还在进行或审查中") {
		t.Fatalf("expected in-flight task reason, got %+v (%q)", prRunning, text(prRunning))
	}

	// Blocked t1 without push records: open_pr reports "可直接 enqueue_merge 或重派", and mergedUnchanged
	// (no thread branch exists yet) includes "本次没有新提交" and "未生成讨论串分支".
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `UPDATE at_tasks SET status = 'blocked' WHERE thread_id = $1 AND id = 't1'`, thread.ID); err != nil {
		t.Fatal(err)
	}
	prBlocked := lead.call("open_pr", map[string]any{"title": "集成 PR", "body": "完成"})
	if prBlocked.Ok || !strings.Contains(text(prBlocked), "t1") || !strings.Contains(text(prBlocked), "可直接 enqueue_merge 或重派") {
		t.Fatalf("expected blocked-without-push reason, got %+v (%q)", prBlocked, text(prBlocked))
	}
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t1"})
	events.wait(t, "task", `"id":"t1"`, `"status":"done"`)
	note1 := lead.expectSend("[Merge · t1 · dev-1 · merged]")
	if !strings.Contains(note1.Text, "任务 t1 本次没有新提交") || !strings.Contains(note1.Text, "未生成讨论串分支") {
		t.Fatalf("expected no-branch unchanged notice, got %q", note1.Text)
	}

	// All done tasks have no commits: open_pr clearly explains that and suggests finish(summary).
	prNoCommits := lead.call("open_pr", map[string]any{"title": "集成 PR", "body": "完成"})
	if prNoCommits.Ok || !strings.Contains(text(prNoCommits), "都没有代码提交") || !strings.Contains(text(prNoCommits), "finish(summary)") {
		t.Fatalf("expected done-without-commits reason, got %+v (%q)", prNoCommits, text(prNoCommits))
	}

	// t2 completes with commits (review gate off → awaits enqueue_merge): open_pr reports "已提交但还没有调用 enqueue_merge".
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "合并 PR", "main": "集成"})
	dev.expectSend("[Task t2")
	completeWithPush(t, w, gh, n, dev, "t2", "sha-direct-85")
	lead.expectSend("[Task t2 · dev-1 · done]")
	prReady := lead.call("open_pr", map[string]any{"title": "集成 PR", "body": "完成"})
	if prReady.Ok || !strings.Contains(text(prReady), "t2") || !strings.Contains(text(prReady), "已提交但还没有调用 enqueue_merge") {
		t.Fatalf("expected ready-to-merge reason, got %+v (%q)", prReady, text(prReady))
	}

	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t2"})
	events.wait(t, "merge", `"repo":"o/r"`, `"status":"merged"`)
	events.wait(t, "task", `"id":"t2"`, `"status":"done"`)
	lead.expectSend("[Merge · t2 · dev-1 · merged]")

	// t3's member branch sits at sha-main (behind thread branch sha-merge-1, ahead==0) while thread branch
	// already exists: notice says "任务 t3 本次没有新提交" and does NOT say "未生成讨论串分支".
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "复核", "main": "集成"})
	dev.expectSend("[Task t3")
	gh.setRef("thread/1/dev-1", "sha-main")
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `UPDATE at_tasks SET status = 'blocked' WHERE thread_id = $1 AND id = 't3'`, thread.ID); err != nil {
		t.Fatal(err)
	}
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t3"})
	events.wait(t, "task", `"id":"t3"`, `"status":"done"`)
	note3 := lead.expectSend("[Merge · t3 · dev-1 · merged]")
	if !strings.Contains(note3.Text, "任务 t3 本次没有新提交") || strings.Contains(note3.Text, "未生成讨论串分支") {
		t.Fatalf("expected existing-branch unchanged notice, got %q", note3.Text)
	}

	pr := lead.call("open_pr", map[string]any{"title": "集成 PR", "body": "完成"})
	if !pr.Ok {
		t.Fatalf("open_pr failed: %+v", pr)
	}
}

// TestMultiRepoLastRepoUnchangedNotifiesLead: in a multi-repository task where the first repository
// merged commits and the last repository processed had no new commits (mergedUnchanged finishes the
// task as done), the lead still gets the completion notice for that last repository.
func TestMultiRepoLastRepoUnchangedNotifiesLead(t *testing.T) {
	gh, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	b := w.signUp("mq-multi-last@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "multi", "repos": []map[string]any{
		{"repo": "o/r", "git_connection_id": conn.ID},
		{"repo": "o/web", "git_connection_id": conn.ID},
	}}, &project)
	b.must(200, "PATCH", "/api/projects/"+project.ID, map[string]any{"delivery": map[string]any{
		"gates": map[string]any{"merge_queue": false},
	}}, nil)
	n := w.connect(node.Token, nodetest.Options{})
	events := b.stream("/api/projects/"+project.ID+"/events?topics=merge,task", "")

	var thread core.ThreadView
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Multi", "brief": "多仓"}, &thread)
	lead, _ := expectOpen(t, w, n, "lead-1")
	answerPrepares(t, w, n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "实现", "status": "doing"}}})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "只改第一个仓库", "main": "实现"})
	dev, devOpen := expectOpen(t, w, n, "dev-1")
	answerPrepares(t, w, n)
	dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev.session), MsgID: devOpen.FirstMessage.MsgID})

	// Member pushed commits only to o/r (processed 1st); o/web (processed 2nd) has no commits.
	gh.setRefIn("o/r", "thread/1/dev-1", "sha-r-1")
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `UPDATE at_tasks SET status = 'blocked' WHERE thread_id = $1 AND id = 't1'`, thread.ID); err != nil {
		t.Fatal(err)
	}
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t1"})
	events.wait(t, "task", `"id":"t1"`, `"status":"done"`)
	lead.expectSend("已合并进 o/r")
	lastNote := lead.expectSend("仓库 o/web")
	if !strings.Contains(lastNote.Text, "任务 t1 本次没有新提交") || strings.Contains(lastNote.Text, "未生成讨论串分支") {
		t.Fatalf("expected completion notice for last unchanged repo, got %q", lastNote.Text)
	}
}

// TestStaleGitPushTimesOutAndLateResultIgnored: a git.push that never receives git.result fails
// once PushTimeout elapses, releasing complete_task; a late git.result arriving afterwards is
// processed to command status "done" yet does not complete the task.
func TestStaleGitPushTimesOutAndLateResultIgnored(t *testing.T) {
	_, ghSrv := newFakeGitHub(t)
	nowMu := atomic.Int64{}
	base := time.Now().UTC()
	nowMu.Store(base.UnixNano())
	w := newWorldWith(t, ghSrv, func(e *engine.Engine) {
		e.Delivery.PushTimeout = 5 * time.Minute
		e.Delivery.Now = func() time.Time { return time.Unix(0, nowMu.Load()).UTC() }
	})
	b := w.signUp("mq-push-timeout@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "web", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	n := w.connect(node.Token, nodetest.Options{})

	var thread core.ThreadView
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Push", "brief": "测试推送超时"}, &thread)
	lead, _ := expectOpen(t, w, n, "lead-1")
	answerPrepares(t, w, n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "实现", "status": "doing"}}})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "写代码", "main": "实现"})
	dev, devOpen := expectOpen(t, w, n, "dev-1")
	answerPrepares(t, w, n)
	dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev.session), MsgID: devOpen.FirstMessage.MsgID})

	gen := protocol.OpenGen(dev.gen)
	dev.send(protocol.TypeToolCall, protocol.ToolCall{CallID: "tc_hang", SessionID: protocol.SessionID(dev.session), OpenGen: &gen,
		Tool: "complete_task", Args: []byte(`{"task_id":"t1","summary":"完成"}`)})
	ctx, cancel := w.waitCtx()
	f, err := n.Wait(ctx, protocol.TypeGitPush, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	var pushed protocol.GitPush
	_ = f.Decode(&pushed)
	cancel()

	// Node never sends git.result; advance clock past PushTimeout and run Tick.
	nowMu.Store(base.Add(10 * time.Minute).UnixNano())
	w.e.Delivery.Tick(w.ctx)
	res := dev.result("tc_hang")
	if res.Ok || !strings.Contains(text(res), "timed out") {
		t.Fatalf("expected timed-out complete_task failure, got %+v (%q)", res, text(res))
	}

	// Late git.result{ok:true} arriving after tc_hang already failed: wait until FinishCommand
	// commits status='done' on the command row, then verify t1 was NOT completed.
	lateSHA := "sha-late"
	ctx2, cancel2 := w.waitCtx()
	if _, err := n.Send(ctx2, protocol.TypeGitResult, protocol.GitResult{JobID: pushed.JobID, Ok: true, HeadSHA: &lateSHA}); err != nil {
		cancel2()
		t.Fatal(err)
	}
	cancel2()
	eventually(t, "late git.push command marked done", func() bool {
		var st string
		_ = store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT status FROM at_node_commands WHERE type = $1 AND body->>'job_id' = $2`,
			protocol.TypeGitPush, string(pushed.JobID)).Scan(&st)
		return st == "done"
	})
	if st := taskStatus(t, w, thread.ID, "t1"); st == "review" || st == "done" {
		t.Fatalf("late git.result completed t1 (%s) after tool call had failed", st)
	}
}
