package scheduler

import (
	"context"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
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
