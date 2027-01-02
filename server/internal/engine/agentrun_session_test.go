package engine_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// runTeam is a project with one repository, a node whose daemon pushes run branches and a
// thread whose lead is open: what sub-agent runs need.
type runTeam struct {
	w         *world
	b         *browser
	nodeID    string
	n         *nodetest.Node
	token     string
	projectID string
	userID    string
	thread    core.ThreadView
	lead      *fakeAgent
	gh        *fakeGitHub
}

var runFeatures = []string{"sessions", "git_worktree", "cred_helper", "file_download", orchestrator.FeatureAgentRuns}

func startRunTeam(t *testing.T) *runTeam {
	t.Helper()
	return startRunTeamWith(t, runFeatures, nil)
}

// startRunTeamWith is startRunTeam with the node's hello.features and a tune of the engine.
func startRunTeamWith(t *testing.T, features []string, tune func(*engine.Engine)) *runTeam {
	t.Helper()
	gh, ghSrv := newFakeGitHub(t)
	w := newWorldWith(t, ghSrv, tune)
	b := w.signUp("runs@example.com")
	rt := &runTeam{w: w, b: b, gh: gh}
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	rt.token, rt.nodeID = node.Token, node.Node.ID
	b.must(200, "GET", "/api/roles", nil, nil)
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "web", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	rt.projectID = project.ID
	rt.n = w.connect(node.Token, nodetest.Options{Features: features})
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Runs", "brief": "子代理"}, &rt.thread)
	rt.lead, _ = expectOpen(t, w, rt.n, "lead-1")
	answerPrepares(t, w, rt.n)
	if err := store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT user_id FROM at_projects WHERE id = $1`, project.ID).Scan(&rt.userID); err != nil {
		t.Fatal(err)
	}
	return rt
}

// spawn inserts a run of the dev role and opens its session with the brief, as the run engine does.
func (rt *runTeam) spawn(t *testing.T, brief string) (core.AgentRun, *fakeAgent, protocol.SessionOpen) {
	t.Helper()
	return rt.spawnRun(t, brief, false)
}

func (rt *runTeam) spawnRun(t *testing.T, brief string, readOnly bool) (core.AgentRun, *fakeAgent, protocol.SessionOpen) {
	t.Helper()
	w := rt.w
	roles, err := w.e.Orch.MemberRoles(w.ctx, w.e.Core.Pool, core.Thread{ProjectID: rt.projectID})
	if err != nil {
		t.Fatal(err)
	}
	dev := roles[slices.IndexFunc(roles, func(r store.Role) bool { return r.Role == "dev" })]
	var run core.AgentRun
	err = w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		if err := core.LockProject(w.ctx, tx, rt.projectID); err != nil { // as Spawn does
			return err
		}
		if run, err = core.InsertAgentRun(w.ctx, tx, core.NewAgentRun{ThreadID: rt.thread.ID, ProjectID: rt.projectID, UserID: rt.userID,
			DefKind: core.RunDefRole, DefName: "dev", Spec: core.RunSpec{Role: dev, Runtime: dev.Runtime}, Instruction: brief,
			ReadOnly: readOnly, BranchPrefix: "thread/1/agent/"}); err != nil {
			return err
		}
		_, err := w.e.Orch.OpenRunSession(w.ctx, tx, run, orchestrator.Delivery{Text: brief})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	agent, open := expectOpen(t, w, rt.n, run.Handle)
	agent.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: open.SessionID, MsgID: open.FirstMessage.MsgID})
	return run, agent, open
}

// markRunning moves a run spawn left queued to running, as the run engine's start does: a queued
// run would be started again (with its brief) by the next Kick, e.g. a node coming online.
func (rt *runTeam) markRunning(t *testing.T, run core.AgentRun) core.AgentRun {
	t.Helper()
	err := rt.w.e.Core.InTx(rt.w.ctx, func(tx *core.Tx) error {
		var err error
		for _, to := range []string{core.RunStarting, core.RunRunning} {
			if run, err = core.SetAgentRunStatus(rt.w.ctx, tx, run, to, core.RunChange{}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func (rt *runTeam) deliver(t *testing.T, run core.AgentRun, text string) {
	t.Helper()
	err := rt.w.e.Core.InTx(rt.w.ctx, func(tx *core.Tx) error {
		_, err := rt.w.e.Orch.DeliverToRun(rt.w.ctx, tx, run, orchestrator.Delivery{Text: text})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// flush is the run engine's FlushRun at a turn end.
func (rt *runTeam) flush(t *testing.T, run core.AgentRun) bool {
	t.Helper()
	var sent bool
	if err := rt.w.e.Core.InTx(rt.w.ctx, func(tx *core.Tx) error {
		var err error
		sent, err = rt.w.e.Orch.FlushRun(rt.w.ctx, tx, run)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return sent
}

// runTurn reports a whole turn of the run's session (started by msgID) and waits until the
// console saw it end.
func runTurn(t *testing.T, a *fakeAgent, open protocol.SessionOpen, msgID protocol.MsgID) {
	t.Helper()
	a.event("turn_started", func(ev *protocol.SessionEvent) {
		ev.TriggerMsgIds, ev.Tools = []protocol.MsgID{msgID}, openTools(open)
	})
	a.turnEnded(1000, 200000)
	eventually(t, a.session+" turn ended", func() bool { return !sessionOf(t, a.w, a.session).InTurn })
}

// expectHeld fails when a session.send carrying needle goes out soon.
func expectHeld(t *testing.T, n *nodetest.Node, needle string) {
	t.Helper()
	expectNone(t, n, protocol.TypeSessionSend, 700*time.Millisecond, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), needle) })
}

// preparedBranch waits for the git.prepare of a worktree and answers it.
func preparedBranch(t *testing.T, w *world, n *nodetest.Node, cwd string) protocol.GitPrepare {
	t.Helper()
	ctx, cancel := w.waitCtx()
	defer cancel()
	f, err := n.Wait(ctx, protocol.TypeGitPrepare, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), cwd) })
	if err != nil {
		t.Fatal(err)
	}
	var p protocol.GitPrepare
	_ = f.Decode(&p)
	head := "sha-prep"
	if _, err := n.Send(ctx, protocol.TypeGitResult, protocol.GitResult{JobID: p.JobID, Ok: true, HeadSHA: &head}); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestTwoRunsOfOneDefinition: two runs of the dev role run side by side, each in its own session,
// worktree and branch (thread/<no>/agent/a<n>), as a member with the run's tools only; a message
// to one never reaches the other, one sent while a run's turn runs waits for FlushRun; the
// run's session gets the project's git credentials for its repositories only.
func TestTwoRunsOfOneDefinition(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	a1, s1, open1 := rt.spawn(t, "做 a1 的事")
	p1 := preparedBranch(t, w, rt.n, "threads/1/agent/a1")
	a2, s2, open2 := rt.spawn(t, "做 a2 的事")
	p2 := preparedBranch(t, w, rt.n, "threads/1/agent/a2")
	if a1.Handle != "a1" || a2.Handle != "a2" || s1.session == s2.session {
		t.Fatalf("runs %s %s sessions %s %s", a1.Handle, a2.Handle, s1.session, s2.session)
	}
	if p1.Branch != "thread/1/agent/a1" || p2.Branch != "thread/1/agent/a2" || !strings.HasSuffix(string(open1.Cwd), "threads/1/agent/a1") {
		t.Fatalf("worktrees %s %s cwd %s", p1.Branch, p2.Branch, open1.Cwd)
	}
	if open1.FirstMessage == nil || !strings.Contains(open1.FirstMessage.Text, "做 a1 的事") || open1.Employee.Tier != "member" || open1.Employee.Name != "a1" {
		t.Fatalf("open %+v first %+v", open1.Employee, open1.FirstMessage)
	}
	tools := map[string]bool{}
	for _, p := range open2.PlatformTools {
		tools[p.Name] = true
	}
	if !tools["report_result"] || !tools["push_branch"] || tools["complete_task"] || tools["spawn_agent"] || tools["send_message"] {
		t.Fatalf("run tools %v", tools)
	}
	for _, r := range []core.AgentRun{a1, a2} {
		got, err := core.AgentRunByID(w.ctx, w.e.Core.Pool, rt.userID, r.ID)
		if err != nil || got.SessionID == nil || got.NodeID == nil {
			t.Fatalf("run place %+v %v", got, err)
		}
	}

	// Serial deliveries: the brief's turn has not even started, the message waits for its end;
	// the one FlushRun sends starts a turn, so the next waits too.
	rt.deliver(t, a1, "给 a1 的消息")
	expectHeld(t, rt.n, "给 a1 的消息")
	runTurn(t, s1, open1, open1.FirstMessage.MsgID)
	if !rt.flush(t, a1) {
		t.Fatal("nothing held for a1")
	}
	send := s1.expectSend("给 a1 的消息")
	if string(send.SessionID) != s1.session {
		t.Fatalf("a1's message went to %s", send.SessionID)
	}
	rt.deliver(t, a1, "紧接着给 a1")
	expectHeld(t, rt.n, "紧接着给 a1")
	s2.event("turn_started", func(ev *protocol.SessionEvent) {
		ev.TriggerMsgIds, ev.Tools = []protocol.MsgID{open2.FirstMessage.MsgID}, openTools(open2)
	})
	eventually(t, "a2 in a turn", func() bool {
		s, err := core.SessionByID(w.ctx, w.e.Core.Pool, s2.session)
		return err == nil && s.InTurn
	})
	rt.deliver(t, a2, "排队给 a2")
	expectHeld(t, rt.n, "排队给 a2")
	if !rt.flush(t, a2) {
		t.Fatal("nothing held for a2")
	}
	if got := s2.expectSend("排队给 a2"); string(got.SessionID) != s2.session {
		t.Fatalf("queued message went to %s", got.SessionID)
	}

	sid := protocol.SessionID(s1.session)
	ok := credential(t, w, rt.n, protocol.CredRequest{ReqID: "rc1", SessionID: &sid, Host: "github.com", Path: "o/r.git", Purpose: "push"})
	if !ok.Ok || ok.Password == nil || *ok.Password != "ghp_good" {
		t.Fatalf("run session credential %+v", ok)
	}
	if foreign := credential(t, w, rt.n, protocol.CredRequest{ReqID: "rc2", SessionID: &sid, Host: "github.com", Path: "evil/repo.git", Purpose: "push"}); foreign.Ok {
		t.Fatal("run session got a token for a foreign repository")
	}

	// A read-only run checks out its own local branch but never pushes it.
	a3, s3, _ := rt.spawnRun(t, "只读看看", true)
	if p3 := preparedBranch(t, w, rt.n, "threads/1/agent/a3"); p3.Branch != "thread/1/agent/a3" || a3.Branch != "" {
		t.Fatalf("read-only worktree %s run branch %q", p3.Branch, a3.Branch)
	}
	if res := s3.call("push_branch", map[string]any{}); res.Ok || !strings.Contains(text(res), "read-only") {
		t.Fatalf("read-only push %+v", res)
	}
}

// TestRunSessionResumesAfterRestart: a daemon restart that lost a run's session (not in its
// sessions.report) reopens it in place with resume and the message it never got; when the
// transcript is lost as well, the run is handed off to a fresh session with its instruction.
func TestRunSessionResumesAfterRestart(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	_, s1, open1 := rt.spawn(t, "做 a1 的事")
	preparedBranch(t, w, rt.n, "threads/1/agent/a1")
	run, err := core.AgentRunByHandle(w.ctx, w.e.Core.Pool, rt.userID, rt.thread.ID, "a1")
	if err != nil {
		t.Fatal(err)
	}
	runTurn(t, s1, open1, open1.FirstMessage.MsgID)
	rt.deliver(t, run, "重启前的消息")
	send, _ := waitSend(t, rt.n, "重启前的消息") // acknowledged by the transport, never reported delivered
	eventually(t, "send acked", func() bool {
		var status string
		_ = store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT status FROM at_node_commands WHERE type = 'session.send'
			AND body->>'msg_id' = $1`, string(send.MsgID)).Scan(&status)
		return status == "acked"
	})
	rt.n.Close()
	n2 := w.connect(rt.token, nodetest.Options{Epoch: "e-restarted", Features: runFeatures})
	items := []protocol.SessionReportItem{{SessionID: protocol.SessionID(rt.lead.session), OpenGen: protocol.OpenGen(rt.lead.gen), State: "parked", Kind: "claude"}}
	if _, err := n2.Send(w.ctx, protocol.TypeSessionsReport, protocol.SessionsReport{Sessions: items}); err != nil {
		t.Fatal(err)
	}
	open, _ := waitOpen(t, n2, `"session_id":"`+s1.session+`"`)
	if open.Resume == nil || open.FirstMessage == nil || open.FirstMessage.MsgID != send.MsgID ||
		!strings.Contains(open.FirstMessage.Text, "重启前的消息") || open.Employee.Name != "a1" {
		t.Fatalf("reopen %+v first %+v", open.Resume, open.FirstMessage)
	}

	// The transcript is gone too (resume_failed): a fresh session of the run, its first message
	// the original instruction told to check the branch first, then what was on its way.
	failed, reason := true, "transcript not found"
	reopened := &fakeAgent{t: t, w: w, node: n2, session: s1.session, gen: int(open.OpenGen)}
	reopened.send(protocol.TypeSessionOpened, protocol.SessionOpened{SessionID: open.SessionID, OpenGen: open.OpenGen, ResumeFailed: &failed, Error: &reason})
	fresh, _ := waitOpen(t, n2, `"name":"a1"`)
	if fresh.SessionID == open.SessionID || fresh.Resume != nil || fresh.FirstMessage == nil ||
		!strings.Contains(fresh.FirstMessage.Text, "上次做到一半") || !strings.Contains(fresh.FirstMessage.Text, "做 a1 的事") ||
		!strings.Contains(fresh.FirstMessage.Text, "重启前的消息") {
		t.Fatalf("hand-off %s resume %+v first %+v", fresh.SessionID, fresh.Resume, fresh.FirstMessage)
	}
	if got, _ := core.AgentRunByID(w.ctx, w.e.Core.Pool, rt.userID, run.ID); got.SessionID == nil || *got.SessionID != string(fresh.SessionID) {
		t.Fatalf("run not on its new session: %+v", got.SessionID)
	}
}

// TestRunSessionMovesWithRecap: a run whose closed session's node is gone reopens on another
// node at once with its instruction recap and the new message, not with a resume that could
// only fail there.
func TestRunSessionMovesWithRecap(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	run, s1, open1 := rt.spawn(t, "做 a1 的事")
	preparedBranch(t, w, rt.n, "threads/1/agent/a1")
	runTurn(t, s1, open1, open1.FirstMessage.MsgID)
	rt.markRunning(t, run) // n2 coming online kicks the queue: a queued run would restart with its brief
	s1.send(protocol.TypeSessionOpened, protocol.SessionOpened{SessionID: open1.SessionID, OpenGen: open1.OpenGen,
		SDKSessionID: ptr("sdk-a1")})
	eventually(t, "sdk session recorded", func() bool { return sessionOf(t, w, s1.session).SDKSessionID != nil })
	closeSessionNow(t, w, s1.session)
	var other nodeCreated
	rt.b.must(201, "POST", "/api/nodes", map[string]string{"name": "other"}, &other)
	n2 := w.connect(other.Token, nodetest.Options{Features: runFeatures})
	rt.n.Close()
	eventually(t, "first node offline", func() bool { return !w.e.Gateway.Online(rt.nodeID) })
	run, _ = core.AgentRunByID(w.ctx, w.e.Core.Pool, rt.userID, run.ID)
	rt.deliver(t, run, "换节点后的消息")
	open, _ := waitOpen(t, n2, `"name":"a1"`)
	if open.Resume != nil || open.FirstMessage == nil || !strings.Contains(open.FirstMessage.Text, "上次做到一半") ||
		!strings.Contains(open.FirstMessage.Text, "做 a1 的事") || !strings.Contains(open.FirstMessage.Text, "换节点后的消息") {
		t.Fatalf("moved open resume %+v first %+v", open.Resume, open.FirstMessage)
	}
}

// openTools is the tool list a session of open reports at turn start (fakeAgent.opened's).
func openTools(open protocol.SessionOpen) []string {
	tools := []string{}
	for _, p := range open.PlatformTools {
		tools = append(tools, "mcp__platform__"+p.Name)
	}
	if open.Claude != nil {
		tools = append(tools, open.Claude.Tools...)
	}
	return tools
}

// TestRunStartsFromThreadBaseUntilBranchExists: a run based on the thread branch (spawn's default)
// starts from the thread's base while that branch is not created yet (it is created lazily, by
// the first merge_branch), and from the thread branch once it exists.
func TestRunStartsFromThreadBaseUntilBranchExists(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	th, err := core.ThreadByID(w.ctx, w.e.Core.Pool, rt.thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	roles, err := w.e.Orch.MemberRoles(w.ctx, w.e.Core.Pool, core.Thread{ProjectID: rt.projectID})
	if err != nil {
		t.Fatal(err)
	}
	dev := roles[slices.IndexFunc(roles, func(r store.Role) bool { return r.Role == "dev" })]
	open := func() core.AgentRun {
		var run core.AgentRun
		if err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
			if err := core.LockProject(w.ctx, tx, rt.projectID); err != nil { // as Spawn does
				return err
			}
			if run, err = core.InsertAgentRun(w.ctx, tx, core.NewAgentRun{ThreadID: th.ID, ProjectID: rt.projectID, UserID: rt.userID,
				DefKind: core.RunDefRole, DefName: "dev", Spec: core.RunSpec{Role: dev, Runtime: dev.Runtime}, Instruction: "做",
				Repos: []core.RunRepo{{Repo: "o/r", Base: th.Branch}}, BranchPrefix: "thread/1/agent/"}); err != nil {
				return err
			}
			_, err := w.e.Orch.OpenRunSession(w.ctx, tx, run, orchestrator.Delivery{Text: "做"})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return run
	}
	a1 := open()
	if p := preparedBranch(t, w, rt.n, "threads/1/agent/"+a1.Handle); p.Base == nil || *p.Base != "main" {
		t.Fatalf("a1 started from %v before the thread branch exists, want main", p.Base)
	}
	if err := core.MarkThreadBranch(w.ctx, w.e.Core.Pool, th.ID, "o/r", "main"); err != nil {
		t.Fatal(err)
	}
	a2 := open()
	if p := preparedBranch(t, w, rt.n, "threads/1/agent/"+a2.Handle); p.Base == nil || *p.Base != th.Branch {
		t.Fatalf("a2 started from %v once the thread branch exists, want %s", p.Base, th.Branch)
	}
}

// TestPausedRunHoldsMessages: a message to a run of a paused thread waits even when its turn has
// ended; Resume sends the resume note first and the held message goes out when that turn ends.
func TestPausedRunHoldsMessages(t *testing.T) {
	rt := startRunTeam(t)
	run, agent, open := rt.spawn(t, "改 README")
	run = rt.markRunning(t, run)
	rt.b.must(200, "PATCH", "/api/threads/"+rt.thread.ID, map[string]any{"status": "paused"}, nil)
	ctx, cancel := rt.w.waitCtx()
	defer cancel()
	if _, err := rt.n.Wait(ctx, protocol.TypeSessionInterrupt, func(f nodetest.Frame) bool {
		return agent.mine(f) && strings.Contains(string(f.Body), `"thread_paused"`)
	}); err != nil {
		t.Fatal("no thread_paused interrupt:", err)
	}
	runTurn(t, agent, open, open.FirstMessage.MsgID) // the cut turn ends

	rt.deliver(t, run, "暂停中的消息")
	expectHeld(t, rt.n, "暂停中的消息")

	rt.b.must(200, "PATCH", "/api/threads/"+rt.thread.ID, map[string]any{"status": "running"}, nil)
	resume := agent.expectSend("你上一个回合被打断了")
	expectHeld(t, rt.n, "暂停中的消息")
	agent.event("turn_started", func(ev *protocol.SessionEvent) {
		ev.TriggerMsgIds, ev.Tools = []protocol.MsgID{resume.MsgID}, openTools(open)
	})
	agent.turnEnded(1000, 200000) // FlushRun sends the held message as the next turn
	agent.expectSend("暂停中的消息")
}
