package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/agentrun"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// fakeRunSessions stands in for the session layer of runs (block 1): it stores a session row per open
// and records what the engine asked for.
type fakeRunSessions struct {
	mu        sync.Mutex
	nodeID    string
	noNode    bool             // no node opens a session
	sendNone  bool             // no node reopens a lost session (DeliverToRun)
	openErr   map[string]error // handle → OpenRunSession error
	avoided   []string         // handle: AvoidNode of each DeliverToRun that had one
	briefs    []string         // first message of each open
	opened    []string         // handles
	delivered []string         // handle: text
	kinds     []string         // session.send kind of each delivered
	closed    []string         // handle: reason
}

func (f *fakeRunSessions) OpenRunSession(ctx context.Context, tx *core.Tx, run core.AgentRun, first orchestrator.Delivery) (core.AgentSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.noNode {
		return core.AgentSession{}, &orchestrator.NoNodeError{Reason: "没有支持子代理的节点"}
	}
	if err := f.openErr[run.Handle]; err != nil {
		return core.AgentSession{}, err
	}
	f.opened, f.briefs = append(f.opened, run.Handle), append(f.briefs, first.Text)
	return core.InsertSession(ctx, tx, core.NewSession{RunID: &run.ID, ThreadID: &run.ThreadID, NodeID: f.nodeID, Runtime: "claude", Cwd: "/w"})
}

func (f *fakeRunSessions) DeliverToRun(_ context.Context, _ *core.Tx, run core.AgentRun, d orchestrator.Delivery) (core.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if run.AvoidNode != "" {
		f.avoided = append(f.avoided, run.Handle+": "+run.AvoidNode)
	}
	if f.sendNone {
		return core.Message{}, &orchestrator.NoNodeError{Reason: "没有可用的节点：n1：离线"}
	}
	f.delivered, f.kinds = append(f.delivered, run.Handle+": "+d.Text), append(f.kinds, d.Kind)
	return core.Message{}, nil
}

func (f *fakeRunSessions) CloseRunSession(ctx context.Context, tx *core.Tx, run core.AgentRun, reason string) error {
	f.mu.Lock()
	f.closed = append(f.closed, run.Handle+": "+reason)
	f.mu.Unlock()
	s, err := core.LiveSession(ctx, tx, run.ID)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return core.CloseSession(ctx, tx, s.ID, reason)
}

func (f *fakeRunSessions) ArchiveRun(context.Context, *core.Tx, core.AgentRun) error { return nil }

func (f *fakeRunSessions) FlushRun(context.Context, *core.Tx, core.AgentRun) (bool, error) {
	return false, nil
}

func (f *fakeRunSessions) setNoNode(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.noNode = v
}

func (f *fakeRunSessions) setSendNone(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sendNone = v
}

func (f *fakeRunSessions) list(which *[]string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(*which)
}

// lifeTeam is a thread whose lead runs on the fake node, with perThread as the thread's run cap
// and fake run sessions.
type lifeTeam struct {
	*team
	runs   *fakeRunSessions
	nodeID string
}

func startLifeTeam(t *testing.T, perThread int, tune func(*engine.Engine)) *lifeTeam {
	t.Helper()
	runs := &fakeRunSessions{}
	w := newWorldWith(t, nil, func(e *engine.Engine) {
		e.Runs.UseSessions(runs)
		e.Runs.Batch = 300 * time.Millisecond
		if tune != nil {
			tune(e)
		}
	})
	tm := &team{w: w, b: w.signUp("runs@example.com")}
	var node nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	tm.token, runs.nodeID = node.Token, node.Node.ID
	tm.b.must(200, "GET", "/api/roles", nil, nil)
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	tm.projectID = project.ID
	if perThread > 0 {
		tm.b.must(200, "PATCH", "/api/projects/"+project.ID, map[string]any{"agent_runs_per_thread": perThread}, nil)
	}
	tm.n = w.connect(node.Token, nodetest.Options{})
	tm.b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Work", "brief": "do it"}, &tm.thread)
	tm.lead, _ = expectOpen(t, w, tm.n, "lead-1")
	return &lifeTeam{team: tm, runs: runs, nodeID: node.Node.ID}
}

func (rt *lifeTeam) inTx(t *testing.T, fn func(tx *core.Tx, th core.Thread) error) {
	t.Helper()
	err := rt.w.e.Core.InTx(rt.w.ctx, func(tx *core.Tx) error {
		th, err := core.ThreadByID(rt.w.ctx, tx, rt.thread.ID)
		if err != nil {
			return err
		}
		return fn(tx, th)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (rt *lifeTeam) spawn(t *testing.T, instruction string) protocol.SpawnAgentResult {
	t.Helper()
	var res protocol.SpawnAgentResult
	rt.inTx(t, func(tx *core.Tx, th core.Thread) error {
		lead, err := core.Lead(rt.w.ctx, tx, th.ID)
		if err != nil {
			return err
		}
		res, err = rt.w.e.Runs.Spawn(rt.w.ctx, tx, th, lead, protocol.SpawnAgentInput{Agent: "dev", Instruction: instruction, TimeoutMin: 8})
		return err
	})
	return res
}

func (rt *lifeTeam) run(t *testing.T, handle string) core.AgentRun {
	t.Helper()
	th, err := core.ThreadByID(rt.w.ctx, rt.w.e.Core.Pool, rt.thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	r, err := core.AgentRunByHandle(rt.w.ctx, rt.w.e.Core.Pool, th.UserID, th.ID, handle)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// handIn has the run report summary and end its turn.
func (rt *lifeTeam) handIn(t *testing.T, handle, summary string) {
	t.Helper()
	r := rt.run(t, handle)
	sess, err := core.LiveSession(rt.w.ctx, rt.w.e.Core.Pool, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	rt.inTx(t, func(tx *core.Tx, _ core.Thread) error {
		if _, err := rt.w.e.Runs.Report(rt.w.ctx, tx, r, protocol.ReportResultInput{Summary: summary,
			Checks: []protocol.AgentCheck{{Command: "go test ./...", Ok: true}}}); err != nil {
			return err
		}
		sc, err := core.SessionContextOf(rt.w.ctx, tx, sess.ID)
		if err != nil {
			return err
		}
		return rt.w.e.Runs.TurnEnded(rt.w.ctx, tx, sc, agentrun.TurnDone)
	})
}

// resultNotes counts the result messages stored for a run.
func (rt *lifeTeam) resultNotes(t *testing.T, runID string) int {
	t.Helper()
	return rt.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND (meta->>'run_id' = ? OR jsonb_exists(meta->'run_ids', ?))
		AND content LIKE '[Agent %'`, rt.thread.ID, runID, runID)
}

// quietLead fails when the lead gets another message containing needle within a second.
func (rt *lifeTeam) quietLead(t *testing.T, needle string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(rt.w.ctx, time.Second)
	defer cancel()
	if f, err := rt.n.Wait(ctx, protocol.TypeSessionSend, func(f nodetest.Frame) bool {
		return rt.lead.mine(f) && strings.Contains(string(f.Body), needle)
	}); err == nil {
		t.Fatalf("lead got %q again: %s", needle, f.Body)
	}
}

// TestRunResultReachesLeadOnce: a run's result reaches the lead exactly once whether the lead is
// idle, in a turn, on a node that drained its session (the send is refused and the session
// reopens with it) or on a node that is gone for a while (the message waits in at_messages).
func TestRunResultReachesLeadOnce(t *testing.T) {
	rt := startLifeTeam(t, 4, nil)
	once := func(handle string) {
		t.Helper()
		r := rt.run(t, handle)
		if n := rt.resultNotes(t, r.ID); n != 1 || r.DeliveredAt == nil || r.Status != core.RunCompleted {
			t.Fatalf("%s: %d result notes, delivered %v, status %s", handle, n, r.DeliveredAt, r.Status)
		}
	}

	// Idle lead.
	if res := rt.spawn(t, "实现接口"); res.Handle != "a1" || res.Status != "starting" || res.QueueReason != nil {
		t.Fatalf("spawn %+v", res)
	}
	rt.handIn(t, "a1", "接口已完成")
	send := rt.lead.expectSend("[Agent a1 · completed] 接口已完成")
	if send.Priority != protocol.SessionSendPriorityNext {
		t.Fatalf("result priority %q, want next", send.Priority)
	}
	if !strings.Contains(send.Text, "检查 1/1 通过") || !strings.Contains(send.Text, `get_agent("a1")`) {
		t.Fatalf("result text %q", send.Text)
	}
	rt.quietLead(t, "[Agent a1")
	once("a1")

	// Lead in a turn.
	rt.turnRunning(t, rt.lead)
	rt.spawn(t, "写测试")
	rt.handIn(t, "a2", "测试已补")
	if inTurn := rt.lead.expectSend("[Agent a2 · completed]"); inTurn.Priority != protocol.SessionSendPriorityNext {
		t.Fatalf("in-turn result priority %q, want next", inTurn.Priority)
	}
	rt.quietLead(t, "[Agent a2")
	once("a2")

	// The lead's node drained: the send is refused (unknown_session), the session reopens with it.
	rt.spawn(t, "改文档")
	rt.handIn(t, "a3", "文档已改")
	_, f := waitSend(t, rt.n, "[Agent a3")
	refuse(t, rt.n, f.ID, protocol.ProtocolErrorCodeUnknownSession)
	open, _ := waitOpen(t, rt.n, "[Agent a3")
	rt.lead.gen = int(open.OpenGen)
	rt.lead.opened(open)
	rt.quietLead(t, "[Agent a3")
	once("a3")

	// The lead's node is gone: the result waits in at_messages and arrives after the reconnect.
	rt.n.Close()
	rt.spawn(t, "修 bug")
	rt.handIn(t, "a4", "bug 已修")
	eventually(t, "a4 delivered while the node is away", func() bool { return rt.run(t, "a4").DeliveredAt != nil })
	if n := rt.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND content LIKE '[Agent a4%'`, rt.thread.ID); n != 1 {
		t.Fatalf("%d stored a4 results", n)
	}
	// The fake run sessions are not on any daemon: closed, so the restarted daemon's report
	// concerns the lead only.
	rt.sql(t, `UPDATE at_agent_sessions SET state = 'closed' WHERE run_id IS NOT NULL`)
	n2 := rt.w.connect(rt.token, nodetest.Options{Epoch: fmt.Sprintf("e-restarted-%d", restarts.Add(1))})
	rt.n, rt.lead.node = n2, n2
	rt.lead.send(protocol.TypeSessionsReport, protocol.SessionsReport{Sessions: []protocol.SessionReportItem{}}) // the lead's session is gone
	has := func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), "[Agent a4") }
	eventually(t, "a4 reaches the lead after the reconnect", func() bool {
		ctx, cancel := context.WithTimeout(rt.w.ctx, 100*time.Millisecond)
		defer cancel()
		if _, err := n2.Wait(ctx, protocol.TypeSessionSend, has); err == nil {
			return true
		}
		_, err := n2.Wait(ctx, protocol.TypeSessionOpen, has)
		return err == nil
	})
	once("a4")
}

// TestRunResultsBatch: results that come in within the batch window reach the lead as one message.
func TestRunResultsBatch(t *testing.T) {
	rt := startLifeTeam(t, 4, func(e *engine.Engine) { e.Runs.Batch = 1500 * time.Millisecond })
	rt.spawn(t, "候选一")
	rt.spawn(t, "候选二")
	rt.handIn(t, "a1", "方案一")
	rt.handIn(t, "a2", "方案二")
	send := rt.lead.expectSend("[Agent a1 · completed] 方案一")
	if !strings.Contains(send.Text, "[Agent a2 · completed] 方案二") {
		t.Fatalf("not batched: %q", send.Text)
	}
	rt.quietLead(t, "[Agent a2")
	if n := rt.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND meta->'event'->>'type' = 'agent'`, rt.thread.ID); n != 1 {
		t.Fatalf("%d result messages", n)
	}
}

// TestRunQueueReleases: runs past the thread's agent_runs_per_thread queue with the reason and
// start when a slot frees (a run cancelled); a run no node can take queues and starts once a node comes online.
func TestRunQueueReleases(t *testing.T) {
	rt := startLifeTeam(t, 1, nil)
	rt.spawn(t, "第一个")
	res := rt.spawn(t, "第二个")
	if res.Status != "queued" || res.QueueReason == nil || *res.QueueReason != "本任务的子代理并发已满 1/1" {
		t.Fatalf("second spawn %+v", res)
	}
	rt.inTx(t, func(tx *core.Tx, th core.Thread) error {
		_, err := rt.w.e.Runs.Cancel(rt.w.ctx, tx, th, "a1", agentrun.Actor{Kind: "lead", Name: "lead-1"}, "方向变了")
		return err
	})
	eventually(t, "a2 started on the freed slot", func() bool { return rt.run(t, "a2").Status == core.RunStarting })
	rt.lead.expectSend("[Agent a1 · cancelled] 组长取消：方向变了")
	if got := rt.runs.list(&rt.runs.closed); len(got) != 1 || !strings.HasPrefix(got[0], "a1: ") {
		t.Fatalf("closed sessions %v", got)
	}

	// No node for the run: queued with the reason, started by the node coming online.
	rt.inTx(t, func(tx *core.Tx, th core.Thread) error {
		_, err := rt.w.e.Runs.Cancel(rt.w.ctx, tx, th, "a2", agentrun.Actor{Kind: "user", Name: "u"}, "不要了")
		return err
	})
	rt.runs.setNoNode(true)
	if res := rt.spawn(t, "第三个"); res.Status != "queued" || res.QueueReason == nil || *res.QueueReason != "没有支持子代理的节点" {
		t.Fatalf("spawn without a node %+v", res)
	}
	rt.runs.setNoNode(false)
	rt.n.Close()
	rt.w.connect(rt.token, nodetest.Options{Epoch: fmt.Sprintf("e-restarted-%d", restarts.Add(1))})
	eventually(t, "a3 started when the node came online", func() bool { return rt.run(t, "a3").Status == core.RunStarting })
}

// TestRunTimeout: at timeout_at the lead is warned once; timeout_min/4 later the run is closed
// and ends timed_out, which the lead learns like any result.
func TestRunTimeout(t *testing.T) {
	rt := startLifeTeam(t, 2, func(e *engine.Engine) { e.Runs.Minute = 100 * time.Millisecond })
	rt.spawn(t, "慢任务") // timeout_min 8: warned after 0.8 s, cancelled 0.2 s later
	if warn := rt.lead.expectSend("[Agent a1 · 超时提醒] 已运行 8 分钟"); warn.Priority != protocol.SessionSendPriorityNext {
		t.Fatalf("timeout warning priority %q, want next", warn.Priority)
	}
	if out := rt.lead.expectSend("[Agent a1 · timed_out] 运行超过 10 分钟，已取消"); out.Priority != protocol.SessionSendPriorityNext {
		t.Fatalf("timed_out result priority %q, want next", out.Priority)
	}
	r := rt.run(t, "a1")
	if r.Status != core.RunTimedOut || r.ErrorKind != "timeout" || r.WarnedAt == nil {
		t.Fatalf("run %s %q warned %v", r.Status, r.ErrorKind, r.WarnedAt)
	}
	if got := rt.runs.list(&rt.runs.closed); len(got) != 1 || got[0] != "a1: timeout" {
		t.Fatalf("closed %v", got)
	}
}

// TestRunsBlockFinishAndEndWithThread: finish does not end the thread while a run is open (queued
// ones too) and says why, ahead of the plan still open; closing the thread cancels every open run
// without sending their results.
func TestRunsBlockFinishAndEndWithThread(t *testing.T) {
	rt := startLifeTeam(t, 1, nil)
	rt.lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "两个文件", "status": "doing"}}})
	rt.spawn(t, "在跑")
	rt.spawn(t, "排队")
	if res := rt.lead.call("finish", map[string]any{"summary": "完成"}); !res.Ok || !strings.Contains(text(res), "cannot end yet: sub-agents are still running: a1, a2") {
		t.Fatalf("finish with open runs: %+v", res)
	}
	rt.b.must(200, "POST", "/api/threads/"+rt.thread.ID+"/complete", map[string]any{}, nil)
	for _, h := range []string{"a1", "a2"} {
		r := rt.run(t, h)
		var res protocol.AgentResult
		_ = json.Unmarshal(r.Result, &res)
		if r.Status != core.RunCancelled || r.ErrorKind != "thread_ended" || r.DeliveredAt == nil || res.Status != "cancelled" {
			t.Fatalf("%s after the thread ended: %s %q delivered %v", h, r.Status, r.ErrorKind, r.DeliveredAt)
		}
	}
	if got := rt.runs.list(&rt.runs.closed); len(got) != 1 || got[0] != "a1: thread_ended" {
		t.Fatalf("closed %v", got)
	}
	rt.quietLead(t, "[Agent a")
}

// TestRunReworkDeliversAgain: a message to a completed run takes it back to running in the same
// session with a fresh timeout; its next hand-in reaches the lead as a new result.
func TestRunReworkDeliversAgain(t *testing.T) {
	rt := startLifeTeam(t, 2, nil)
	rt.spawn(t, "实现")
	rt.handIn(t, "a1", "第一版")
	rt.lead.expectSend("[Agent a1 · completed] 第一版")
	before := rt.run(t, "a1")
	time.Sleep(10 * time.Millisecond)
	rt.inTx(t, func(tx *core.Tx, th core.Thread) error {
		_, err := rt.w.e.Runs.Message(rt.w.ctx, tx, th, "a1", agentrun.Actor{Kind: "user", Name: "u"}, "边界情况没处理", nil)
		return err
	})
	r := rt.run(t, "a1")
	if r.Status != core.RunRunning || r.DeliveredAt != nil || !r.TimeoutAt.After(*before.TimeoutAt) {
		t.Fatalf("after rework: %s delivered %v timeout %v (was %v)", r.Status, r.DeliveredAt, r.TimeoutAt, before.TimeoutAt)
	}
	if got, kinds := rt.runs.list(&rt.runs.delivered), rt.runs.list(&rt.runs.kinds); len(got) != 1 || got[0] != "a1: 边界情况没处理" || kinds[0] != "user" {
		t.Fatalf("delivered to the run %v (kinds %v)", got, kinds)
	}
	rt.lead.expectSend("[用户 → a1] 边界情况没处理")
	rt.handIn(t, "a1", "第二版")
	rt.lead.expectSend("[Agent a1 · completed] 第二版")
	if n := rt.resultNotes(t, r.ID); n != 2 {
		t.Fatalf("%d result notes after the rework", n)
	}
}

// TestInterruptedBranchMergeFails: a merge_branch row still merging when the control plane starts
// was cut off with the old process, and one 2.2.4 left waiting for CI waits for nothing any more: it fails
// (so it no longer holds the thread) and the lead is told why.
func TestInterruptedBranchMergeFails(t *testing.T) {
	rt := startLifeTeam(t, 1, nil)
	rt.sql(t, `INSERT INTO at_merge_queue (id, thread_id, employee, repo, head_branch, status, handle)
		VALUES ('mq_a', $1, 'a1', 'o/r', 'thread/1/agent/a1', 'merging', 'mg1'), ('mq_b', $1, 'a1', 'o/s', 'thread/1/agent/a1', 'merging', 'mg1'),
		('mq_c', $1, 'a2', 'o/r', 'thread/1/agent/a2', 'ci_running', 'mg2')`,
		rt.thread.ID)
	rt.w.e.Runs.Recover(rt.w.ctx)
	rt.lead.expectSend("[Merge mg1 · failed] 平台重启打断了这次合并")
	rt.lead.expectSend("[Merge mg2 · failed] 平台不再等 GitHub CI")
	rt.quietLead(t, "[Merge mg")
	if n := rt.count(t, `SELECT count(*) FROM at_merge_queue WHERE thread_id = ? AND status = 'failed' AND error <> ''`, rt.thread.ID); n != 3 {
		t.Fatalf("%d failed rows", n)
	}
}

// TestRunWithoutNodeQueues: a rework or a reopen that finds no node for the run puts it back in the
// queue (the message kept in its instruction) instead of failing the call; a node starts it again
// with the handoff brief.
func TestRunWithoutNodeQueues(t *testing.T) {
	rt := startLifeTeam(t, 2, nil)
	rt.spawn(t, "实现")
	rt.handIn(t, "a1", "第一版")
	rt.lead.expectSend("[Agent a1 · completed] 第一版")
	rt.spawn(t, "另一件事")
	rt.runs.setSendNone(true)
	rt.inTx(t, func(tx *core.Tx, th core.Thread) error {
		_, err := rt.w.e.Runs.Message(rt.w.ctx, tx, th, "a1", agentrun.Actor{Kind: "lead", Name: "lead-1"}, "补上边界情况", nil)
		return err
	})
	rt.inTx(t, func(tx *core.Tx, _ core.Thread) error {
		return rt.w.e.Runs.SessionLost(rt.w.ctx, tx, rt.run(t, "a2"), "crashed")
	})
	for _, h := range []string{"a1", "a2"} {
		if r := rt.run(t, h); r.Status != core.RunQueued || r.QueueReason != "没有可用的节点：n1：离线。节点恢复后会重开" || r.TimeoutAt != nil {
			t.Fatalf("%s: %s %q timeout %v", h, r.Status, r.QueueReason, r.TimeoutAt)
		}
	}
	if r := rt.run(t, "a1"); !strings.Contains(r.Instruction, "补上边界情况") || r.DeliveredAt != nil || string(r.Result) != "null" {
		t.Fatalf("a1 requeued: %q delivered %v result %s", r.Instruction, r.DeliveredAt, r.Result)
	}
	rt.runs.setSendNone(false)
	rt.w.e.Runs.Kick(rt.w.ctx, rt.projectID)
	eventually(t, "both start again", func() bool {
		return rt.run(t, "a1").Status == core.RunStarting && rt.run(t, "a2").Status == core.RunStarting
	})
	briefs := rt.runs.list(&rt.runs.briefs)
	if b := briefs[len(briefs)-2]; !strings.Contains(b, "这是一次重开") || !strings.Contains(b, "补上边界情况") {
		t.Fatalf("a1 reopened with %q", b)
	}
}

// TestRunQuotaMovesOrFails: a run out of quota is handed off to another node (its session closed,
// the old node avoided); with no other node it fails(quota).
func TestRunQuotaMovesOrFails(t *testing.T) {
	rt := startLifeTeam(t, 2, nil)
	rt.spawn(t, "a1 的事")
	rt.inTx(t, func(tx *core.Tx, _ core.Thread) error {
		return rt.w.e.Runs.SessionLost(rt.w.ctx, tx, rt.run(t, "a1"), "quota")
	})
	if r := rt.run(t, "a1"); r.Status != core.RunRunning || r.Attempts != 1 {
		t.Fatalf("a1 after quota: %s attempts %d", r.Status, r.Attempts)
	}
	if got := rt.runs.list(&rt.runs.avoided); len(got) != 1 || got[0] != "a1: "+rt.nodeID {
		t.Fatalf("avoided %v", got)
	}
	if got := rt.runs.list(&rt.runs.closed); len(got) != 1 || got[0] != "a1: quota" {
		t.Fatalf("closed %v", got)
	}
	rt.spawn(t, "a2 的事")
	rt.runs.setSendNone(true)
	rt.inTx(t, func(tx *core.Tx, _ core.Thread) error {
		return rt.w.e.Runs.SessionLost(rt.w.ctx, tx, rt.run(t, "a2"), "quota")
	})
	if r := rt.run(t, "a2"); r.Status != core.RunFailed || r.ErrorKind != "quota" {
		t.Fatalf("a2 without another node: %s %q", r.Status, r.ErrorKind)
	}
	rt.lead.expectSend("[Agent a2 · failed] quota：")
}

// TestQueueSkipsBrokenRun: a queued run that can never start (its definition is gone) fails, the
// lead learns why; one that hit a passing error stays queued; the run behind both still starts.
func TestQueueSkipsBrokenRun(t *testing.T) {
	rt := startLifeTeam(t, 1, nil)
	rt.runs.openErr = map[string]error{"a2": fmt.Errorf("%w: dev-9", agentrun.ErrUnknownAgent), "a3": errors.New("connection reset")}
	for _, in := range []string{"第一个", "坏的", "暂时不行", "第四个"} {
		rt.spawn(t, in)
	}
	rt.inTx(t, func(tx *core.Tx, th core.Thread) error {
		_, err := rt.w.e.Runs.Cancel(rt.w.ctx, tx, th, "a1", agentrun.Actor{Kind: "lead", Name: "lead-1"}, "换个做法")
		return err
	})
	eventually(t, "a4 started past a2 and a3", func() bool { return rt.run(t, "a4").Status == core.RunStarting })
	if r := rt.run(t, "a2"); r.Status != core.RunFailed || r.ErrorKind != "agent_failed" {
		t.Fatalf("a2: %s %q", r.Status, r.ErrorKind)
	}
	if r := rt.run(t, "a3"); r.Status != core.RunQueued {
		t.Fatalf("a3 after a passing error: %s", r.Status)
	}
	rt.lead.expectSend("启动失败：no role of that name: dev-9")
}

// TestSpawnChecks: spawn resolves member role templates directly without employee rows, maps legacy
// employee names (<role>-<n> or an inactive member row) to their role, respects the thread's
// OnlyRoles, and Blocker holds finish under an unfinished merge_branch.
func TestSpawnChecks(t *testing.T) {
	rt := startLifeTeam(t, 4, nil)
	var roles struct{ Roles []store.Role }
	rt.b.must(200, "GET", "/api/roles", nil, &roles)
	qa := roles.Roles[2]
	qa.ID, qa.Role, qa.Title = "", "qa", "测试"
	rt.b.must(200, "PUT", "/api/roles", map[string]any{"roles": append(roles.Roles, qa)}, nil)
	// No member employee rows needed; one inactive custom-named row maps to its role.
	rt.sql(t, `DELETE FROM at_employees WHERE project_id = $1 AND tier = 'member'`, rt.projectID)
	rt.sql(t, `INSERT INTO at_employees (id, project_id, name, tier, role, runtime, active, spec)
		VALUES ('em_old', $1, 'legacy-worker', 'member', 'dev', 'claude', false, '{"role":"dev"}')`, rt.projectID)

	spawnIn := func(threadID string, in protocol.SpawnAgentInput) (protocol.SpawnAgentResult, error) {
		var out protocol.SpawnAgentResult
		err := rt.w.e.Core.InTx(rt.w.ctx, func(tx *core.Tx) error {
			th, err := core.ThreadByID(rt.w.ctx, tx, threadID)
			if err != nil {
				return err
			}
			lead, err := core.Lead(rt.w.ctx, tx, th.ID)
			if err != nil {
				return err
			}
			out, err = rt.w.e.Runs.Spawn(rt.w.ctx, tx, th, lead, in)
			return err
		})
		return out, err
	}
	if _, err := spawnIn(rt.thread.ID, protocol.SpawnAgentInput{Agent: "dev", Instruction: "x", Inputs: &protocol.SpawnAgentInputInputs{FromAgents: []protocol.AgentHandle{"a9"}}}); !errors.Is(err, agentrun.ErrUnknownAgent) {
		t.Fatalf("from_agents a9: %v", err)
	}
	rt.sql(t, `INSERT INTO at_merge_queue (id, thread_id, employee, repo, head_branch, status, handle)
		VALUES ('mq_ci', $1, 'a1', 'o/r', 'thread/1/agent/a1', 'merging', 'mg1')`, rt.thread.ID)
	th, err := core.ThreadByID(rt.w.ctx, rt.w.e.Core.Pool, rt.thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	if why, err := rt.w.e.Runs.Blocker(rt.w.ctx, rt.w.e.Core.Pool, th); err != nil || why != "merge_branch is still merging: mg1 (wait for its result)" {
		t.Fatalf("blocker under a merge: %q %v", why, err)
	}
	for _, agent := range []string{"dev", "dev-3", "legacy-worker"} {
		res, err := spawnIn(rt.thread.ID, protocol.SpawnAgentInput{Agent: agent, Instruction: "x"})
		if err != nil {
			t.Fatalf("spawn %s: %v", agent, err)
		}
		if r := rt.run(t, string(res.Handle)); r.DefKind != core.RunDefRole || r.DefName != "dev" || r.Spec.Role.Role != "dev" {
			t.Fatalf("%s resolved to %s/%s (%s)", agent, r.DefKind, r.DefName, r.Spec.Role.Role)
		}
	}
	// A thread restricted to qa refuses dev and dev-1.
	var restricted core.ThreadView
	rt.b.must(201, "POST", "/api/projects/"+rt.projectID+"/threads", map[string]any{
		"title": "QA only", "brief": "test", "roles": []map[string]any{{"role": "qa", "count": 1}},
	}, &restricted)
	expectOpen(t, rt.w, rt.n, "lead-2")
	for _, bad := range []string{"dev", "dev-1", "legacy-worker"} {
		if _, err := spawnIn(restricted.ID, protocol.SpawnAgentInput{Agent: bad, Instruction: "x"}); !errors.Is(err, agentrun.ErrUnknownAgent) {
			t.Fatalf("restricted thread accepted %s: %v", bad, err)
		}
	}
	if res, err := spawnIn(restricted.ID, protocol.SpawnAgentInput{Agent: "qa-2", Instruction: "x"}); err != nil || res.Handle != "a1" {
		t.Fatalf("restricted thread qa-2: %+v %v", res, err)
	}
}

// TestQueuedRunStartsWhenNodeSlotOrQuotaFrees: a run queued because the only node is at
// max_active_sessions or at QuotaHardFull (95%) starts as soon as a session parks (freeing the node
// slot) or node.usage reports fresh quota.
func TestQueuedRunStartsWhenNodeSlotOrQuotaFrees(t *testing.T) {
	w := newWorld(t, nil)
	b := w.signUp("kick-node@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "sole"}, &node)
	b.must(200, "PATCH", "/api/nodes/"+node.Node.ID, map[string]any{"max_active_sessions": 1}, nil)
	b.must(200, "GET", "/api/roles", nil, nil)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	n := w.connect(node.Token, nodetest.Options{Features: append([]string{"usage"}, runFeatures...)})
	var th core.ThreadView
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Slot", "brief": "go"}, &th)
	lead, _ := expectOpen(t, w, n, "lead-1")

	// Lead holds the node's single active session slot: a1 queues with no node available.
	res := lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "first"})
	var s1 protocol.SpawnAgentResult
	if err := json.Unmarshal(*res.Structured, &s1); err != nil || s1.Status != "queued" || s1.QueueReason == nil || !strings.Contains(*s1.QueueReason, "没有可用的节点") {
		t.Fatalf("spawn with full node: %+v %v", s1, err)
	}
	// Lead's session parks on the node: the freed slot kicks a1 open.
	gen := protocol.OpenGen(lead.gen)
	lead.send(protocol.TypeSessionState, protocol.SessionState{SessionID: protocol.SessionID(lead.session), OpenGen: &gen, State: protocol.SessionStateStateParked})
	a1, open1 := expectOpen(t, w, n, "a1")
	a1.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: open1.SessionID, MsgID: open1.FirstMessage.MsgID})
	b.must(200, "PATCH", "/api/nodes/"+node.Node.ID, map[string]any{"max_active_sessions": 8}, nil)
	handIn(a1, "done 1")
	lead.expectSend("[Agent a1 · completed]")

	// Node reports 96% quota (>= QuotaHardFull 95%): a2 queues until node.usage drops below 95%.
	sendQuota := func(pct float64) {
		t.Helper()
		now := time.Now().UTC()
		reset := now.Add(time.Hour)
		if err := n.SendUnreliable(w.ctx, protocol.TypeNodeUsage, protocol.NodeUsage{
			Runtimes: protocol.NodeUsageRuntimes{Claude: &protocol.RuntimeUsage{
				Auth: "subscription", Status: "ok", FetchedAt: &now,
				Windows: []protocol.UsageWindow{{Key: "five_hour", UsedPercent: pct, ResetsAt: &reset}},
			}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	sendQuota(96)
	eventually(t, "96% usage cached", func() bool {
		u := w.e.Gateway.Usage(node.Node.ID)
		return u != nil && u.Claude != nil && len(u.Claude.Windows) == 1 && u.Claude.Windows[0].UsedPercent == 96
	})
	res2 := lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "second"})
	var s2 protocol.SpawnAgentResult
	if err := json.Unmarshal(*res2.Structured, &s2); err != nil || s2.Status != "queued" || s2.QueueReason == nil || !strings.Contains(*s2.QueueReason, "没有可用的节点") {
		t.Fatalf("spawn with 96%% quota: %+v %v", s2, err)
	}
	sendQuota(20)
	expectOpen(t, w, n, "a2")
}

// TestPauseHaltsRuns: pausing the thread interrupts its working run (thread_paused), which then
// holds no slot and hands nothing in; a queued run stays queued. Resume sends the run on with the
// resume note and a fresh timeout; its result reaches the lead and the queued run starts.
func TestPauseHaltsRuns(t *testing.T) {
	rt := startLifeTeam(t, 1, nil)
	rt.spawn(t, "在跑")
	rt.spawn(t, "排队")
	rt.inTx(t, func(tx *core.Tx, _ core.Thread) error { return rt.w.e.Runs.Opened(rt.w.ctx, tx, rt.run(t, "a1")) })
	timeoutAt := *rt.run(t, "a1").TimeoutAt

	rt.b.must(200, "PATCH", "/api/threads/"+rt.thread.ID, map[string]any{"status": "paused"}, nil)
	a1 := rt.run(t, "a1")
	if a1.Status != core.RunInterrupted {
		t.Fatalf("a1 after pause: %s", a1.Status)
	}
	ctx, cancel := rt.w.waitCtx()
	defer cancel()
	if _, err := rt.n.Wait(ctx, protocol.TypeSessionInterrupt, func(f nodetest.Frame) bool {
		return strings.Contains(string(f.Body), `"thread_paused"`)
	}); err != nil {
		t.Fatal("no thread_paused interrupt:", err)
	}
	if p, th, err := core.ActiveRunCounts(rt.w.ctx, rt.w.e.Core.Pool, a1.UserID, a1.ProjectID, a1.ThreadID); err != nil || p != 0 || th != 0 {
		t.Fatalf("slots held while paused: %d %d %v", p, th, err)
	}
	rt.w.e.Runs.Kick(rt.w.ctx, rt.projectID)
	if s := rt.run(t, "a2").Status; s != core.RunQueued {
		t.Fatalf("a2 started in a paused thread: %s", s)
	}
	rt.handIn(t, "a1", "暂停中交付") // the cut turn's end: no hand-in
	if r := rt.run(t, "a1"); r.Status != core.RunInterrupted || rt.resultNotes(t, r.ID) != 0 {
		t.Fatalf("a1 handed in while paused: %s", r.Status)
	}

	rt.b.must(200, "PATCH", "/api/threads/"+rt.thread.ID, map[string]any{"status": "running"}, nil)
	a1 = rt.run(t, "a1")
	if a1.Status != core.RunRunning || a1.TimeoutAt == nil || !a1.TimeoutAt.After(timeoutAt) {
		t.Fatalf("a1 after resume: %s timeout %v (was %v)", a1.Status, a1.TimeoutAt, timeoutAt)
	}
	if got := rt.runs.list(&rt.runs.delivered); len(got) != 1 || !strings.HasPrefix(got[0], "a1: （平台）你上一个回合被打断了") {
		t.Fatalf("delivered %v", got)
	}
	if s := rt.run(t, "a2").Status; s != core.RunQueued {
		t.Fatalf("a2 took a1's slot: %s", s)
	}
	rt.handIn(t, "a1", "做完了")
	rt.lead.expectSend("[Agent a1 · completed] 做完了")
	eventually(t, "a2 started on the freed slot", func() bool { return rt.run(t, "a2").Status == core.RunStarting })
}

// TestThreadViewFollowsRuns (#123): spawning a run and its end both emit the thread view, whose
// counts.runs_open the page reads to show 进行中「等子代理完成」 instead of 等你处理.
func TestThreadViewFollowsRuns(t *testing.T) {
	rt := startLifeTeam(t, 1, nil)
	views := func(open int) int {
		t.Helper()
		return rt.count(t, `SELECT count(*) FROM at_events WHERE type = 'thread' AND thread_id = ?
			AND (payload->'thread'->'counts'->>'runs_open')::int = ?`, rt.thread.ID, open)
	}
	rt.spawn(t, "实现")
	if views(1) == 0 {
		t.Fatal("no thread view with runs_open 1 after spawn")
	}
	before := views(0)
	rt.handIn(t, "a1", "做完了")
	if n := views(0); n <= before {
		t.Fatal("no thread view with runs_open 0 after the run completed")
	}
}

// endTurn ends the run's turn without report_result.
func (rt *lifeTeam) endTurn(t *testing.T, handle string) {
	t.Helper()
	sess, err := core.LiveSession(rt.w.ctx, rt.w.e.Core.Pool, rt.run(t, handle).ID)
	if err != nil {
		t.Fatal(err)
	}
	rt.inTx(t, func(tx *core.Tx, _ core.Thread) error {
		sc, err := core.SessionContextOf(rt.w.ctx, tx, sess.ID)
		if err != nil {
			return err
		}
		return rt.w.e.Runs.TurnEnded(rt.w.ctx, tx, sc, agentrun.TurnDone)
	})
}

// reminders counts the "no report_result" notes the run got.
func (rt *lifeTeam) reminders(handle string) int {
	n := 0
	for _, d := range rt.runs.list(&rt.runs.delivered) {
		if strings.HasPrefix(d, handle+": ") && strings.Contains(d, "还没调用 report_result") {
			n++
		}
	}
	return n
}

// expectRunning fails unless the run still works (the fake sessions leave a new run starting)
// with the reminders it should have got.
func (rt *lifeTeam) expectRunning(t *testing.T, handle string, reminders int) {
	t.Helper()
	if r := rt.run(t, handle); core.RunFinal(r.Status) || r.DeliveredAt != nil {
		t.Fatalf("%s: %s, delivered %v", handle, r.Status, r.DeliveredAt)
	}
	if n := rt.reminders(handle); n != reminders {
		t.Fatalf("%s: %d reminders, want %d", handle, n, reminders)
	}
}

// TestRunTurnEndWithoutReportKeepsRunning: a turn that ends without report_result is no hand-in:
// the run keeps running and is reminded twice in a row, then the lead is told once and the run
// waits for its timeout; message_agent starts the count again, report_result ends it.
func TestRunTurnEndWithoutReportKeepsRunning(t *testing.T) {
	rt := startLifeTeam(t, 2, nil)
	rt.spawn(t, "实现")
	for i := 1; i <= 2; i++ {
		rt.endTurn(t, "a1")
		rt.expectRunning(t, "a1", i)
	}
	rt.endTurn(t, "a1")
	rt.expectRunning(t, "a1", 2)
	if note := rt.lead.expectSend("a1 回合结束但没有调用 report_result，已提醒 2 次仍未汇报"); note.Priority != protocol.SessionSendPriorityNext {
		t.Fatalf("unreported note priority %q, want next", note.Priority)
	}
	rt.endTurn(t, "a1")
	rt.expectRunning(t, "a1", 2)
	rt.quietLead(t, "没有调用 report_result")

	rt.inTx(t, func(tx *core.Tx, th core.Thread) error {
		_, err := rt.w.e.Runs.Message(rt.w.ctx, tx, th, "a1", agentrun.Actor{Kind: "lead", Name: "lead-1"}, "继续", nil)
		return err
	})
	rt.endTurn(t, "a1")
	rt.expectRunning(t, "a1", 3)
	rt.handIn(t, "a1", "做完了")
	rt.lead.expectSend("[Agent a1 · completed] 做完了")
}

// TestRunReworkNeedsNewReport: a completed run taken back by message_agent keeps its old result
// out of the next turn's end: only a new report_result hands it in again.
func TestRunReworkNeedsNewReport(t *testing.T) {
	rt := startLifeTeam(t, 2, nil)
	rt.spawn(t, "实现")
	rt.handIn(t, "a1", "第一版")
	rt.lead.expectSend("[Agent a1 · completed] 第一版")
	rt.inTx(t, func(tx *core.Tx, th core.Thread) error {
		_, err := rt.w.e.Runs.Message(rt.w.ctx, tx, th, "a1", agentrun.Actor{Kind: "lead", Name: "lead-1"}, "边界情况没处理", nil)
		return err
	})
	rt.endTurn(t, "a1")
	rt.expectRunning(t, "a1", 1)
	rt.handIn(t, "a1", "第二版")
	rt.lead.expectSend("[Agent a1 · completed] 第二版")
}

// TestRunWaitingInBackgroundNotReminded (#155): a run's turn that ends while its session still runs
// background tasks is no hand-in and gets no reminder (the task's end opens its next turn); without
// them the reminder comes as before.
func TestRunWaitingInBackgroundNotReminded(t *testing.T) {
	rt := startLifeTeam(t, 2, nil)
	rt.spawn(t, "实现")
	setBackground := func(n int) {
		sess, err := core.LiveSession(rt.w.ctx, rt.w.e.Core.Pool, rt.run(t, "a1").ID)
		if err != nil {
			t.Fatal(err)
		}
		rt.inTx(t, func(tx *core.Tx, _ core.Thread) error { return core.SetBackgroundTasks(rt.w.ctx, tx, sess.ID, n) })
	}
	setBackground(1)
	rt.endTurn(t, "a1")
	rt.expectRunning(t, "a1", 0)
	setBackground(0)
	rt.endTurn(t, "a1")
	rt.expectRunning(t, "a1", 1)
}
