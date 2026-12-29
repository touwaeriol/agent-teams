package delivery

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// threadInDB is a thread in a database of its own.
func threadInDB(t *testing.T) (context.Context, *store.Pool, *core.Store, core.Thread) {
	t.Helper()
	ctx := context.Background()
	pool, err := store.OpenPool(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cs := core.New(pool, nil)
	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A')`); err != nil {
		t.Fatal(err)
	}
	var th core.Thread
	if err := cs.InTx(ctx, func(tx *core.Tx) error {
		th, err = core.CreateThread(ctx, tx, core.NewThread{ProjectID: "p1", UserID: "u1", Title: "w"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return ctx, pool, cs, th
}

// TestPullRequestWritesDoNotDeadlock runs what records a thread's pull requests next to a change of its
// status and to a merge found on GitHub: thread → its pull request rows → project, everywhere.
func TestPullRequestWritesDoNotDeadlock(t *testing.T) {
	const rounds = 15
	ctx, pool, cs, th := threadInDB(t)
	e := &Engine{core: cs}
	if err := core.MarkThreadBranch(ctx, pool, th.ID, "o/r", "main"); err != nil {
		t.Fatal(err)
	}
	if err := e.recordPR(ctx, th, "o/r", ghops.PR{Number: 1, HTMLURL: "https://example.com/1"}); err != nil {
		t.Fatal(err)
	}
	review := func(prState string) error {
		return cs.InTx(ctx, func(tx *core.Tx) error {
			return core.UpdateThread(ctx, tx, th.ID, map[string]any{"status": "review", "pr_state": prState, "merge_error": nil})
		})
	}
	records := map[string]func(n int) error{
		"recordPR": func(n int) error {
			return e.recordPR(ctx, th, "o/r", ghops.PR{Number: n + 2, HTMLURL: "https://example.com/pr"})
		},
		"mergeFailed": func(n int) error {
			if err := review("accepting"); err != nil {
				return err
			}
			return e.mergeFailed(ctx, th.ID, fmt.Sprint("why ", n))
		},
	}
	others := map[string]func(n int) error{
		"status": func(n int) error {
			return cs.InTx(ctx, func(tx *core.Tx) error {
				if _, err := core.LockThread(ctx, tx, th.ID); err != nil {
					return err
				}
				if err := core.LockProject(ctx, tx, th.ProjectID); err != nil {
					return err
				}
				_, err := core.SetThreadStatus(ctx, tx, th.ID, []string{"review", "running"}[n%2], "")
				return err
			})
		},
		"merged": func(int) error { // recordMerged's first transaction; the pull request stays open for the next round
			return cs.InTx(ctx, func(tx *core.Tx) error {
				if err := core.SetThreadRepoPRState(ctx, tx, th.ID, "o/r", "open"); err != nil {
					return err
				}
				return tx.EmitThread(ctx, th.ID)
			})
		},
	}
	for name, record := range records {
		for with, other := range others {
			var dead atomic.Int64
			note := func(err error) {
				if store.IsRetryable(err) {
					dead.Add(1)
				} else if err != nil {
					t.Errorf("%s × %s: %v", name, with, err)
				}
			}
			var wg sync.WaitGroup
			for _, op := range []func(int) error{record, other, other} {
				wg.Go(func() {
					for n := range rounds {
						note(op(n))
					}
				})
			}
			wg.Wait()
			if d := dead.Load(); d > 0 {
				t.Errorf("%s × %s: %d deadlocks", name, with, d)
			}
		}
	}
}
