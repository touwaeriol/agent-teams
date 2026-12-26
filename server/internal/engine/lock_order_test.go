package engine_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	const rounds = 3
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
	if err := core.MarkThreadBranch(w.ctx, w.e.Core.Pool, tm.thread.ID, "o/r", "main"); err != nil {
		t.Fatal(err)
	}
	return tm, coord
}

// answered is nil for one of the codes want (a deadlock in a request is a 500).
func answered(code int, raw []byte, want ...int) error {
	if slices.Contains(want, code) {
		return nil
	}
	return fmt.Errorf("HTTP %d %s", code, raw)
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
				key := fmt.Sprint("k", n)
				if _, _, err := core.RaiseFinding(w.ctx, tx, core.NewFinding{ProjectID: pid, ThreadID: &tid, Source: core.FindingFromRule,
					DedupeKey: key, Title: "x"}); err != nil {
					return err
				}
				_, err := core.ResolveFindings(w.ctx, tx, pid, core.FindingFromRule, []string{key})
				return err
			})
		}},
		{"move_finding", func(int64) error { // the user ignores one
			open, err := core.Findings(w.ctx, w.e.Core.Pool, pid, []string{core.FindingOpen}, 1)
			if err != nil || len(open) == 0 {
				return err
			}
			code, raw := tm.b.do("PATCH", "/api/projects/"+pid+"/observer/findings/"+open[0].ID, map[string]any{"status": "ignored"})
			return answered(code, raw, 200, 409) // 409: it ended since the read
		}},
		{"step", func(int64) error { // the user ticks a step of the plan
			steps, err := core.MainTasks(w.ctx, w.e.Core.Pool, tid)
			if err != nil || len(steps) == 0 {
				return err
			}
			code, raw := tm.b.do("PATCH", "/api/threads/"+tid+"/main-tasks/"+steps[0].ID, map[string]any{"status": "done"})
			return answered(code, raw, 200, 404) // 404: the plan was replaced since the read
		}},
		{"thread_milestone", func(int64) error { // the user moves the thread to a milestone
			code, raw := tm.b.do("PATCH", "/api/threads/"+tid, map[string]any{"milestone_id": "支付"})
			return answered(code, raw, 200, 404, 422) // the milestone may be gone
		}},
		{"thread_goal", func(n int64) error { // the user changes what the thread is for: its lead is told
			code, raw := tm.b.do("PATCH", "/api/threads/"+tid, map[string]any{"goal": fmt.Sprint("goal ", n)})
			return answered(code, raw, 200)
		}},
		{"open_pr", func(n int64) error { // delivery.recordPR (the real one: delivery.TestPullRequestWritesDoNotDeadlock)
			return inTx(func(tx *core.Tx) error {
				if _, err := core.LockThread(w.ctx, tx, tid); err != nil {
					return err
				}
				if err := core.SetThreadRepoPR(w.ctx, tx, tid, "o/r", int(n), "https://example.com/pr"); err != nil {
					return err
				}
				return core.UpdateThread(w.ctx, tx, tid, map[string]any{"pr_state": "open", "merge_error": nil})
			})
		}},
		{"merge_failed", func(n int64) error { // delivery.mergeFailed, likewise
			return inTx(func(tx *core.Tx) error {
				cur, err := core.LockThread(w.ctx, tx, tid)
				if err != nil {
					return err
				}
				cur.Status = "review"
				if err := core.SetThreadPRStates(w.ctx, tx, tid, "open"); err != nil {
					return err
				}
				return core.RecordThreadMergeError(w.ctx, tx, cur, fmt.Sprint("why ", n))
			})
		}},
		{"user_milestones", func(n int64) error { // deletes the milestone the thread may be in
			path := "/api/projects/" + pid + "/milestones"
			var l core.MilestoneList
			if code, raw := tm.b.do("GET", path, nil); code != 200 || json.Unmarshal(raw, &l) != nil {
				return fmt.Errorf("GET milestones = %d %s", code, raw)
			}
			code, raw := tm.b.do("PUT", path, map[string]any{"rev": l.Rev, "items": []map[string]any{{"title": []string{"登录", "支付"}[n%2]}}})
			return answered(code, raw, 200, 409) // 409: the list changed since the read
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

// TestUserWritesWaitForTheProjectFirst: a request that waits for the project's lock holds none of the
// rows its holder goes on to change: ignoring a finding while the rules settle, moving a thread to a
// milestone while the coordinator deletes it.
func TestUserWritesWaitForTheProjectFirst(t *testing.T) {
	tm, _ := lockTeam(t)
	w, pid := tm.w, tm.projectID
	var finding string
	tm.inTx(t, func(tx *core.Tx) error {
		var err error
		finding, _, err = core.RaiseFinding(w.ctx, tx, core.NewFinding{ProjectID: pid, Source: core.FindingFromRule, DedupeKey: "k", Title: "x"})
		return err
	})
	for _, c := range []struct {
		path string
		body map[string]any
		want int
		then func(tx *core.Tx) error
	}{
		{"/api/projects/" + pid + "/observer/findings/" + finding, map[string]any{"status": "ignored"}, 409, func(tx *core.Tx) error {
			_, err := core.ResolveFindings(w.ctx, tx, pid, core.FindingFromRule, nil)
			return err
		}},
		{"/api/threads/" + tm.thread.ID, map[string]any{"milestone_id": "支付"}, 422, func(tx *core.Tx) error {
			return core.ReplaceMilestones(w.ctx, tx, pid, []core.MilestoneDraft{{Title: "登录"}})
		}},
	} {
		type answer struct {
			code int
			raw  []byte
		}
		got := make(chan answer, 1)
		tm.inTx(t, func(tx *core.Tx) error {
			if err := core.LockProject(w.ctx, tx, pid); err != nil {
				return err
			}
			go func() {
				code, raw := tm.b.do("PATCH", c.path, c.body)
				got <- answer{code, raw}
			}()
			waits := `SELECT count(*) > 0 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`
			eventually(t, "the request waits", func() bool {
				var yes bool
				return store.QueryRow(w.ctx, w.e.Core.Pool, waits).Scan(&yes) == nil && yes
			})
			if err := tx.Gorm(w.ctx).Exec(`SET LOCAL lock_timeout = '500ms'`).Error; err != nil {
				return err
			}
			return c.then(tx)
		})
		if a := <-got; a.code != c.want {
			t.Errorf("PATCH %s = %d %s, want %d", c.path, a.code, a.raw, c.want)
		}
	}
}
