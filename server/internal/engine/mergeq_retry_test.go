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

// TestMergeExceedsMaxAttemptsNotifiesLeadAndManualRetry: transient failures and expired leases
// stop at MaxMergeAttempts, cancel the entry, move the task back to blocked, tell the lead which
// step got stuck and how to retry, and a manual enqueue_merge(task_id) succeeds once recovered.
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
		e.Delivery.PollInterval = 80 * time.Millisecond
		e.Delivery.MergeLease = time.Minute
		e.Delivery.MaxMergeAttempts = 3
		e.Delivery.Now = func() time.Time { return time.Unix(0, nowMu.Load()).UTC() }
	})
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
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Retry", "brief": "测试重试上限与手动重试"}, &thread)
	lead, _ := expectOpen(t, w, n, "lead-1")
	answerPrepares(t, w, n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "实现", "status": "doing"}}})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "写功能", "main": "实现"})
	dev, devOpen := expectOpen(t, w, n, "dev-1")
	answerPrepares(t, w, n)
	dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev.session), MsgID: devOpen.FirstMessage.MsgID})
	completeWithPush(t, w, gh, n, dev, "t1", "sha-dev-1")
	lead.expectSend("[Task t1 · dev-1 · done]")

	// 1) Transient 503 on trial merge: retries 3 times, then cancels, moves t1 to blocked and alerts lead.
	failMerges.Store(true)
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t1"})
	events.wait(t, "merge", `"status":"cancelled"`)
	note := lead.expectSend("超时")
	if !strings.Contains(note.Text, "重试 3 次仍未成功") || !strings.Contains(note.Text, "卡在：试合并失败") ||
		!strings.Contains(note.Text, "enqueue_merge(task_id=t1)") {
		t.Fatalf("unexpected lead alert: %q", note.Text)
	}
	eventually(t, "t1 back to blocked", func() bool { return taskStatus(t, w, thread.ID, "t1") == "blocked" })

	// Manual retry via enqueue_merge(task_id) once GitHub recovers.
	failMerges.Store(false)
	res := lead.mustCall("enqueue_merge", map[string]any{"task_id": "t1"})
	if !strings.Contains(text(res), "merge queue") {
		t.Fatalf("manual retry enqueue_merge: %q", text(res))
	}
	events.wait(t, "task", `"id":"t1"`, `"status":"done"`)
	lead.expectSend("[Merge · t1 · dev-1 · merged]")

	// 2) Lease expiry after exhausting MaxMergeAttempts in "merging" also alerts lead with stuck step,
	//    and manual retry succeeds.
	if err := w.e.Jobs.SetPaused(w.ctx, "merge-queue", true); err != nil {
		t.Fatal(err)
	}
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "补测试", "main": "实现"})
	dev.expectSend("[Task t2")
	completeWithPush(t, w, gh, n, dev, "t2", "sha-dev-2")
	lead.expectSend("[Task t2 · dev-1 · done]")
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t2"})
	q2, err := core.MergeQueue(w.ctx, w.e.Core.Pool, thread.ID, true)
	if err != nil || len(q2) != 1 {
		t.Fatalf("q2: %+v %v", q2, err)
	}
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `UPDATE at_merge_queue SET status = 'merging', attempts = 3, updated_at = $2 WHERE id = $1`,
		q2[0].ID, base); err != nil {
		t.Fatal(err)
	}
	nowMu.Store(base.Add(5 * time.Minute).UnixNano())
	if err := w.e.Jobs.SetPaused(w.ctx, "merge-queue", false); err != nil {
		t.Fatal(err)
	}
	events.wait(t, "merge", `"id":"`+q2[0].ID+`"`, `"status":"cancelled"`)
	note2 := lead.expectSend("超时")
	if !strings.Contains(note2.Text, "合并租约已过期") || !strings.Contains(note2.Text, "enqueue_merge(task_id=t2)") {
		t.Fatalf("unexpected lease-expiry alert: %q", note2.Text)
	}
	eventually(t, "t2 back to blocked", func() bool { return taskStatus(t, w, thread.ID, "t2") == "blocked" })

	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t2"})
	events.wait(t, "task", `"id":"t2"`, `"status":"done"`)
	lead.expectSend("[Merge · t2 · dev-1 · merged]")
}

// TestEnqueueBlockedTaskMergesPushedMemberBranch reproduces #85: a member pushed commits to its
// member branch directly without calling complete_task (so task.Pushed is empty) and became
// blocked; enqueue_merge(task_id) must create the thread branch and merge those commits instead of
// generating an empty "merged" shell record.
func TestEnqueueBlockedTaskMergesPushedMemberBranch(t *testing.T) {
	gh, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	b := w.signUp("mq-85@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "web", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	n := w.connect(node.Token, nodetest.Options{})
	events := b.stream("/api/projects/"+project.ID+"/events?topics=merge,task,thread", "")

	var thread core.ThreadView
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Integrate", "brief": "集成 PR"}, &thread)
	lead, _ := expectOpen(t, w, n, "lead-1")
	answerPrepares(t, w, n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "集成", "status": "done"}}})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "合并 PR", "main": "集成"})
	dev, devOpen := expectOpen(t, w, n, "dev-1")
	answerPrepares(t, w, n)
	dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(dev.session), MsgID: devOpen.FirstMessage.MsgID})

	// Member pushed commits directly via git push and task became blocked without complete_task.
	gh.setRef("thread/1/dev-1", "sha-direct-85")
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `UPDATE at_tasks SET status = 'blocked' WHERE thread_id = $1 AND id = 't1'`, thread.ID); err != nil {
		t.Fatal(err)
	}

	res := lead.mustCall("enqueue_merge", map[string]any{"task_id": "t1"})
	if !strings.Contains(text(res), "merge queue") {
		t.Fatalf("expected real merge queue entry, got %q", text(res))
	}
	events.wait(t, "merge", `"repo":"o/r"`, `"status":"merged"`)
	events.wait(t, "task", `"id":"t1"`, `"status":"done"`)
	lead.expectSend("[Merge · t1 · dev-1 · merged]")
	if head, ok := gh.ref("thread/1-integrate"); !ok || !strings.HasPrefix(head, "sha-merge-") {
		t.Fatalf("thread branch not created and merged: %q %v", head, ok)
	}
	pr := lead.call("open_pr", map[string]any{"title": "集成 PR", "body": "完成"})
	if !pr.Ok {
		t.Fatalf("open_pr failed: %+v", pr)
	}
}

// TestStaleGitPushTimesOut: a git.push command that never receives git.result from the node fails
// once PushTimeout elapses, releasing the waiting complete_task call instead of hanging forever.
func TestStaleGitPushTimesOut(t *testing.T) {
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
	if _, err := n.Wait(ctx, protocol.TypeGitPush, nil); err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()

	// Node never sends git.result; advance clock past PushTimeout and run Tick.
	nowMu.Store(base.Add(10 * time.Minute).UnixNano())
	w.e.Delivery.Tick(w.ctx)
	res := dev.result("tc_hang")
	if res.Ok || !strings.Contains(text(res), "timed out") {
		t.Fatalf("expected timed-out complete_task failure, got %+v (%q)", res, text(res))
	}
}
