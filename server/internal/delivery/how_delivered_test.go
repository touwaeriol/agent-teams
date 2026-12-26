package delivery

import (
	"context"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestProjectNotReadable: a thread whose project cannot be read is delivered as manual, and a
// passed pull request nobody accepted is left alone (merging it would call the nil GitHub).
func TestProjectNotReadable(t *testing.T) {
	ctx := context.Background()
	pool, err := store.OpenPool(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cs := core.New(pool, nil)
	e := &Engine{core: cs, orch: orchestrator.New(cs, &store.Store{Pool: pool}, nil, nil, nil, nil)}
	th := core.Thread{ID: "t1", ProjectID: "gone", Status: "review", PRState: "open", Flows: []core.ThreadFlow{{Delivery: core.DeliverFollow}}}
	if how := e.howDelivered(ctx, pool, th); how != core.DeliverManual {
		t.Fatalf("delivered as %s", how)
	}
	if err := e.passed(ctx, th); err != nil {
		t.Fatal(err)
	}
}
