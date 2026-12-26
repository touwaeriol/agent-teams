package engine_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/toolsvc"
)

// lockOp is one kind of write on a thread, run n times by one goroutine.
type lockOp struct {
	name string
	run  func(n int64) error
}

// TestThreadWritesDoNotDeadlock runs every pair of the writes that touch one thread and its project
// (each kind against itself too): none may be a deadlock victim (core.LockProject's lock order).
// Tools are called below the node gateway, which would hide a deadlock by running the call again.
func TestThreadWritesDoNotDeadlock(t *testing.T) {
	const rounds = 5
	tm, coord := lockTeam(t)
	ops := threadWrites(tm, coord)
	var n atomic.Int64
	for i, a := range ops {
		for _, b := range ops[i:] {
			var dead atomic.Int64
			var wg sync.WaitGroup
			for _, op := range []lockOp{a, b} {
				wg.Go(func() {
					for range rounds {
						err := op.run(n.Add(1))
						if store.IsRetryable(err) {
							dead.Add(1)
						} else if err != nil {
							t.Errorf("%s: %v", op.name, err)
						}
					}
				})
			}
			wg.Wait()
			if d := dead.Load(); d > 0 {
				t.Errorf("%s × %s: %d deadlocks in %d writes", a.name, b.name, d, 2*rounds)
			}
		}
	}
}

// lockTeam is a team whose background work stands still, with a coordinator and two milestones.
func lockTeam(t *testing.T) (*team, *fakeAgent) {
	t.Helper()
	w := newWorldWith(t, nil, func(e *engine.Engine) { e.Timers.Interval = time.Hour })
	tm, coord, _ := draftMilestonesIn(t, teamIn(t, w))
	return tm, coord
}

func threadWrites(tm *team, coord *fakeAgent) []lockOp {
	w, tid, pid := tm.w, tm.thread.ID, tm.projectID
	inTx := func(fn func(tx *core.Tx) error) error { return w.e.Core.InTx(w.ctx, fn) }
	tool := func(a *fakeAgent, name string, args func(n int64) any) func(int64) error {
		return func(n int64) error {
			raw, _ := json.Marshal(args(n))
			gen := protocol.OpenGen(a.gen)
			return w.e.Tools.HandleCall(w.ctx, &protocol.ToolCall{CallID: protocol.CallID(fmt.Sprintf("tc_%s_%d", name, n)),
				SessionID: protocol.SessionID(a.session), OpenGen: &gen, Tool: name, Args: raw})
		}
	}
	askUser := tool(tm.lead, "ask_user", func(int64) any { return map[string]any{"question": "q"} })
	return []lockOp{
		{"status", func(n int64) error {
			return inTx(func(tx *core.Tx) error {
				cur, err := core.LockThread(w.ctx, tx, tid)
				if err != nil {
					return err
				}
				next := "review"
				if cur.Status == next {
					next = "running"
				}
				return w.e.Orch.SetStatus(w.ctx, tx, cur, next, "")
			})
		}},
		{"update_plan", tool(tm.lead, "update_plan", func(n int64) any {
			return map[string]any{"steps": []map[string]string{{"title": fmt.Sprint("step ", n), "status": "done"}}}
		})},
		{"approval", func(n int64) error {
			gen := protocol.OpenGen(tm.dev.gen)
			return w.e.Approvals.Request(w.ctx, &protocol.ApprovalRequest{ApprovalID: protocol.ApprovalID(fmt.Sprint("ap_", n)),
				SessionID: protocol.SessionID(tm.dev.session), OpenGen: &gen, Source: "claude_can_use_tool", ToolName: "Bash",
				Input: json.RawMessage(`{"command":"npm install"}`), Available: []protocol.ApprovalDecision{"allow", "deny"}})
		}},
		{"ask_user", askUser},
		{"answer", func(n int64) error {
			if err := askUser(n); err != nil {
				return err
			}
			var qid string
			if err := store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT id FROM at_questions WHERE conversation_id = $1 AND kind = 'question'
				AND audience = 'user' AND status = 'open' ORDER BY random() LIMIT 1`, tid).Scan(&qid); err != nil {
				return err
			}
			_, err := w.e.Tools.AnswerQuestion(w.ctx, store.User{ID: "u"}, tid, qid, "a", nil)
			if errors.Is(err, toolsvc.ErrAnswered) { // by the other goroutine
				return nil
			}
			return err
		}},
		{"ask_lead", tool(tm.dev, "ask_lead", func(int64) any { return map[string]any{"question": "q"} })},
		{"publish", tool(tm.dev, "publish_deliverable", func(n int64) any {
			return map[string]any{"kind": "doc", "title": fmt.Sprint("d", n), "url": "https://example.com/x"}
		})},
		{"ci_watch", func(n int64) error { // delivery.watchCI's insert, next to other rows of the project
			return inTx(func(tx *core.Tx) error {
				if err := core.LockProject(w.ctx, tx, pid); err != nil {
					return err
				}
				return tx.Gorm(w.ctx).Exec(`INSERT INTO at_ci_watch (project_id, thread_id, repo, sha, kind, settled_at)
					VALUES (?, ?, 'o/r', ?, 'branch', now())`, pid, tid, fmt.Sprint(n)).Error
			})
		}},
		{"finding", func(n int64) error { // observer.settleRules
			return inTx(func(tx *core.Tx) error {
				if err := core.LockProject(w.ctx, tx, pid); err != nil {
					return err
				}
				_, _, err := core.RaiseFinding(w.ctx, tx, core.NewFinding{ProjectID: pid, ThreadID: &tid, Source: core.FindingFromRule,
					DedupeKey: fmt.Sprint("k", n), Title: "x"})
				return err
			})
		}},
		{"user_milestones", func(n int64) error { // deletes the milestone the thread may be in
			path := "/api/projects/" + pid + "/milestones"
			var l core.MilestoneList
			if code, raw := tm.b.do("GET", path, nil); code != 200 || json.Unmarshal(raw, &l) != nil {
				return fmt.Errorf("GET milestones = %d %s", code, raw)
			}
			code, raw := tm.b.do("PUT", path, map[string]any{"rev": l.Rev, "items": []map[string]any{{"title": []string{"登录", "支付"}[n%2]}}})
			if code != 200 && code != 409 { // 409: the list changed since the read
				return fmt.Errorf("PUT milestones = %d %s", code, raw)
			}
			return nil
		}},
		{"update_milestones", tool(coord, "update_milestones", func(n int64) any {
			lists := [2][]map[string]any{
				{{"title": "登录", "threads": []int{1}}, {"title": "支付"}},
				{{"title": "登录"}, {"title": "支付", "threads": []int{1}}},
			}
			return map[string]any{"milestones": lists[n%2]}
		})},
	}
}

// TestPublishingLeavesTheProjectFree: while a deliverable's files are written (seconds on the shared
// folder), other work of the thread and the project goes on: first version, next version, library upload.
func TestPublishingLeavesTheProjectFree(t *testing.T) {
	tm, _ := startDesignTeam(t)
	w := tm.w
	fakes := useFolder(t, w)
	w.e.SweepSharedFolders(w.ctx)
	writes := 0
	fakes.writing = func() {
		writes++
		err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
			if err := tx.Gorm(w.ctx).Exec(`SET LOCAL lock_timeout = '1s'`).Error; err != nil {
				return err
			}
			if _, err := core.LockThread(w.ctx, tx, tm.thread.ID); err != nil {
				return err
			}
			if err := core.LockProject(w.ctx, tx, tm.projectID); err != nil {
				return err
			}
			return tx.EmitThread(w.ctx, tm.thread.ID)
		})
		if err != nil {
			t.Errorf("write %d blocks the project: %v", writes, err)
		}
	}
	args := map[string]any{"path": "a.md", "kind": "doc", "title": "x"}
	res := tm.dev.publish(args, 1<<20, upFile{"a.md", "# 1"})
	var out protocol.PublishFileResult
	if !res.Ok || json.Unmarshal(*res.Structured, &out) != nil {
		t.Fatalf("publish %+v", res.Content)
	}
	args["deliverable_id"] = out.DeliverableID
	if res = tm.dev.publish(args, 1<<20, upFile{"a.md", "# 2"}); !res.Ok {
		t.Fatalf("next version %+v", res.Content)
	}
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/library",
		map[string]any{"name": "b.md", "data": base64.StdEncoding.EncodeToString([]byte("# b"))}, nil)
	if writes != 3 {
		t.Fatalf("%d files written, want 3", writes)
	}
}

// TestSpawnWaitsForTheThread: whoever decides under the thread's lock that it may end sees every run:
// a spawn waits for the lock.
func TestSpawnWaitsForTheThread(t *testing.T) {
	tm := startTeam(t)
	w := tm.w
	tm.inTx(t, func(tx *core.Tx) error {
		th, err := core.LockThread(w.ctx, tx, tm.thread.ID)
		if err != nil {
			return err
		}
		lead, err := core.Lead(w.ctx, tx, th.ID)
		if err != nil {
			return err
		}
		err = w.e.Core.InTx(w.ctx, func(other *core.Tx) error {
			if err := other.Gorm(w.ctx).Exec(`SET LOCAL lock_timeout = '200ms'`).Error; err != nil {
				return err
			}
			_, err := w.e.Runs.Spawn(w.ctx, other, th, lead, protocol.SpawnAgentInput{Agent: "dev", Instruction: "x"})
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "55P03") {
			t.Fatalf("spawned beside the thread's lock: %v", err)
		}
		return nil
	})
}
