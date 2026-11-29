package toolsvc

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestListThreadsQueryCount: list_threads runs as many statements for 30 threads (half of them
// subthreads) as for 2: the badges and the parents' numbers are read for all threads at once.
func TestListThreadsQueryCount(t *testing.T) {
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
	var n atomic.Int64
	cb := pool.Gorm(ctx).Callback()
	inc := func(*gorm.DB) { n.Add(1) }
	for _, err := range []error{cb.Query().Before("gorm:query").Register("test:count", inc),
		cb.Row().Before("gorm:row").Register("test:count", inc), cb.Raw().Before("gorm:raw").Register("test:count", inc)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	open := func(title string, parent *string) core.Thread {
		var th core.Thread
		if err := cs.InTx(ctx, func(tx *core.Tx) error {
			th, err = core.CreateThread(ctx, tx, core.NewThread{ProjectID: "p1", UserID: "u1", Title: title, ParentID: parent})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return th
	}
	list := func() (string, int) {
		var text string
		before := n.Load()
		c := &call{sc: core.SessionContext{Employee: core.Employee{ProjectID: "p1"}}, args: json.RawMessage(`{}`)}
		if err := cs.InTx(ctx, func(tx *core.Tx) error {
			r, err := (&Service{}).listThreads(ctx, tx, c)
			text = r.Text
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return text, int(n.Load() - before)
	}
	addPair := func() {
		p := open("parent", nil)
		open("child", &p.ID)
	}
	addPair()
	text, few := list()
	if !strings.Contains(text, "#2 child") || !strings.Contains(text, "(subthread of #1)") {
		t.Fatalf("list_threads %q", text)
	}
	for range 14 {
		addPair()
	}
	text, many := list()
	if strings.Count(text, "(subthread of #") != 15 || !strings.Contains(text, "#30 child [") || !strings.Contains(text, "(subthread of #29)") {
		t.Fatalf("list_threads %q", text)
	}
	if many != few {
		t.Fatalf("30 threads ran %d statements, 2 ran %d", many, few)
	}
}
