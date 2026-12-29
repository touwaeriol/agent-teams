package delivery

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestOneConnectionPerTransaction: what the engine reads while its transaction holds the thread's
// lock comes over that transaction's connection. The pool has one: a second read would wait for
// itself until the timeout.
func TestOneConnectionPerTransaction(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := store.OpenPool(ctx, testdb.Migrated(t)+"&pool_max_conns=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if pool.MaxConns() != 1 {
		t.Fatalf("pool of %d", pool.MaxConns())
	}
	cs := core.New(pool, nil)
	st := &store.Store{Pool: pool}
	gh := &ghops.GitHub{Store: st}
	e := New(cs, orchestrator.New(cs, st, nil, nil, gh, slog.Default()), gh, nil, nil, slog.Default())
	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_git_connections (id, user_id, name, token_secret) VALUES ('gc1', 'u1', 'gh', 'x');
INSERT INTO at_project_repos (project_id, repo, git_connection_id) VALUES ('p1', 'o/r', 'gc1')`); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := cs.InTx(ctx, func(tx *core.Tx) error {
		th, err := core.CreateThread(ctx, tx, core.NewThread{ProjectID: "p1", UserID: "u1", Title: "w"})
		if err != nil {
			return err
		}
		id = th.ID
		return core.MarkThreadBranch(ctx, tx, id, "o/r", "main")
	}); err != nil {
		t.Fatal(err)
	}
	locked := func(name string, fn func(tx *core.Tx, th core.Thread) error) {
		t.Helper()
		if err := cs.InTx(ctx, func(tx *core.Tx) error {
			th, err := core.LockThread(ctx, tx, id)
			if err != nil {
				return err
			}
			return fn(tx, th)
		}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	blocked := func(tx *core.Tx, th core.Thread) error {
		b, err := e.endBlocker(ctx, tx, th, false, false)
		if err == nil && b == "" {
			err = errors.New("nothing blocks")
		}
		return err
	}
	if _, err := store.Exec(ctx, pool, `UPDATE at_threads SET status = 'running' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	locked("the end without a PR", blocked)
	locked("the checkouts' cleanup", func(tx *core.Tx, th core.Thread) error { return e.queueCleanupTx(ctx, tx, th, true) })
	locked("a push", func(tx *core.Tx, th core.Thread) error {
		_, err := e.Push(ctx, tx, core.Employee{ProjectID: "p1"}, th, nil)
		if errors.Is(err, orchestrator.ErrNoNode) { // after the repositories were read
			return nil
		}
		return err
	})
	if _, err := store.Exec(ctx, pool, `UPDATE at_threads SET status = 'review', pr_number = 7, pr_state = 'open', flows = '[{"delivery": "auto"}]' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := cs.InTx(ctx, func(tx *core.Tx) error {
		return core.SetThreadRepoPR(ctx, tx, id, "o/r", 7, "https://github.com/o/r/pull/7")
	}); err != nil {
		t.Fatal(err)
	}
	locked("the end with a PR", blocked)
	locked("finish", func(tx *core.Tx, th core.Thread) error { _, err := e.FinishWithPR(ctx, tx, th); return err })
	if err := e.stillMerging(ctx, id, core.CIModeChecks, "open"); err != nil {
		t.Fatalf("the check before a merge: %v", err)
	}
}
