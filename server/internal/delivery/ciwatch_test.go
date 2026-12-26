package delivery

import (
	"context"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// watchedThread is a thread in a database of its own.
func watchedThread(t *testing.T) (context.Context, *store.Pool, *core.Store, core.Thread) {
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

// TestWatchCINewHeadReplacesOld: a new thread branch head settles the older heads; the old head
// seen again (a PR head read late) neither comes back nor drops the newer one.
func TestWatchCINewHeadReplacesOld(t *testing.T) {
	ctx, pool, cs, th := watchedThread(t)
	watch := func(sha string) {
		t.Helper()
		if err := cs.InTx(ctx, func(tx *core.Tx) error { return watchCI(ctx, tx, th, "o/r", sha, watchBranch, nil) }); err != nil {
			t.Fatal(err)
		}
	}
	open := func() []string {
		t.Helper()
		var shas []string
		if err := pool.Gorm(ctx).Table("at_ci_watch").Where("thread_id = ? AND settled_at IS NULL", th.ID).Order("id").
			Pluck("sha", &shas).Error; err != nil {
			t.Fatal(err)
		}
		return shas
	}
	watch("old")
	watch("new")
	if got := open(); len(got) != 1 || got[0] != "new" {
		t.Fatalf("after the new head: %v", got)
	}
	watch("old") // the old head again
	watch("new") // and the same head again
	if got := open(); len(got) != 1 || got[0] != "new" {
		t.Fatalf("the old head again dropped the new one: %v", got)
	}
	watch("newer")
	if got := open(); len(got) != 1 || got[0] != "newer" {
		t.Fatalf("after the newer head: %v", got)
	}
}

// TestThreadLockedMeanwhile: while someone changes the thread, watching a commit does not wait for
// them (it would hold other locks), recording a merge does (they may be ending the thread).
func TestThreadLockedMeanwhile(t *testing.T) {
	ctx, _, cs, th := watchedThread(t)
	short, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := cs.InTx(ctx, func(tx *core.Tx) error {
		if _, err := core.LockThread(ctx, tx, th.ID); err != nil {
			return err
		}
		if err := cs.InTx(short, func(tx *core.Tx) error { return watchCI(short, tx, th, "o/r", "beside", watchBranch, nil) }); err != nil {
			t.Errorf("watchCI waits for the thread: %v", err)
		}
		if _, _, err := (&Engine{core: cs}).startBranchMerge(short, th, MergeSource{Branch: "b", Repos: []string{"o/r"}}, "main"); err == nil {
			t.Error("a merge started beside the thread's lock")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
