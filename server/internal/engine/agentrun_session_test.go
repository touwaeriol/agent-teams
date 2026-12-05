package engine_test

import (
	"context"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// runTeam is a project with one repository, a node whose daemon pushes run branches and a
// thread whose lead is open: what sub-agent runs need.
type runTeam struct {
	w         *world
	n         *nodetest.Node
	token     string
	projectID string
	userID    string
	thread    core.ThreadView
	lead      *fakeAgent
}

var runFeatures = []string{"sessions", "git_worktree", "cred_helper", "file_download", orchestrator.FeatureAgentRuns}

func startRunTeam(t *testing.T) *runTeam {
	t.Helper()
	_, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	b := w.signUp("runs@example.com")
	rt := &runTeam{w: w}
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	rt.token = node.Token
	b.must(200, "GET", "/api/roles", nil, nil)
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "web", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	rt.projectID = project.ID
	rt.n = w.connect(node.Token, nodetest.Options{Features: runFeatures})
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
	w := rt.w
	dev, err := core.ProjectMemberByName(w.ctx, w.e.Core.Pool, rt.projectID, "dev-1")
	if err != nil {
		t.Fatal(err)
	}
	var run core.AgentRun
	err = w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		if run, err = core.InsertAgentRun(w.ctx, tx, core.NewAgentRun{ThreadID: rt.thread.ID, ProjectID: rt.projectID, UserID: rt.userID,
			DefKind: core.RunDefRole, DefName: "dev", Spec: core.RunSpec{Role: dev.Spec, Runtime: dev.Runtime}, Instruction: brief,
			BranchPrefix: "thread/1/agent/"}); err != nil {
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
// to one never reaches the other, one sent while a run's turn runs waits for SendQueuedRun; the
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

	rt.deliver(t, a1, "给 a1 的消息")
	send := s1.expectSend("给 a1 的消息")
	if string(send.SessionID) != s1.session {
		t.Fatalf("a1's message went to %s", send.SessionID)
	}
	s2.event("turn_started", func(ev *protocol.SessionEvent) {
		ev.TriggerMsgIds, ev.Tools = []protocol.MsgID{open2.FirstMessage.MsgID}, openTools(open2)
	})
	eventually(t, "a2 in a turn", func() bool {
		s, err := core.SessionByID(w.ctx, w.e.Core.Pool, s2.session)
		return err == nil && s.InTurn
	})
	rt.deliver(t, a2, "排队给 a2")
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	if f, err := rt.n.Wait(ctx, protocol.TypeSessionSend, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), "排队给 a2") }); err == nil {
		t.Fatalf("sent while the run's turn runs: %s", f.Body)
	}
	cancel()
	var sent bool
	if err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		var err error
		sent, err = w.e.Orch.SendQueuedRun(w.ctx, tx, a2)
		return err
	}); err != nil || !sent {
		t.Fatalf("send queued %v %v", sent, err)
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
}

// TestRunSessionResumesAfterRestart: a daemon restart that lost a run's session (not in its
// sessions.report) reopens it in place with resume and the message it never got; when the
// transcript is lost as well, the run is handed off to a fresh session with its instruction.
func TestRunSessionResumesAfterRestart(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	_, s1, _ := rt.spawn(t, "做 a1 的事")
	preparedBranch(t, w, rt.n, "threads/1/agent/a1")
	run, err := core.AgentRunByHandle(w.ctx, w.e.Core.Pool, rt.userID, rt.thread.ID, "a1")
	if err != nil {
		t.Fatal(err)
	}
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
