package toolsvc

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/agentrun"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
	"github.com/touwaeriol/agent-teams/server/internal/fanout"
	"github.com/touwaeriol/agent-teams/server/internal/kv"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/scheduler"
	"github.com/touwaeriol/agent-teams/server/internal/status"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// fakeRuns records the run engine calls of the tools.
type fakeRuns struct {
	calls  []string
	thread string
	report protocol.ReportResultInput
}

func (f *fakeRuns) note(format string, a ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, a...))
}

func (f *fakeRuns) Spawn(_ context.Context, _ *core.Tx, t core.Thread, lead core.Employee, in protocol.SpawnAgentInput) (protocol.SpawnAgentResult, error) {
	f.thread = t.ID
	f.note("spawn %s by %s", in.Agent, lead.Name)
	if in.Agent == "nobody" {
		return protocol.SpawnAgentResult{}, agentrun.ErrUnknownAgent
	}
	return protocol.SpawnAgentResult{Handle: "a1", Status: "running"}, nil
}

func (f *fakeRuns) Get(context.Context, core.DB, core.Thread, protocol.GetAgentInput) (protocol.GetAgentResult, error) {
	f.note("get")
	return protocol.GetAgentResult{Agents: []protocol.AgentListItem{{Handle: "a1", Status: "running"}}}, nil
}

func (f *fakeRuns) Message(_ context.Context, _ *core.Tx, _ core.Thread, handle string, by agentrun.Actor, text string, _ []core.AttachmentRef) (core.AgentRun, error) {
	f.note("message %s %s %s", handle, by.Kind, text)
	return core.AgentRun{Handle: handle, Status: "running"}, nil
}

func (f *fakeRuns) Cancel(_ context.Context, _ *core.Tx, _ core.Thread, handle string, _ agentrun.Actor, reason string) (core.AgentRun, error) {
	f.note("cancel %s %s", handle, reason)
	return core.AgentRun{}, agentrun.ErrFinal
}

func (f *fakeRuns) Wait(_ context.Context, _ *core.Tx, _ core.Thread, in protocol.WaitAgentsInput) (protocol.WaitAgentsResult, error) {
	f.note("wait %v", in.Handles)
	return protocol.WaitAgentsResult{Done: []protocol.AgentHandle{}, Waiting: in.Handles}, nil
}

func (f *fakeRuns) Blocker(context.Context, core.DB, core.Thread) (string, error) { return "", nil }

func (f *fakeRuns) Report(_ context.Context, _ *core.Tx, run core.AgentRun, in protocol.ReportResultInput) (protocol.ReportResultResult, error) {
	f.note("report %s", run.Handle)
	f.report = in
	return protocol.ReportResultResult{Ok: true}, nil
}

func (f *fakeRuns) Progress(_ context.Context, _ *core.Tx, run core.AgentRun, text string) error {
	f.note("progress %s %s", run.Handle, text)
	return nil
}

// agentsCase is a thread with its lead's session and one run's session (both closed: nothing is
// sent to a node, the stored result is what the test reads).
type agentsCase struct {
	ctx           context.Context
	pool          *store.Pool
	svc           *Service
	runs          *fakeRuns
	thread        core.Thread
	lead, run, ro string // session ids: lead, writing run a1, read-only run a2
	n             int
}

func newAgentsCase(t *testing.T) *agentsCase {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	log := slog.Default()
	cs := core.New(st.Pool, nil)
	se := status.New(cs, func(string) bool { return false }, log)
	hub := fanout.New(kv.NewMemory(), log)
	orch := orchestrator.New(cs, st, nil, se, nil, nil, log)
	sched := scheduler.New(cs, orch, se, hub, log)
	deliv := delivery.New(cs, orch, sched, nil, nil, hub, log)
	svc, err := New(cs, st, orch, sched, deliv, se, nil, log)
	if err != nil {
		t.Fatal(err)
	}
	c := &agentsCase{ctx: ctx, pool: st.Pool, svc: svc, runs: &fakeRuns{}}
	svc.Runs = c.runs
	if _, err := store.Exec(ctx, st.Pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'runs@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'one', 'h1')`); err != nil {
		t.Fatal(err)
	}
	leadRole := store.Role{Tier: "lead", Role: "lead", Title: "组长", Runtime: "claude", Count: 1}
	roles := []store.Role{leadRole, {Tier: "member", Role: "dev", Title: "dev", Runtime: "claude", Count: 1}}
	err = cs.InTx(ctx, func(tx *core.Tx) error {
		if _, err := core.EnsureStaff(ctx, tx, "p1", core.Staffing{Roles: roles, Nodes: []store.Node{{ID: "n1"}}, Hair: func(int) *string { return nil }}); err != nil {
			return err
		}
		var err error
		if c.thread, err = core.CreateThread(ctx, tx, core.NewThread{ProjectID: "p1", UserID: "u1", Title: "T", Roles: []store.Role{leadRole}}); err != nil {
			return err
		}
		if _, err = core.InstantiateThread(ctx, tx, c.thread, nil); err != nil {
			return err
		}
		lead, err := core.Lead(ctx, tx, c.thread.ID)
		if err != nil {
			return err
		}
		if c.lead, err = closedSession(ctx, tx, core.NewSession{EmployeeID: lead.ID, ThreadID: &c.thread.ID}); err != nil {
			return err
		}
		for _, ro := range []bool{false, true} {
			run, err := core.InsertAgentRun(ctx, tx, core.NewAgentRun{ThreadID: c.thread.ID, ProjectID: "p1", UserID: "u1", ParentID: lead.ID,
				DefKind: "role", DefName: "dev", Instruction: "x", ReadOnly: ro, Repos: []core.RunRepo{{Repo: "o/r"}},
				BranchPrefix: orchestrator.RunBranch(c.thread.No, "")})
			if err != nil {
				return err
			}
			id, err := closedSession(ctx, tx, core.NewSession{RunID: &run.ID, ThreadID: &c.thread.ID})
			if err != nil {
				return err
			}
			if ro {
				c.ro = id
			} else {
				c.run = id
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func closedSession(ctx context.Context, tx *core.Tx, n core.NewSession) (string, error) {
	n.NodeID, n.Runtime, n.Cwd, n.PermissionMode = "n1", "claude", "w", "default"
	s, err := core.InsertSession(ctx, tx, n)
	if err != nil {
		return "", err
	}
	return s.ID, core.CloseSession(ctx, tx, s.ID, "test")
}

// call runs a tool in a session and returns its stored outcome (waiting calls: status only).
func (c *agentsCase) call(t *testing.T, session, tool string, args any) (string, storedResult) {
	t.Helper()
	c.n++
	callID := fmt.Sprintf("tc_%d", c.n)
	raw, _ := json.Marshal(args)
	if err := c.svc.HandleCall(c.ctx, &protocol.ToolCall{CallID: protocol.CallID(callID), SessionID: protocol.SessionID(session),
		Tool: tool, Args: raw}); err != nil {
		t.Fatal(err)
	}
	var row struct {
		Status string
		Result []byte
	}
	if err := c.pool.Gorm(c.ctx).Table("at_tool_calls").Select("status, result").Where("session_id = ? AND call_id = ?", session, callID).
		Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	var res storedResult
	_ = json.Unmarshal(row.Result, &res)
	return row.Status, res
}

// TestLeadAgentTools: every lead has the six run tools; they reach the run engine with the
// call's thread and lead, its refusals come back as isError results, and wait_agents returns at
// once.
func TestLeadAgentTools(t *testing.T) {
	lead, err := protocol.PlatformTools(protocol.Tier("lead"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"spawn_agent", "get_agent", "message_agent", "cancel_agent", "wait_agents", "merge_branch"} {
		if !slices.ContainsFunc(lead, func(s protocol.PlatformToolSpec) bool { return s.Name == want }) {
			t.Fatalf("lead tools lack %s", want)
		}
	}
	c := newAgentsCase(t)
	if st, res := c.call(t, c.lead, "spawn_agent", map[string]any{"agent": "dev", "instruction": "写表单"}); st != "done" || !strings.Contains(res.Text, "a1 running") {
		t.Fatalf("spawn %s %+v", st, res)
	}
	if c.runs.thread != c.thread.ID || c.runs.calls[0] != "spawn dev by lead-1" {
		t.Fatalf("spawn call %q in %s", c.runs.calls, c.runs.thread)
	}
	if st, res := c.call(t, c.lead, "spawn_agent", map[string]any{"agent": "nobody", "instruction": "x"}); st != "failed" || !strings.Contains(res.Text, "no employee or role") {
		t.Fatalf("unknown agent %s %+v", st, res)
	}
	if st, res := c.call(t, c.lead, "spawn_agent", map[string]any{"agent": "dev"}); st != "failed" || !strings.Contains(res.Text, "invalid arguments") {
		t.Fatalf("spawn without instruction %s %+v", st, res)
	}
	if _, res := c.call(t, c.lead, "get_agent", map[string]any{}); res.Text != "a1 running" {
		t.Fatalf("get %+v", res)
	}
	if st, _ := c.call(t, c.lead, "message_agent", map[string]any{"handle": "a1", "text": "再改改"}); st != "done" || c.runs.calls[len(c.runs.calls)-1] != "message a1 lead 再改改" {
		t.Fatalf("message %s %q", st, c.runs.calls)
	}
	if st, res := c.call(t, c.lead, "cancel_agent", map[string]any{"handle": "a1", "reason": "不要了"}); st != "failed" || !strings.Contains(res.Text, "has ended") {
		t.Fatalf("cancel of a final run %s %+v", st, res)
	}
	if st, res := c.call(t, c.lead, "wait_agents", map[string]any{"handles": []string{"a1", "a2"}}); st != "done" || !strings.Contains(res.Text, "waiting for 2") {
		t.Fatalf("wait %s %+v", st, res)
	}
	if st, res := c.call(t, c.lead, "wait_agents", map[string]any{}); st != "failed" || !strings.Contains(res.Text, "invalid arguments") {
		t.Fatalf("wait without handles %s %+v", st, res)
	}
}

// TestRunTools: report_result is a run's only (a lead is refused), it reaches the engine with
// the run; report_progress of a run goes on the run; a run cannot use tools outside RunTools.
func TestRunTools(t *testing.T) {
	c := newAgentsCase(t)
	if st, res := c.call(t, c.lead, "report_result", map[string]any{"summary": "x"}); st != "failed" || !strings.Contains(res.Text, "a lead cannot use report_result") {
		t.Fatalf("lead report_result %s %+v", st, res)
	}
	if st, res := c.call(t, c.run, "report_result", map[string]any{"summary": "做完了", "status": "failed",
		"checks": []map[string]any{{"command": "go test ./...", "ok": false}}}); st != "done" || !strings.Contains(res.Text, "end your turn") {
		t.Fatalf("run report_result %s %+v", st, res)
	}
	if c.runs.calls[0] != "report a1" || c.runs.report.Status != "failed" || len(c.runs.report.Checks) != 1 {
		t.Fatalf("report %q %+v", c.runs.calls, c.runs.report)
	}
	if st, _ := c.call(t, c.run, "report_progress", map[string]any{"text": "一半"}); st != "done" || c.runs.calls[1] != "progress a1 一半" {
		t.Fatalf("progress %s %q", st, c.runs.calls)
	}
	for _, tool := range []string{"complete_task", "send_message", "list_team", "get_task"} {
		if st, res := c.call(t, c.run, tool, map[string]any{"task_id": "t1", "to": "dev-1", "text": "x", "summary": "x"}); st != "failed" ||
			!strings.Contains(res.Text, "a sub-agent cannot use") {
			t.Fatalf("run %s: %s %+v", tool, st, res)
		}
	}
	if st, res := c.call(t, c.run, "spawn_agent", map[string]any{"agent": "dev", "instruction": "x"}); st != "failed" || !strings.Contains(res.Text, "a member cannot use") {
		t.Fatalf("run spawn %s %+v", st, res)
	}
}

// TestMergeBranchSource: merge_branch refuses targets other than the thread branch or a
// panel/<no>/ collecting branch, unknown runs, read-only runs and repositories the run does not
// have, before any GitHub call.
func TestMergeBranchSource(t *testing.T) {
	c := newAgentsCase(t)
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"source": "a1", "into": "main"}, "into must be the thread branch"},
		{map[string]any{"source": "a9"}, "no sub-agent a9"},
		{map[string]any{"source": "a2"}, "a2 is read-only"},
		{map[string]any{"source": "a1", "repo": "o/other"}, "项目没有绑定这个仓库"},
	} {
		if st, res := c.call(t, c.lead, "merge_branch", tc.args); st != "failed" || !strings.Contains(strings.ToLower(res.Text), strings.ToLower(tc.want)) {
			t.Fatalf("%v: %s %+v", tc.args, st, res)
		}
	}
}
