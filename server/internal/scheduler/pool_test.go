package scheduler

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/fanout"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/kv"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/status"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

type turnFixture struct {
	ctx    context.Context
	cs     *core.Store
	sched  *Scheduler
	thread core.Thread
	lead   core.Employee
	dev    core.Employee
	sc     core.SessionContext
	task   core.Task
}

func newTurnFixture(t *testing.T) *turnFixture {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	pool := st.Pool
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	fan := fanout.New(kv.NewMemory(), log)
	cs := core.New(pool, fan)
	gw, err := nodegw.New(st, cs, fan, log, nodegw.Config{})
	if err != nil {
		t.Fatal(err)
	}
	se := status.New(cs, func(string) bool { return true }, log)
	orch := orchestrator.New(cs, st, gw, se, &ghops.GitHub{Store: st}, nil, log)
	sched := New(cs, orch, se, fan, log)

	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'one', 'h1')`); err != nil {
		t.Fatal(err)
	}
	leadRole := store.Role{Tier: "lead", Role: "lead", Title: "组长", Runtime: "claude", Count: 1}
	devRole := store.Role{Tier: "member", Role: "dev", Title: "工程师", Runtime: "claude", Count: 1}

	f := &turnFixture{ctx: ctx, cs: cs, sched: sched}
	err = cs.InTx(ctx, func(tx *core.Tx) error {
		if _, err := core.EnsureStaff(ctx, tx, "p1", core.Staffing{Roles: []store.Role{leadRole, devRole},
			Nodes: []store.Node{{ID: "n1"}}, Hair: func(int) *string { return nil }}); err != nil {
			return err
		}
		th, err := core.CreateThread(ctx, tx, core.NewThread{ProjectID: "p1", UserID: "u1", Title: "T1", Roles: []store.Role{leadRole}})
		if err != nil {
			return err
		}
		if _, err := core.InstantiateThread(ctx, tx, th, nil); err != nil {
			return err
		}
		if _, err := store.Exec(ctx, tx, `UPDATE at_threads SET status = 'running' WHERE id = $1`, th.ID); err != nil {
			return err
		}
		f.thread, err = core.ThreadByID(ctx, tx, th.ID)
		if err != nil {
			return err
		}
		f.lead, err = core.Lead(ctx, tx, th.ID)
		if err != nil {
			return err
		}
		f.dev, err = core.ProjectMemberByName(ctx, tx, "p1", "dev-1")
		if err != nil {
			return err
		}
		if err := core.SetCurrentThread(ctx, tx, f.dev.ID, &th.ID); err != nil {
			return err
		}
		sess, err := core.InsertSession(ctx, tx, core.NewSession{EmployeeID: f.dev.ID, NodeID: "n1", Runtime: "claude",
			Cwd: "/w", Branch: "thread/1/dev-1", PermissionMode: "default", ThreadID: &th.ID})
		if err != nil {
			return err
		}
		if err := core.SetSessionState(ctx, tx, sess.ID, "active"); err != nil {
			return err
		}
		task, err := core.InsertTask(ctx, tx, core.NewTask{Thread: f.thread, Assignee: "dev", Role: "dev", Instruction: "fix bug"})
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		task, err = core.UpdateTask(ctx, tx, task, map[string]any{"status": "running", "claimed_by": f.dev.Name, "claimed_at": now})
		if err != nil {
			return err
		}
		f.task = task
		f.sc, err = core.SessionContextOf(ctx, tx, sess.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *turnFixture) reloadTask(t *testing.T, id string) core.Task {
	t.Helper()
	task, err := core.TaskByID(f.ctx, f.cs.Pool, f.thread.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func (f *turnFixture) latestNoteTo(t *testing.T, to string) string {
	t.Helper()
	var content string
	_ = store.QueryRow(f.ctx, f.cs.Pool, `SELECT content FROM at_messages WHERE meta->>'to' = $1 ORDER BY id DESC LIMIT 1`, to).Scan(&content)
	return content
}

func (f *turnFixture) noteCountTo(t *testing.T, to string) int {
	t.Helper()
	var n int
	if err := store.QueryRow(f.ctx, f.cs.Pool, `SELECT count(*) FROM at_messages WHERE meta->>'to' = $1`, to).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestTurnEndedEscalationAndResume: 1st ended turn nudges, 2nd nudges with the schedule_create
// hint, 3rd (BlockAfterNudges) marks blocked and notifies the lead; ResumeBlocked returns the task
// to running with nudges cleared, without touching tasks blocked with nudges == 0.
func TestTurnEndedEscalationAndResume(t *testing.T) {
	f := newTurnFixture(t)

	// 1st ended turn: nudge without schedule_create hint.
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.TurnEnded(f.ctx, tx, f.sc) }); err != nil {
		t.Fatal(err)
	}
	got := f.reloadTask(t, f.task.ID)
	if got.Status != "running" || got.Nudges != 1 {
		t.Fatalf("after 1st turn: status=%s nudges=%d", got.Status, got.Nudges)
	}
	if note := f.latestNoteTo(t, f.dev.Name); !strings.Contains(note, "[平台提醒]") || strings.Contains(note, "schedule_create") {
		t.Fatalf("1st nudge %q", note)
	}

	// 2nd ended turn: nudge with schedule_create hint, still running.
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.TurnEnded(f.ctx, tx, f.sc) }); err != nil {
		t.Fatal(err)
	}
	got = f.reloadTask(t, f.task.ID)
	if got.Status != "running" || got.Nudges != 2 {
		t.Fatalf("after 2nd turn: status=%s nudges=%d", got.Status, got.Nudges)
	}
	if note := f.latestNoteTo(t, f.dev.Name); !strings.Contains(note, "schedule_create") {
		t.Fatalf("2nd nudge misses schedule_create: %q", note)
	}
	if n := f.noteCountTo(t, f.lead.Name); n != 0 {
		t.Fatalf("lead notified before BlockAfterNudges: %d", n)
	}

	// 3rd ended turn: marked blocked and lead notified.
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.TurnEnded(f.ctx, tx, f.sc) }); err != nil {
		t.Fatal(err)
	}
	got = f.reloadTask(t, f.task.ID)
	if got.Status != "blocked" || got.Nudges != BlockAfterNudges {
		t.Fatalf("after 3rd turn: status=%s nudges=%d", got.Status, got.Nudges)
	}
	if note := f.latestNoteTo(t, f.lead.Name); !strings.Contains(note, "需要关注") || !strings.Contains(note, "累计") || !strings.Contains(note, "blocked") {
		t.Fatalf("lead note %q", note)
	}

	// If the member already claimed another active task meanwhile, ResumeBlocked leaves the old one blocked.
	var other core.Task
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error {
		var err error
		other, err = core.InsertTask(f.ctx, tx, core.NewTask{Thread: f.thread, Assignee: "dev", Role: "dev", Instruction: "other work"})
		if err != nil {
			return err
		}
		other, err = core.UpdateTask(f.ctx, tx, other, map[string]any{"status": "running", "claimed_by": f.dev.Name, "claimed_at": time.Now().UTC()})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.ResumeBlocked(f.ctx, tx, f.sc) }); err != nil {
		t.Fatal(err)
	}
	if got = f.reloadTask(t, f.task.ID); got.Status != "blocked" {
		t.Fatalf("resumed while member holds another running task: %s", got.Status)
	}
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error {
		_, err := f.sched.Finish(f.ctx, tx, other, "done")
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Member resumes activity with no other active task: task returns to running and nudges reset to 0.
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.ResumeBlocked(f.ctx, tx, f.sc) }); err != nil {
		t.Fatal(err)
	}
	got = f.reloadTask(t, f.task.ID)
	if got.Status != "running" || got.Nudges != 0 {
		t.Fatalf("after ResumeBlocked: status=%s nudges=%d", got.Status, got.Nudges)
	}

	// report_progress on a running task resets nudges to 0.
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.TurnEnded(f.ctx, tx, f.sc) }); err != nil {
		t.Fatal(err)
	}
	if got = f.reloadTask(t, f.task.ID); got.Nudges != 1 {
		t.Fatalf("expected nudges=1, got %d", got.Nudges)
	}
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return core.SetTaskProgress(f.ctx, tx, f.dev, "halfway") }); err != nil {
		t.Fatal(err)
	}
	if got = f.reloadTask(t, f.task.ID); got.Nudges != 0 || got.Progress != "halfway" {
		t.Fatalf("after SetTaskProgress: nudges=%d progress=%q", got.Nudges, got.Progress)
	}

	// A task blocked for non-TurnEnded reasons (nudges == 0, e.g. merge queue or dependency) stays blocked.
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error {
		cur, err := core.TaskByID(f.ctx, tx, f.thread.ID, f.task.ID)
		if err != nil {
			return err
		}
		_, err = f.sched.SetStatus(f.ctx, tx, cur, "blocked")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.ResumeBlocked(f.ctx, tx, f.sc) }); err != nil {
		t.Fatal(err)
	}
	if got = f.reloadTask(t, f.task.ID); got.Status != "blocked" {
		t.Fatalf("non-nudge blocked task resumed: %s", got.Status)
	}
}

// TestTurnEndedSkipsActiveWakeup: while the member has an active, enabled one-off schedule bound
// to the task, ended turns count no nudges and never mark the task blocked; once the schedule ends
// or is paused, nudges count again.
func TestTurnEndedSkipsActiveWakeup(t *testing.T) {
	f := newTurnFixture(t)
	runAt := time.Now().Add(20 * time.Minute).UTC()
	if _, err := store.Exec(f.ctx, f.cs.Pool, `INSERT INTO at_schedules
		(id, project_id, name, kind, cron, run_at, timezone, message, target, thread_id, employee_id, task_id, created_by, enabled, status, next_run_at)
		VALUES ('sc1', 'p1', '看测试', 'once', '', $1, 'UTC', 'check go test', 'member', $2, $3, $4, 'member', true, 'active', $1)`,
		runAt, f.thread.ID, f.dev.ID, f.task.ID); err != nil {
		t.Fatal(err)
	}

	for range BlockAfterNudges + 1 {
		if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.TurnEnded(f.ctx, tx, f.sc) }); err != nil {
			t.Fatal(err)
		}
	}
	got := f.reloadTask(t, f.task.ID)
	if got.Status != "running" || got.Nudges != 0 {
		t.Fatalf("with active wake-up: status=%s nudges=%d", got.Status, got.Nudges)
	}
	if n := f.noteCountTo(t, f.dev.Name); n != 0 {
		t.Fatalf("nudges sent while wake-up active: %d", n)
	}

	// Pausing the wake-up (enabled = false) means it will not fire: TurnEnded counts nudges again.
	if _, err := store.Exec(f.ctx, f.cs.Pool, `UPDATE at_schedules SET enabled = false WHERE id = 'sc1'`); err != nil {
		t.Fatal(err)
	}
	if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.TurnEnded(f.ctx, tx, f.sc) }); err != nil {
		t.Fatal(err)
	}
	if got = f.reloadTask(t, f.task.ID); got.Nudges != 1 || got.Status != "running" {
		t.Fatalf("after wake-up paused: status=%s nudges=%d", got.Status, got.Nudges)
	}
}

// TestTurnEndedSkipsBlockingCard: while the task has an open blocking card from the member
// (waiting on the user or the lead), ended turns neither nudge nor mark the task blocked; once
// the card closes, normal nudge counting and blocking resume. Non-blocking cards or cards of
// other tasks / askers do not exempt the turn.
func TestTurnEndedSkipsBlockingCard(t *testing.T) {
	for _, audience := range []string{"user", "lead"} {
		t.Run(audience, func(t *testing.T) {
			f := newTurnFixture(t)
			var card core.Question
			err := f.cs.InTx(f.ctx, func(tx *core.Tx) error {
				// Non-blocking card on the same task does not exempt TurnEnded; insert an open blocking card too.
				var err error
				tid := f.task.ID
				sid := f.sc.Session.ID
				card, err = core.InsertQuestion(f.ctx, tx, core.NewQuestion{
					ConversationID: f.thread.ID, ProjectID: f.thread.ProjectID, ThreadID: &f.thread.ID,
					Asker: f.dev.Name, TaskID: &tid, Audience: audience, Kind: "question",
					Text: "请确认方案？", SessionID: &sid, Blocking: true,
				})
				return err
			})
			if err != nil {
				t.Fatal(err)
			}

			for range BlockAfterNudges + 1 {
				if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.TurnEnded(f.ctx, tx, f.sc) }); err != nil {
					t.Fatal(err)
				}
			}
			got := f.reloadTask(t, f.task.ID)
			if got.Status != "running" || got.Nudges != 0 {
				t.Fatalf("with open blocking card (%s): status=%s nudges=%d", audience, got.Status, got.Nudges)
			}
			if n := f.noteCountTo(t, f.dev.Name); n != 0 {
				t.Fatalf("nudges sent while blocking card open: %d", n)
			}
			if n := f.noteCountTo(t, f.lead.Name); n != 0 {
				t.Fatalf("lead notified while blocking card open: %d", n)
			}

			// Close the card: subsequent ended turns count nudges and escalate to blocked normally.
			ans := "按方案 A"
			if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error {
				_, err := core.CloseQuestion(f.ctx, tx, card, "answered", &ans, audience+":1")
				return err
			}); err != nil {
				t.Fatal(err)
			}

			if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.TurnEnded(f.ctx, tx, f.sc) }); err != nil {
				t.Fatal(err)
			}
			if got = f.reloadTask(t, f.task.ID); got.Status != "running" || got.Nudges != 1 {
				t.Fatalf("1st turn after card closed: status=%s nudges=%d", got.Status, got.Nudges)
			}
			for range BlockAfterNudges - 1 {
				if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.TurnEnded(f.ctx, tx, f.sc) }); err != nil {
					t.Fatal(err)
				}
			}
			if got = f.reloadTask(t, f.task.ID); got.Status != "blocked" || got.Nudges != BlockAfterNudges {
				t.Fatalf("after %d turns post-close: status=%s nudges=%d", BlockAfterNudges, got.Status, got.Nudges)
			}
		})
	}

	t.Run("non_blocking_or_other_task_not_exempt", func(t *testing.T) {
		f := newTurnFixture(t)
		err := f.cs.InTx(f.ctx, func(tx *core.Tx) error {
			other, err := core.InsertTask(f.ctx, tx, core.NewTask{Thread: f.thread, Assignee: "dev", Role: "dev", Instruction: "other"})
			if err != nil {
				return err
			}
			tid := f.task.ID
			oid := other.ID
			// Approval / non-blocking card on f.task:
			if _, err := core.InsertQuestion(f.ctx, tx, core.NewQuestion{
				ConversationID: f.thread.ID, ProjectID: f.thread.ProjectID, ThreadID: &f.thread.ID,
				Asker: f.dev.Name, TaskID: &tid, Audience: "user", Kind: "approval",
				Text: "non-blocking", Blocking: false,
			}); err != nil {
				return err
			}
			// Blocking card on another task:
			if _, err := core.InsertQuestion(f.ctx, tx, core.NewQuestion{
				ConversationID: f.thread.ID, ProjectID: f.thread.ProjectID, ThreadID: &f.thread.ID,
				Asker: f.dev.Name, TaskID: &oid, Audience: "user", Kind: "question",
				Text: "other task", Blocking: true,
			}); err != nil {
				return err
			}
			// Blocking card on f.task left by a previous asker:
			_, err = core.InsertQuestion(f.ctx, tx, core.NewQuestion{
				ConversationID: f.thread.ID, ProjectID: f.thread.ProjectID, ThreadID: &f.thread.ID,
				Asker: "dev-2", TaskID: &tid, Audience: "user", Kind: "question",
				Text: "other asker", Blocking: true,
			})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.TurnEnded(f.ctx, tx, f.sc) }); err != nil {
			t.Fatal(err)
		}
		if got := f.reloadTask(t, f.task.ID); got.Nudges != 1 {
			t.Fatalf("expected nudge=1 without open blocking card on f.task, got %d", got.Nudges)
		}
	})
}

// TestFinalStatusClearsTaskResiduals: moving a task to cancelled, failed or done clears nudges and
// transient wait/reservation fields, cancels task schedules, and blocks pending dependents cleanly.
func TestFinalStatusClearsTaskResiduals(t *testing.T) {
	for _, final := range []string{"cancelled", "failed", "done"} {
		t.Run(final, func(t *testing.T) {
			f := newTurnFixture(t)
			waitAt := time.Now().UTC()
			until := waitAt.Add(5 * time.Minute)
			var dep core.Task
			err := f.cs.InTx(f.ctx, func(tx *core.Tx) error {
				var err error
				dep, err = core.InsertTask(f.ctx, tx, core.NewTask{Thread: f.thread, Assignee: "dev", Role: "dev",
					Instruction: "downstream", DependsOn: []string{f.task.ID}})
				if err != nil {
					return err
				}
				f.task, err = core.UpdateTask(f.ctx, tx, f.task, map[string]any{
					"status": "blocked", "nudges": BlockAfterNudges, "handoff_asked": true,
					"sync_pending": 2, "sync_round": "sr1.0", "compact_id": "cp1",
					"wait_since": waitAt, "reserved_for": f.dev.Name, "reserved_until": until,
				})
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			runAt := waitAt.Add(15 * time.Minute)
			if _, err := store.Exec(f.ctx, f.cs.Pool, `INSERT INTO at_schedules
				(id, project_id, name, kind, cron, run_at, timezone, message, target, thread_id, employee_id, task_id, created_by, enabled, status, next_run_at)
				VALUES ('sc1', 'p1', 'wake', 'once', '', $1, 'UTC', 'wake', 'member', $2, $3, $4, 'member', true, 'active', $1)`,
				runAt, f.thread.ID, f.dev.ID, f.task.ID); err != nil {
				t.Fatal(err)
			}

			err = f.cs.InTx(f.ctx, func(tx *core.Tx) error {
				cur, err := core.LockTask(f.ctx, tx, f.thread.ID, f.task.ID)
				if err != nil {
					return err
				}
				if final == "cancelled" {
					_, err = f.sched.Cancel(f.ctx, tx, cur, "不再需要")
					return err
				}
				_, err = f.sched.Finish(f.ctx, tx, cur, final)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}

			got := f.reloadTask(t, f.task.ID)
			if got.Status != final || got.FinishedAt == nil {
				t.Fatalf("status=%s finished_at=%v", got.Status, got.FinishedAt)
			}
			if got.Nudges != 0 || got.HandoffAsked || got.SyncPending != 0 || got.SyncRound != "" ||
				got.CompactID != "" || got.WaitSince != nil || got.ReservedFor != "" || got.ReservedUntil != nil {
				t.Fatalf("residuals left on %s task: %+v", final, got)
			}
			var scStatus string
			if err := store.QueryRow(f.ctx, f.cs.Pool, `SELECT status FROM at_schedules WHERE id = 'sc1'`).Scan(&scStatus); err != nil || scStatus != "cancelled" {
				t.Fatalf("schedule status=%q err=%v", scStatus, err)
			}
			gotDep := f.reloadTask(t, dep.ID)
			wantDep := "blocked"
			if final == "done" {
				wantDep = "pending"
			}
			if gotDep.Status != wantDep || gotDep.Nudges != 0 {
				t.Fatalf("dependent after %s: status=%s nudges=%d", final, gotDep.Status, gotDep.Nudges)
			}
		})
	}
}

// TestNonTurnBlockClearsNudges: a task with nudges > 0 that enters merging (direct enqueue_merge
// without complete_task) and then blocked, a legacy merging row with nudges > 0 moving to blocked,
// or a gate hitting MaxAttempts in ReviewPlatformError all clear nudges to 0 so ResumeBlocked
// never mistakes them for TurnEnded blocks.
func TestNonTurnBlockClearsNudges(t *testing.T) {
	t.Run("merging_to_blocked", func(t *testing.T) {
		f := newTurnFixture(t)
		// Direct enqueue_merge on a task with nudges=2: SetStatus("merging") clears nudges.
		err := f.cs.InTx(f.ctx, func(tx *core.Tx) error {
			cur, err := core.UpdateTask(f.ctx, tx, f.task, map[string]any{"nudges": 2})
			if err != nil {
				return err
			}
			cur, err = f.sched.SetStatus(f.ctx, tx, cur, "merging")
			if err != nil {
				return err
			}
			if cur.Nudges != 0 {
				t.Fatalf("entering merging left nudges=%d", cur.Nudges)
			}
			// Simulate a pre-upgrade row that already had nudges=2 while in merging, then hits conflict/cancel -> blocked.
			if cur, err = core.UpdateTask(f.ctx, tx, cur, map[string]any{"nudges": 2}); err != nil {
				return err
			}
			_, err = f.sched.SetStatus(f.ctx, tx, cur, "blocked")
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		got := f.reloadTask(t, f.task.ID)
		if got.Status != "blocked" || got.Nudges != 0 {
			t.Fatalf("after merging->blocked: status=%s nudges=%d", got.Status, got.Nudges)
		}
		if err := f.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.sched.ResumeBlocked(f.ctx, tx, f.sc) }); err != nil {
			t.Fatal(err)
		}
		if got = f.reloadTask(t, f.task.ID); got.Status != "blocked" {
			t.Fatalf("merging->blocked task resumed by ResumeBlocked: %s", got.Status)
		}
	})

	t.Run("review_platform_error", func(t *testing.T) {
		f := newTurnFixture(t)
		var gate core.Task
		err := f.cs.InTx(f.ctx, func(tx *core.Tx) error {
			var err error
			gate, err = core.InsertTask(f.ctx, tx, core.NewTask{Thread: f.thread, Assignee: "dev", Role: "dev",
				Kind: "review", Instruction: "review t1", Parent: f.task.ID, CreatedBy: "platform"})
			if err != nil {
				return err
			}
			gate, err = core.UpdateTask(f.ctx, tx, gate, map[string]any{
				"status": "running", "claimed_by": f.dev.Name, "claimed_at": time.Now().UTC(),
				"attempt": MaxAttempts - 1, "nudges": 2,
			})
			if err != nil {
				return err
			}
			gate, err = f.sched.ReviewPlatformError(f.ctx, tx, gate, "worktree mismatch")
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		got := f.reloadTask(t, gate.ID)
		if got.Status != "blocked" || got.Nudges != 0 || got.ClaimedBy != "" {
			t.Fatalf("gate after MaxAttempts platform error: status=%s nudges=%d claimed_by=%q", got.Status, got.Nudges, got.ClaimedBy)
		}
	})
}
