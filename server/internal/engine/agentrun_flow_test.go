package engine_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/agentrun"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The run engine end to end with the real session layer (runTeam: a project with repository o/r
// and a node that runs sub-agents).

// engineSpawn spawns a run of the dev role through the run engine (the lead's spawn_agent) and
// waits for its session.
func (rt *runTeam) engineSpawn(t *testing.T, in protocol.SpawnAgentInput) (core.AgentRun, *fakeAgent, protocol.SessionOpen) {
	t.Helper()
	w := rt.w
	in.Agent, in.TimeoutMin = "dev", 60
	var res protocol.SpawnAgentResult
	err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		th, err := core.ThreadByID(w.ctx, tx, rt.thread.ID)
		if err != nil {
			return err
		}
		lead, err := core.Lead(w.ctx, tx, th.ID)
		if err != nil {
			return err
		}
		res, err = w.e.Runs.Spawn(w.ctx, tx, th, lead, in)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	agent, open := expectOpen(t, w, rt.n, string(res.Handle))
	agent.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: open.SessionID, MsgID: open.FirstMessage.MsgID})
	preparedBranch(t, w, rt.n, "threads/1/agent/"+string(res.Handle))
	return rt.runOf(t, string(res.Handle)), agent, open
}

func (rt *runTeam) runOf(t *testing.T, handle string) core.AgentRun {
	t.Helper()
	r, err := core.AgentRunByHandle(rt.w.ctx, rt.w.e.Core.Pool, rt.userID, rt.thread.ID, handle)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestRunWakesItselfBeforeHandIn: a run that sets a wake-up and ends its turn is waiting, not done;
// the wake-up reaches its session on time and the turn after it hands the run in.
func TestRunWakesItselfBeforeHandIn(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	run, a1, open := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "等 CI 结果再交付", ReadOnly: true})
	a1.mustCall("schedule_create", map[string]any{"name": "看 CI", "message": "看看 CI 结果", "in_minutes": 5})
	runTurn(t, a1, open, open.FirstMessage.MsgID)
	if r := rt.runOf(t, "a1"); r.Status != core.RunRunning || len(r.Result) > 0 && string(r.Result) != "null" {
		t.Fatalf("a run waiting for its wake-up: %s result %s", r.Status, r.Result)
	}
	var sc struct{ Target, CreatedBy string }
	if err := w.e.Core.Pool.Gorm(w.ctx).Raw(`SELECT target, created_by FROM at_schedules WHERE run_id = ? AND status = 'active' AND employee_id IS NULL`,
		run.ID).Scan(&sc).Error; err != nil || sc.Target != "member" || sc.CreatedBy != "member" {
		t.Fatalf("the run's wake-up %+v %v", sc, err)
	}

	w.e.Timers.Now = func() time.Time { return time.Now().Add(6 * time.Minute) }
	if err := w.e.Timers.FireDue(w.ctx); err != nil {
		t.Fatal(err)
	}
	wake := a1.expectSend("【定时唤醒：看 CI】")
	a1.mustCall("report_result", map[string]any{"summary": "CI 绿了"})
	runTurn(t, a1, open, wake.MsgID)
	rt.lead.expectSend("[Agent a1 · completed] CI 绿了")
}

// TestRunHandsInPushedCommits: a run's hand-in pushes its branch first; its result carries the
// head sha the push reported, not anything the run said.
func TestRunHandsInPushedCommits(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	run, a1, open := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "改代码"})
	a1.mustCall("report_result", map[string]any{"summary": "改好了"})
	runTurn(t, a1, open, open.FirstMessage.MsgID)
	ctx, cancel := w.waitCtx()
	defer cancel()
	f, err := rt.n.Wait(ctx, protocol.TypeGitPush, nil)
	if err != nil {
		t.Fatal(err)
	}
	var p protocol.GitPush
	if err := f.Decode(&p); err != nil {
		t.Fatalf("%v: %s", err, f.Body)
	}
	if p.Refspec != "HEAD:refs/heads/thread/1/agent/a1" || p.Repo != "o/r" || p.CommitDirty == nil || !*p.CommitDirty {
		t.Fatalf("push %+v", p)
	}
	if r := rt.runOf(t, "a1"); r.Status != core.RunRunning {
		t.Fatalf("completed before its push reported: %s", r.Status)
	}
	sha := "c0ffee0123456789"
	if _, err := rt.n.Send(ctx, protocol.TypeGitResult, protocol.GitResult{JobID: p.JobID, Ok: true, HeadSHA: &sha, Autosaved: new(3)}); err != nil {
		t.Fatal(err)
	}
	rt.lead.expectSend(`[Agent a1 · completed] 改好了\n\n（平台）已把 3 个未提交的文件自动提交到 run 分支 thread/1/agent/a1`)
	var res protocol.AgentResult
	if err := json.Unmarshal(rt.runOf(t, run.Handle).Result, &res); err != nil || res.Commits["o/r"] != sha {
		t.Fatalf("result commits %v %v", res.Commits, err)
	}
}

// salvagePush waits for the last push a run that ended without handing in leaves on its node:
// its own branch, uncommitted changes included.
func (rt *runTeam) salvagePush(t *testing.T, handle string) {
	t.Helper()
	ctx, cancel := rt.w.waitCtx()
	defer cancel()
	f, err := rt.n.Wait(ctx, protocol.TypeGitPush, nil)
	if err != nil {
		t.Fatal(err)
	}
	var p protocol.GitPush
	if err := f.Decode(&p); err != nil || p.Refspec != "HEAD:refs/heads/thread/1/agent/"+handle || p.CommitDirty == nil || !*p.CommitDirty {
		t.Fatalf("salvage push %+v %v", p, err)
	}
}

// TestCancelledRunSalvagesItsBranch: a cancelled run's branch is pushed once more with what it
// left uncommitted, and its result says so; nothing waits for that push.
func TestCancelledRunSalvagesItsBranch(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	run, _, _ := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "改代码"})
	err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		th, err := core.ThreadByID(w.ctx, tx, rt.thread.ID)
		if err == nil {
			_, err = w.e.Runs.Cancel(w.ctx, tx, th, run.Handle, agentrun.Actor{Kind: "lead", Name: "lead-1"}, "方向变了")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	rt.salvagePush(t, run.Handle)
	rt.lead.expectSend(`[Agent a1 · cancelled] 组长取消：方向变了\n\n（平台）已尝试把 run 分支 thread/1/agent/a1 保底推送`)
}

// TestTimedOutRunSalvagesItsBranch: so does a run the platform cancels at its timeout.
func TestTimedOutRunSalvagesItsBranch(t *testing.T) {
	rt := startRunTeam(t)
	rt.w.e.Runs.Minute = 10 * time.Millisecond // timeout_min 60: warned after 0.6 s, cancelled 0.15 s later
	run, _, _ := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "慢任务"})
	rt.salvagePush(t, run.Handle)
	eventually(t, "timed out", func() bool { return rt.runOf(t, run.Handle).Status == core.RunTimedOut })
	var res protocol.AgentResult
	if err := json.Unmarshal(rt.runOf(t, run.Handle).Result, &res); err != nil || res.Summary == nil || !strings.Contains(*res.Summary, "保底推送") {
		t.Fatalf("timed-out result %+v %v", res, err)
	}
}

// TestRunWithoutNodeGoesBackToQueue: when no node can reopen a run's session, DeliverToRun says so
// (*NoNodeError) instead of calling RunLost, so the engine queues the run (a rework here) and the
// node coming back starts it with the handoff brief and the message.
func TestRunWithoutNodeGoesBackToQueue(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	run, a1, open := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "只读调研", ReadOnly: true})
	a1.mustCall("report_result", map[string]any{"summary": "调研完了"})
	runTurn(t, a1, open, open.FirstMessage.MsgID)
	rt.lead.expectSend("[Agent a1 · completed] 调研完了")
	if err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error { return core.CloseSession(w.ctx, tx, a1.session, "node_closed") }); err != nil {
		t.Fatal(err)
	}
	rt.n.Close()
	eventually(t, "node offline", func() bool { return !w.e.Gateway.Online(rt.nodeID) })

	run = rt.runOf(t, "a1")
	err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		_, err := w.e.Orch.DeliverToRun(w.ctx, tx, run, orchestrator.Delivery{Text: "直接投"})
		var none *orchestrator.NoNodeError
		if !errors.As(err, &none) {
			t.Errorf("DeliverToRun without a node: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if r := rt.runOf(t, "a1"); r.Status != core.RunCompleted {
		t.Fatalf("RunLost ran under DeliverToRun: %s", r.Status)
	}

	err = w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		th, err := core.ThreadByID(w.ctx, tx, rt.thread.ID)
		if err != nil {
			return err
		}
		_, err = w.e.Runs.Message(w.ctx, tx, th, "a1", agentrun.Actor{Kind: "lead", Name: "lead-1"}, "再查一下竞品", nil)
		return err
	})
	if err != nil {
		t.Fatalf("rework without a node: %v", err)
	}
	if r := rt.runOf(t, "a1"); r.Status != core.RunQueued {
		t.Fatalf("rework without a node: %s", r.Status)
	}
	n2 := w.connect(rt.token, nodetest.Options{Epoch: "e-back", Features: runFeatures})
	reopened, _ := waitOpen(t, n2, `"name":"a1"`)
	if reopened.FirstMessage == nil || !strings.Contains(reopened.FirstMessage.Text, "这是一次重开") ||
		!strings.Contains(reopened.FirstMessage.Text, "再查一下竞品") {
		t.Fatalf("reopened with %+v", reopened.FirstMessage)
	}
}

// TestRunCrashKeepsHeldMessage: a message held while the run's turn ran survives a crash of its
// session: the session reopens with the resume note, and the end of that turn sends the held
// message instead of handing the run in.
func TestRunCrashKeepsHeldMessage(t *testing.T) {
	rt := startRunTeam(t)
	run, a1, open := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "长任务", ReadOnly: true})
	rt.deliver(t, run, "中途补充的要求")
	expectHeld(t, rt.n, "中途补充的要求")
	gen := protocol.OpenGen(a1.gen)
	a1.send(protocol.TypeSessionState, protocol.SessionState{SessionID: open.SessionID, OpenGen: &gen, State: "crashed"})
	reopen, _ := waitOpen(t, rt.n, `"session_id":"`+a1.session+`"`)
	if reopen.FirstMessage == nil || !strings.Contains(reopen.FirstMessage.Text, "你上一个回合被打断了") {
		t.Fatalf("reopened with %+v", reopen.FirstMessage)
	}
	if r := rt.runOf(t, "a1"); r.Status != core.RunRunning || r.Attempts != 1 {
		t.Fatalf("after the crash: %s attempts %d", r.Status, r.Attempts)
	}
	a1.gen = int(reopen.OpenGen)
	a1.opened(reopen)
	a1.event("turn_started", func(ev *protocol.SessionEvent) {
		ev.TriggerMsgIds, ev.Tools = []protocol.MsgID{reopen.FirstMessage.MsgID}, openTools(reopen)
	})
	a1.turnEnded(1000, 200000) // its end sends the held message, which starts the next turn
	a1.expectSend("中途补充的要求")
	if r := rt.runOf(t, "a1"); r.Status != core.RunRunning {
		t.Fatalf("handed in with a held message pending: %s", r.Status)
	}
}

// TestRunMovesNodeOnQuota: a run whose node ran out of quota reopens on another node; the run row
// follows it there, and its hand-in pushes from the new node with the sha that node reported.
func TestRunMovesNodeOnQuota(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	run, a1, _ := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "改代码"})
	if run.NodeID == nil || *run.NodeID != rt.nodeID {
		t.Fatalf("spawned on %v", run.NodeID)
	}
	var other nodeCreated
	rt.b.must(201, "POST", "/api/nodes", map[string]string{"name": "other"}, &other)
	n2 := w.connect(other.Token, nodetest.Options{Features: runFeatures})
	rateLimited(a1, 3*time.Hour)

	moved, open := expectOpen(t, w, n2, "a1")
	preparedBranch(t, w, n2, "threads/1/agent/a1")
	if open.FirstMessage == nil || !strings.Contains(open.FirstMessage.Text, "上次做到一半") {
		t.Fatalf("moved with %+v", open.FirstMessage)
	}
	r := rt.runOf(t, "a1")
	if r.NodeID == nil || *r.NodeID != other.Node.ID || r.SessionID == nil || *r.SessionID != moved.session || r.Status != core.RunRunning {
		t.Fatalf("run row after the move: node %v session %v status %s", r.NodeID, r.SessionID, r.Status)
	}

	moved.mustCall("report_result", map[string]any{"summary": "在新节点改好了"})
	runTurn(t, moved, open, open.FirstMessage.MsgID)
	ctx, cancel := w.waitCtx()
	defer cancel()
	f, err := n2.Wait(ctx, protocol.TypeGitPush, nil)
	if err != nil {
		t.Fatal(err)
	}
	var p protocol.GitPush
	if err := f.Decode(&p); err != nil {
		t.Fatal(err)
	}
	sha := "beef000123456789"
	if _, err := n2.Send(ctx, protocol.TypeGitResult, protocol.GitResult{JobID: p.JobID, Ok: true, HeadSHA: &sha}); err != nil {
		t.Fatal(err)
	}
	rt.lead.expectSend("[Agent a1 · completed] 在新节点改好了")
	var res protocol.AgentResult
	if err := json.Unmarshal(rt.runOf(t, "a1").Result, &res); err != nil || res.Commits["o/r"] != sha {
		t.Fatalf("commits %v %v", res.Commits, err)
	}
}

// TestRunResendKeepsTurnsSerial: a send to a run that the restarted daemon lost (acked, never
// delivered) is queued again at the session's idle report and marks the session in a turn, so a
// delivery meanwhile is held instead of going out alongside it.
func TestRunResendKeepsTurnsSerial(t *testing.T) {
	rt := startRunTeam(t)
	ctx, pool := rt.w.ctx, rt.w.e.Core.Pool
	run, a1, open := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "长任务", ReadOnly: true})
	rt.deliver(t, run, "补充一")
	expectHeld(t, rt.n, "补充一")
	a1.event("turn_started", func(ev *protocol.SessionEvent) {
		ev.TriggerMsgIds, ev.Tools = []protocol.MsgID{open.FirstMessage.MsgID}, openTools(open)
	})
	a1.turnEnded(1000, 200000) // sends the held message; the daemon restarts before delivering it
	lost, _ := waitSend(t, rt.n, "补充一")
	if _, err := store.Exec(ctx, pool, `UPDATE at_node_commands SET status = 'acked', acked_at = now() - interval '2 minutes'
		WHERE idem_key = $1`, "session.send:"+string(lost.MsgID)); err != nil {
		t.Fatal(err)
	}
	a1.send(protocol.TypeSessionsReport, protocol.SessionsReport{Sessions: []protocol.SessionReportItem{
		{SessionID: open.SessionID, OpenGen: protocol.OpenGen(a1.gen), State: "parked", Kind: "claude"}}})
	if s, _ := waitSend(t, rt.n, "补充一"); s.MsgID != lost.MsgID {
		t.Fatalf("resent %s, want %s", s.MsgID, lost.MsgID)
	}
	var inTurn bool
	if err := store.QueryRow(ctx, pool, `SELECT in_turn FROM at_agent_sessions WHERE id = $1`, string(open.SessionID)).Scan(&inTurn); err != nil || !inTurn {
		t.Fatalf("in_turn after the resend: %v %v", inTurn, err)
	}
	rt.deliver(t, run, "补充二")
	expectHeld(t, rt.n, "补充二")
}
