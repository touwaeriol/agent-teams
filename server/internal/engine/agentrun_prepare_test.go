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
)

const missingSHA = "0123456789abcdef0123456789abcdef01234567"

// spawnUnprepared spawns a run based on a commit through the run engine and takes its
// session.open and git.prepare, answering neither.
func (rt *runTeam) spawnUnprepared(t *testing.T) (*fakeAgent, protocol.GitPrepare) {
	t.Helper()
	w := rt.w
	base := missingSHA
	err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		th, err := core.ThreadByID(w.ctx, tx, rt.thread.ID)
		if err != nil {
			return err
		}
		lead, err := core.Lead(w.ctx, tx, th.ID)
		if err != nil {
			return err
		}
		_, err = w.e.Runs.Spawn(w.ctx, tx, th, lead, protocol.SpawnAgentInput{Agent: "dev", TimeoutMin: 60, Instruction: "改代码",
			Repos: []protocol.SpawnAgentInputReposElem{{Repo: "o/r", Base: &base}}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	open, _ := waitOpen(t, rt.n, `"name":"a1"`)
	return &fakeAgent{t: t, w: w, node: rt.n, session: string(open.SessionID), gen: int(open.OpenGen)}, rt.takePrepare(t)
}

func (rt *runTeam) takePrepare(t *testing.T) protocol.GitPrepare {
	t.Helper()
	ctx, cancel := rt.w.waitCtx()
	defer cancel()
	f, err := rt.n.Wait(ctx, protocol.TypeGitPrepare, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), "threads/1/agent/a1") })
	if err != nil {
		t.Fatal(err)
	}
	var p protocol.GitPrepare
	if err := f.Decode(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

// baseMissing answers a git.prepare the way a node without the base does.
func baseMissing(a *fakeAgent, p protocol.GitPrepare) {
	a.t.Helper()
	code, msg := protocol.GitResultErrorCode("base_missing"), "start point not found"
	a.send(protocol.TypeGitResult, protocol.GitResult{JobID: p.JobID, Ok: false, ErrorCode: &code, Error: &msg})
}

// openFails reports what a daemon does about a session whose prepare failed.
func openFails(a *fakeAgent) {
	a.t.Helper()
	a.event("error", func(ev *protocol.SessionEvent) {
		code := protocol.SessionEventCode("spawn_failed")
		ev.Code, ev.Message, ev.Fatal = &code, new("prepare g_1 failed"), new(true)
	})
	gen := protocol.OpenGen(a.gen)
	a.send(protocol.TypeSessionState, protocol.SessionState{SessionID: protocol.SessionID(a.session), OpenGen: &gen, State: "crashed", Detail: new("prepare g_1 failed")})
}

// threadErrors are the error messages in the thread's conversation.
func (rt *runTeam) threadErrors(t *testing.T) []string {
	t.Helper()
	var out []string
	if err := rt.w.e.Core.Pool.Gorm(rt.w.ctx).Table("at_messages").Where("conversation_id = ? AND role = 'error'", rt.thread.ID).
		Order("id").Pluck("content", &out).Error; err != nil {
		t.Fatal(err)
	}
	return out
}

func (rt *runTeam) resultOf(t *testing.T, handle string) string {
	t.Helper()
	var res protocol.AgentResult
	if err := json.Unmarshal(rt.runOf(t, handle).Result, &res); err != nil || res.Summary == nil {
		t.Fatalf("result %s: %v", rt.runOf(t, handle).Result, err)
	}
	return *res.Summary
}

func (rt *runTeam) messageRun(handle, text string) error {
	w := rt.w
	return w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		th, err := core.ThreadByID(w.ctx, tx, rt.thread.ID)
		if err == nil {
			_, err = w.e.Runs.Message(w.ctx, tx, th, handle, agentrun.Actor{Kind: "lead", Name: "lead-1"}, text, nil)
		}
		return err
	})
}

func forRun(f nodetest.Frame) bool { return strings.Contains(string(f.Body), `"name":"a1"`) }

// TestUnpreparedRunFailsAtOnce: a run whose worktree cannot be prepared fails at once with the
// reason, its session closed: no resume, no salvage push, one error in the thread whatever the
// node still reports, and a message to it is refused as for any failed run.
func TestUnpreparedRunFailsAtOnce(t *testing.T) {
	rt := startRunTeam(t)
	a1, p := rt.spawnUnprepared(t)
	if p.Base == nil || *p.Base != missingSHA {
		t.Fatalf("prepare base %v", p.Base)
	}
	baseMissing(a1, p)
	r := rt.runOf(t, "a1")
	if r.Status != core.RunFailed || r.ErrorKind != "agent_failed" || r.Attempts != 0 {
		t.Fatalf("run %s %q attempts %d", r.Status, r.ErrorKind, r.Attempts)
	}
	sum := rt.resultOf(t, "a1")
	if !strings.Contains(sum, missingSHA) || !strings.Contains(sum, "o/r") || !strings.Contains(sum, "spawn_agent") ||
		strings.Contains(sum, "项目设置") || strings.Contains(sum, "保底推送") {
		t.Fatalf("summary %q", sum)
	}
	if s := sessionOf(t, rt.w, a1.session); s.State != "closed" {
		t.Fatalf("session %s", s.State)
	}
	openFails(a1)
	if errs := rt.threadErrors(t); len(errs) != 1 || errs[0] != sum {
		t.Fatalf("thread errors %q", errs)
	}
	var resumed int64
	if err := rt.w.e.Core.Pool.Gorm(rt.w.ctx).Table("at_messages").Where("meta->>'run_id' = ? AND content LIKE '%会话已经恢复%'", r.ID).Count(&resumed).Error; err != nil || resumed != 0 {
		t.Fatalf("%d resume notes %v", resumed, err)
	}
	rt.lead.expectSend("[Agent a1 · failed] agent_failed： 准备 a1 的工作目录失败")
	if err := rt.messageRun("a1", "再试一次"); !errors.Is(err, agentrun.ErrFinal) {
		t.Fatalf("message to a failed run: %v", err)
	}
	expectNone(t, rt.n, protocol.TypeSessionOpen, 500*time.Millisecond, forRun)
	expectNone(t, rt.n, protocol.TypeGitPush, 100*time.Millisecond, nil)
}

// TestUnpreparedRunCrashFirst: the crash that overtakes the git.result reopens the run once; the
// late failure then ends it, and the second attempt's own reports change nothing.
func TestUnpreparedRunCrashFirst(t *testing.T) {
	rt := startRunTeam(t)
	a1, p1 := rt.spawnUnprepared(t)
	openFails(a1)
	open, _ := waitOpen(t, rt.n, `"name":"a1"`)
	p2 := rt.takePrepare(t)
	baseMissing(a1, p1)
	r := rt.runOf(t, "a1")
	if r.Status != core.RunFailed || r.ErrorKind != "agent_failed" {
		t.Fatalf("run %s %q", r.Status, r.ErrorKind)
	}
	sum, before := rt.resultOf(t, "a1"), len(rt.threadErrors(t))
	if strings.Contains(sum, "保底推送") {
		t.Fatalf("salvaged a worktree that never was: %q", sum)
	}
	a1.gen = int(open.OpenGen)
	baseMissing(a1, p2)
	openFails(a1)
	after := rt.runOf(t, "a1")
	if after.Status != core.RunFailed || !after.FinishedAt.Equal(*r.FinishedAt) || rt.resultOf(t, "a1") != sum || len(rt.threadErrors(t)) != before {
		t.Fatalf("ended run changed: %+v errors %q", after, rt.threadErrors(t))
	}
}

// TestReopenedRunUnpreparedIsSalvaged: a run that already worked on the node and cannot be
// prepared again fails too, but its worktree is there: it is pushed once more.
func TestReopenedRunUnpreparedIsSalvaged(t *testing.T) {
	rt := startRunTeam(t)
	_, a1, _ := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "改代码"})
	crash(a1)
	waitOpen(t, rt.n, `"name":"a1"`)
	baseMissing(a1, rt.takePrepare(t))
	rt.salvagePush(t, "a1")
	if sum := rt.resultOf(t, "a1"); !strings.Contains(sum, "准备 a1 的工作目录失败") || !strings.Contains(sum, "保底推送") {
		t.Fatalf("summary %q", sum)
	}
}

func crash(a *fakeAgent) {
	a.t.Helper()
	gen := protocol.OpenGen(a.gen)
	a.send(protocol.TypeSessionState, protocol.SessionState{SessionID: protocol.SessionID(a.session), OpenGen: &gen, State: "crashed"})
}

// reconnect restarts the daemon: the node comes back with only the lead's session.
func (rt *runTeam) reconnect(t *testing.T) {
	t.Helper()
	rt.n.Close()
	eventually(t, "node offline", func() bool { return !rt.w.e.Gateway.Online(rt.nodeID) })
	rt.n = rt.w.connect(rt.token, nodetest.Options{Epoch: "e-restarted", Features: runFeatures})
	rt.lead.node = rt.n
	rt.lead.send(protocol.TypeSessionsReport, protocol.SessionsReport{Sessions: []protocol.SessionReportItem{
		{SessionID: protocol.SessionID(rt.lead.session), OpenGen: protocol.OpenGen(rt.lead.gen), State: "parked", Kind: "claude"}}})
}

// TestCrashedSessionOfEndedRunStaysDown: a node coming back does not reopen the crashed session of
// a run that ended (failed or completed); a message to the completed one still does. The crashed
// session of a running run is reopened as before.
func TestCrashedSessionOfEndedRunStaysDown(t *testing.T) {
	for _, status := range []string{core.RunFailed, core.RunCompleted, core.RunRunning} {
		t.Run(status, func(t *testing.T) {
			rt := startRunTeam(t)
			w := rt.w
			run, a1, _ := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "调研", ReadOnly: true})
			// As left in the database by a crash the platform did not (or could not) act on.
			if err := w.e.Core.Pool.Gorm(w.ctx).Exec(`UPDATE at_agent_runs SET status = ?, finished_at = CASE WHEN ? = 'running' THEN NULL ELSE now() END,
				delivered_at = now() WHERE id = ?`, status, status, run.ID).Error; err != nil {
				t.Fatal(err)
			}
			if err := w.e.Core.Pool.Gorm(w.ctx).Exec(`UPDATE at_agent_sessions SET state = 'crashed', in_turn = false WHERE id = ?`, a1.session).Error; err != nil {
				t.Fatal(err)
			}
			rt.reconnect(t)
			if status == core.RunRunning {
				waitOpen(t, rt.n, a1.session)
				return
			}
			expectNone(t, rt.n, protocol.TypeSessionOpen, 700*time.Millisecond, forRun)
			if s := sessionOf(t, w, a1.session); s.State != "crashed" || s.OpenGen != a1.gen {
				t.Fatalf("session %s gen %d", s.State, s.OpenGen)
			}
			if status != core.RunCompleted {
				return
			}
			if err := rt.messageRun("a1", "补一点"); err != nil {
				t.Fatal(err)
			}
			if open, _ := waitOpen(t, rt.n, a1.session); open.Resume == nil || open.FirstMessage == nil || !strings.Contains(open.FirstMessage.Text, "补一点") {
				t.Fatalf("reopened with %+v", open.FirstMessage)
			}
		})
	}
}
