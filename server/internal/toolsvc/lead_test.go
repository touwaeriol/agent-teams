package toolsvc

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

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

// TestEnqueueMergeZeroPositionReply covers enqueue_merge's pos==0 reply both when no thread branch
// exists yet ("未生成讨论串分支") and when a thread branch already exists (no "未生成讨论串分支").
func TestEnqueueMergeZeroPositionReply(t *testing.T) {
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
	svc := &Service{core: cs, store: st, orch: orch, sched: sched, deliv: deliv, status: se, log: log}

	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A')`); err != nil {
		t.Fatal(err)
	}
	var th core.Thread
	if err := cs.InTx(ctx, func(tx *core.Tx) error {
		var txErr error
		th, txErr = core.CreateThread(ctx, tx, core.NewThread{ProjectID: "p1", UserID: "u1", Title: "T"})
		if txErr != nil {
			return txErr
		}
		for range 2 {
			task, txErr := core.InsertTask(ctx, tx, core.NewTask{Thread: th, ClaimedBy: "dev-1", Instruction: "check"})
			if txErr != nil {
				return txErr
			}
			if _, txErr = core.UpdateTask(ctx, tx, task, map[string]any{"status": "review"}); txErr != nil {
				return txErr
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	callEnqueue := func(taskID string) Result {
		var res Result
		c := &call{thread: &th, args: json.RawMessage(`{"task_id":"` + taskID + `"}`)}
		if err := cs.InTx(ctx, func(tx *core.Tx) error {
			var txErr error
			res, txErr = svc.enqueueMerge(ctx, tx, c)
			return txErr
		}); err != nil {
			t.Fatalf("enqueueMerge(%s): %v", taskID, err)
		}
		return res
	}

	// 1) No thread branch exists yet: includes "本次没有新提交" and "未生成讨论串分支".
	r1 := callEnqueue("t1")
	if !r1.OK || !strings.Contains(r1.Text, "任务 t1（dev-1）本次没有新提交") ||
		!strings.Contains(r1.Text, "未生成讨论串分支") || !strings.Contains(r1.Text, "finish(summary)") {
		t.Fatalf("without thread branch reply = %+v", r1)
	}

	// 2) Thread branch already exists: includes "本次没有新提交", omits "未生成讨论串分支".
	if err := core.MarkThreadBranch(ctx, pool, th.ID, "o/r", "main"); err != nil {
		t.Fatal(err)
	}
	r2 := callEnqueue("t2")
	if !r2.OK || !strings.Contains(r2.Text, "任务 t2（dev-1）本次没有新提交，已直接记为 done") ||
		strings.Contains(r2.Text, "未生成讨论串分支") {
		t.Fatalf("with thread branch reply = %+v", r2)
	}
}
