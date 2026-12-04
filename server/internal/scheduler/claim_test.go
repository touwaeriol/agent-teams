package scheduler

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/fanout"
	"github.com/touwaeriol/agent-teams/server/internal/kv"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/status"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestChooseSkipsLockedRows: when another transaction holds a row lock on the first-ranked task
// or member (SKIP LOCKED), choose falls through to the next eligible pair instead of aborting.
func TestChooseSkipsLockedRows(t *testing.T) {
	ctx := context.Background()
	pool, err := store.OpenPool(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cs := core.New(pool, nil)

	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'one', 'h1')`); err != nil {
		t.Fatal(err)
	}
	lead := store.Role{Tier: "lead", Role: "lead", Title: "组长", Runtime: "claude", Count: 1}
	roles := []store.Role{lead, {Tier: "member", Role: "dev", Title: "dev", Runtime: "claude", Count: 2}}
	var th core.Thread
	var t1, t2 core.Task
	if err := cs.InTx(ctx, func(tx *core.Tx) error {
		if _, err := core.EnsureStaff(ctx, tx, "p1", core.Staffing{Roles: roles, Nodes: []store.Node{{ID: "n1"}}, Hair: func(int) *string { return nil }}); err != nil {
			return err
		}
		var err error
		if th, err = core.CreateThread(ctx, tx, core.NewThread{ProjectID: "p1", UserID: "u1", Title: "T", Roles: []store.Role{lead}}); err != nil {
			return err
		}
		if _, err := core.InstantiateThread(ctx, tx, th, nil); err != nil {
			return err
		}
		if _, err := store.Exec(ctx, tx, `UPDATE at_threads SET status = 'running' WHERE id = $1`, th.ID); err != nil {
			return err
		}
		if t1, err = core.InsertTask(ctx, tx, core.NewTask{Thread: th, Assignee: "dev", Role: "dev", Priority: 10}); err != nil {
			return err
		}
		t2, err = core.InsertTask(ctx, tx, core.NewTask{Thread: th, Assignee: "dev", Role: "dev", Priority: 20})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	dev1, err := core.ProjectMemberByName(ctx, pool, "p1", "dev-1")
	if err != nil {
		t.Fatal(err)
	}

	// Hold row locks on dev-1 and t1 in an outside transaction.
	hold, err := pool.SQL().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback() }()
	if _, err := hold.ExecContext(ctx, `SELECT 1 FROM at_employees WHERE id = $1 FOR UPDATE`, dev1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := hold.ExecContext(ctx, `SELECT 1 FROM at_tasks WHERE conversation_id = $1 AND id = $2 FOR UPDATE`, th.ID, t1.ID); err != nil {
		t.Fatal(err)
	}

	var gotMember core.Employee
	var gotTask core.Task
	var ok bool
	if err := cs.InTx(ctx, func(tx *core.Tx) error {
		var cerr error
		gotMember, gotTask, ok, cerr = (&Scheduler{}).choose(ctx, tx, "p1")
		return cerr
	}); err != nil {
		t.Fatal(err)
	}
	if !ok || gotMember.Name != "dev-2" || gotTask.ID != t2.ID {
		t.Fatalf("choose with dev-1 and t1 locked: ok=%v member=%s task=%s", ok, gotMember.Name, gotTask.ID)
	}
}

// TestClaimForCompleteSavepointAndReservedUntil covers:
//  1. ClaimForComplete uses TryLock inside a Savepoint: when the task row is locked by another
//     transaction, it returns ok=false without blocking and leaves the outer transaction usable
//     and not holding the project row lock; notifyUnclaimed likewise skips a locked task row.
//  2. claimableOnComplete checks ReservedUntil (future succeeds, expired refused) and exempts
//     platform-created tasks (including kind="fix", not only gates) from OnlyRoles.
//     A claim onto another member's branch than the earlier round's clears the review scope.
func TestClaimForCompleteSavepointAndReservedUntil(t *testing.T) {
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
	sched := New(cs, orch, se, hub, log)

	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'savepoint@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'one', 'h1')`); err != nil {
		t.Fatal(err)
	}
	leadRole := store.Role{Tier: "lead", Role: "lead", Title: "组长", Runtime: "claude", Count: 1}
	roles := []store.Role{
		leadRole,
		{Tier: "member", Role: "dev", Title: "dev", Runtime: "claude", Count: 1},
		{Tier: "member", Role: "helper", Title: "helper", Runtime: "claude", Count: 1},
	}

	var th core.Thread
	var tNamed, tExpired, tReserved, tPlatformFix, tLeadExcluded core.Task
	if err := cs.InTx(ctx, func(tx *core.Tx) error {
		if _, err := core.EnsureStaff(ctx, tx, "p1", core.Staffing{Roles: roles, Nodes: []store.Node{{ID: "n1"}}, Hair: func(int) *string { return nil }}); err != nil {
			return err
		}
		var txErr error
		th, txErr = core.CreateThread(ctx, tx, core.NewThread{
			ProjectID: "p1", UserID: "u1", Title: "T", Roles: []store.Role{leadRole}, OnlyRoles: []string{"helper"},
		})
		if txErr != nil {
			return txErr
		}
		if _, txErr = core.InstantiateThread(ctx, tx, th, nil); txErr != nil {
			return txErr
		}
		if _, txErr = store.Exec(ctx, tx, `UPDATE at_threads SET status = 'running' WHERE id = $1`, th.ID); txErr != nil {
			return txErr
		}
		th.Status = "running"
		// Switch OnlyRoles to ["dev"] for tNamed / tExpired / tReserved, plus test OnlyRoles=["helper"] separately.
		if _, txErr = store.Exec(ctx, tx, `UPDATE at_threads SET only_roles = '["dev"]'::jsonb WHERE id = $1`, th.ID); txErr != nil {
			return txErr
		}
		th.OnlyRoles = []string{"dev"}
		if tNamed, txErr = core.InsertTask(ctx, tx, core.NewTask{Thread: th, Assignee: "dev-1", Role: "dev", CreatedBy: "lead"}); txErr != nil {
			return txErr
		}
		if tExpired, txErr = core.InsertTask(ctx, tx, core.NewTask{Thread: th, Assignee: "dev", Role: "dev", CreatedBy: "lead"}); txErr != nil {
			return txErr
		}
		past := time.Now().Add(-time.Minute).UTC()
		if tExpired, txErr = core.UpdateTask(ctx, tx, tExpired, map[string]any{"reserved_for": "dev-1", "reserved_until": past}); txErr != nil {
			return txErr
		}
		if tReserved, txErr = core.InsertTask(ctx, tx, core.NewTask{Thread: th, Assignee: "dev", Role: "dev", CreatedBy: "lead"}); txErr != nil {
			return txErr
		}
		future := time.Now().Add(5 * time.Minute).UTC()
		if tReserved, txErr = core.UpdateTask(ctx, tx, tReserved, map[string]any{"reserved_for": "dev-1", "reserved_until": future}); txErr != nil {
			return txErr
		}
		if tPlatformFix, txErr = core.InsertTask(ctx, tx, core.NewTask{Thread: th, Assignee: "helper-1", Role: "helper", Kind: "fix", CreatedBy: "platform"}); txErr != nil {
			return txErr
		}
		tLeadExcluded, txErr = core.InsertTask(ctx, tx, core.NewTask{Thread: th, Assignee: "helper-1", Role: "helper", CreatedBy: "lead"})
		return txErr
	}); err != nil {
		t.Fatal(err)
	}
	dev1, err := core.ProjectMemberByName(ctx, pool, "p1", "dev-1")
	if err != nil {
		t.Fatal(err)
	}
	helper1, err := core.ProjectMemberByName(ctx, pool, "p1", "helper-1")
	if err != nil {
		t.Fatal(err)
	}

	// 1) Hold FOR UPDATE on tNamed in an outside transaction: ClaimForComplete rolls back its
	//    savepoint (releasing LockProject!) and notifyUnclaimed skips without blocking.
	if _, err := store.Exec(ctx, pool, `UPDATE at_tasks SET ready_at = now() - interval '15 minutes' WHERE conversation_id = $1 AND id = $2`,
		th.ID, tNamed.ID); err != nil {
		t.Fatal(err)
	}
	tNamed, _ = core.TaskByID(ctx, pool, th.ID, tNamed.ID)

	hold, err := pool.SQL().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback() }()
	if _, err := hold.ExecContext(ctx, `SELECT 1 FROM at_tasks WHERE conversation_id = $1 AND id = $2 FOR UPDATE`, th.ID, tNamed.ID); err != nil {
		t.Fatal(err)
	}

	if err := sched.notifyUnclaimed(ctx, overdueTask{ConversationID: th.ID, ID: tNamed.ID, ProjectID: "p1"}); err != nil {
		t.Fatalf("notifyUnclaimed with locked task row: %v", err)
	}
	if err := cs.InTx(ctx, func(tx *core.Tx) error {
		_, ok, cerr := sched.ClaimForComplete(ctx, tx, th, dev1, tNamed)
		if cerr != nil || ok {
			t.Fatalf("ClaimForComplete on locked task: ok=%v err=%v", ok, cerr)
		}
		// Prove the savepoint rolled back LockProject: another connection can lock p1 NOWAIT!
		probe, perr := pool.SQL().BeginTx(ctx, nil)
		if perr != nil {
			t.Fatal(perr)
		}
		defer func() { _ = probe.Rollback() }()
		if _, perr := probe.ExecContext(ctx, `SELECT 1 FROM at_projects WHERE id = 'p1' FOR UPDATE NOWAIT`); perr != nil {
			t.Fatalf("outer tx retained project lock after savepoint rollback: %v", perr)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_ = hold.Rollback()

	// 2) Expired ReservedUntil is refused; unexpired ReservedUntil succeeds.
	if claimableOnComplete(th, dev1, tExpired) {
		t.Fatal("expired ReservedUntil should not be claimable on complete")
	}
	// An earlier round on another member's branch leaves no review scope base behind.
	if _, err := store.Exec(ctx, pool, `UPDATE at_tasks SET branch = 'thread/1/dev-2', review_scope = '{"o/r": {"base": "b", "head": "h", "files": []}}'
		WHERE conversation_id = $1 AND id = $2`, th.ID, tReserved.ID); err != nil {
		t.Fatal(err)
	}
	tReserved, _ = core.TaskByID(ctx, pool, th.ID, tReserved.ID)
	if err := cs.InTx(ctx, func(tx *core.Tx) error {
		claimed, ok, cerr := sched.ClaimForComplete(ctx, tx, th, dev1, tReserved)
		if cerr != nil || !ok || claimed.Status != "running" || claimed.ClaimedBy != "dev-1" {
			t.Fatalf("unexpired ReservedUntil claim: ok=%v task=%+v err=%v", ok, claimed, cerr)
		}
		if len(claimed.ReviewScope) != 0 {
			t.Fatalf("review scope of another member's branch kept: %+v", claimed.ReviewScope)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// 3) OnlyRoles=["dev"] refuses lead-created helper task, yet allows platform-created helper fix task.
	if claimableOnComplete(th, helper1, tLeadExcluded) {
		t.Fatal("lead-created task outside OnlyRoles should be refused")
	}
	if !claimableOnComplete(th, helper1, tPlatformFix) {
		t.Fatal("platform-created fix task outside OnlyRoles should be allowed")
	}
}
