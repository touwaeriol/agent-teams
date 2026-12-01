package toolsvc

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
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

// TestClosedSessionLateCompleteDoesNotClaim: if a late complete_task reaches Service.HandleCall
// after its session has already transitioned to state='closed' (for example closed concurrently
// after passing nodegw), liveIn rejects auto-claiming an unclaimed named pending task so the
// closed session neither claims nor completes the task.
func TestClosedSessionLateCompleteDoesNotClaim(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	pool := st.Pool

	log := slog.Default()
	cs := core.New(pool, nil)
	se := status.New(cs, func(string) bool { return false }, log)
	hub := fanout.New(kv.NewMemory(), log)
	orch := orchestrator.New(cs, st, nil, se, nil, nil, log)
	sched := scheduler.New(cs, orch, se, hub, log)
	deliv := delivery.New(cs, orch, sched, nil, nil, hub, log)
	svc, err := New(cs, st, orch, sched, deliv, se, nil, log)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'closed@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'one', 'h1')`); err != nil {
		t.Fatal(err)
	}
	leadRole := store.Role{Tier: "lead", Role: "lead", Title: "组长", Runtime: "claude", Count: 1}
	roles := []store.Role{leadRole, {Tier: "member", Role: "dev", Title: "dev", Runtime: "claude", Count: 1}}

	var th core.Thread
	var sess core.AgentSession
	if err := cs.InTx(ctx, func(tx *core.Tx) error {
		if _, err := core.EnsureStaff(ctx, tx, "p1", core.Staffing{Roles: roles, Nodes: []store.Node{{ID: "n1"}}, Hair: func(int) *string { return nil }}); err != nil {
			return err
		}
		var txErr error
		if th, txErr = core.CreateThread(ctx, tx, core.NewThread{ProjectID: "p1", UserID: "u1", Title: "T", Roles: []store.Role{leadRole}}); txErr != nil {
			return txErr
		}
		if _, txErr = core.InstantiateThread(ctx, tx, th, nil); txErr != nil {
			return txErr
		}
		if _, txErr = store.Exec(ctx, tx, `UPDATE at_threads SET status = 'running' WHERE id = $1`, th.ID); txErr != nil {
			return txErr
		}
		dev1, txErr := core.ProjectMemberByName(ctx, tx, "p1", "dev-1")
		if txErr != nil {
			return txErr
		}
		if err := core.SetCurrentThread(ctx, tx, dev1.ID, &th.ID); err != nil {
			return err
		}
		if sess, txErr = core.InsertSession(ctx, tx, core.NewSession{
			EmployeeID: dev1.ID, NodeID: "n1", Runtime: "claude", Cwd: "w", Branch: "thread/1/dev-1", PermissionMode: "bypassPermissions", ThreadID: &th.ID,
		}); txErr != nil {
			return txErr
		}
		if err := core.CloseSession(ctx, tx, sess.ID, "switch_thread"); err != nil {
			return err
		}
		_, txErr = core.InsertTask(ctx, tx, core.NewTask{
			Thread: th, Assignee: "dev-1", Role: "dev", Instruction: "named pending", CreatedBy: "lead",
		})
		return txErr
	}); err != nil {
		t.Fatal(err)
	}

	if err := svc.HandleCall(ctx, &protocol.ToolCall{
		CallID:    "tc_late_closed",
		SessionID: protocol.SessionID(sess.ID),
		Tool:      protocol.ToolCompleteTask,
		Args:      json.RawMessage(`{"task_id":"t1","summary":"late from closed session"}`),
	}); err != nil {
		t.Fatal(err)
	}

	var stored struct {
		Status string
		Result []byte
	}
	if err := pool.Gorm(ctx).Table("at_tool_calls").Select("status, result").
		Where("session_id = ? AND call_id = 'tc_late_closed'", sess.ID).Take(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != "failed" || !strings.Contains(string(stored.Result), "task t1 is not yours (status=pending, unclaimed, assignee=dev-1") {
		t.Fatalf("closed session complete_task result: status=%s result=%s", stored.Status, string(stored.Result))
	}
	got, err := core.TaskByID(ctx, pool, th.ID, "t1")
	if err != nil || got.Status != "pending" || got.ClaimedBy != "" {
		t.Fatalf("t1 after late call from closed session: %+v err=%v", got, err)
	}
}
