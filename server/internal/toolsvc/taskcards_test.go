package toolsvc

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/approvals"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
	"github.com/touwaeriol/agent-teams/server/internal/fanout"
	"github.com/touwaeriol/agent-teams/server/internal/kv"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/scheduler"
	"github.com/touwaeriol/agent-teams/server/internal/status"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestCleanEndedTaskCards verifies that startup cleanup closes open cards of ended tasks
// (done, failed, cancelled — both question and approval cards) with the exact same state/fields
// as closeTaskCards, leaves active tasks' cards and thread-level cards untouched, and is idempotent.
func TestCleanEndedTaskCards(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	pool := st.Pool

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := fanout.New(kv.NewMemory(), log)
	cs := core.New(pool, hub)
	gw, err := nodegw.New(st, cs, hub, log, nodegw.Config{})
	if err != nil {
		t.Fatal(err)
	}
	se := status.New(cs, func(string) bool { return false }, log)
	orch := orchestrator.New(cs, st, gw, se, nil, nil, log)
	sched := scheduler.New(cs, orch, se, hub, log)
	deliv := delivery.New(cs, orch, sched, nil, gw, hub, log)
	svc, err := New(cs, st, orch, sched, deliv, se, gw, log)
	if err != nil {
		t.Fatal(err)
	}
	svc.Reviews = approvals.New(cs, orch, gw, log)

	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'cards@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'one', 'h1')`); err != nil {
		t.Fatal(err)
	}
	leadRole := store.Role{Tier: "lead", Role: "lead", Title: "组长", Runtime: "claude", Count: 1}
	roles := []store.Role{leadRole, {Tier: "member", Role: "dev", Title: "dev", Runtime: "claude", Count: 1}}

	var th core.Thread
	endedIDs := map[string]string{} // status -> question id
	var endedApprovalID string
	activeIDs := map[string]string{} // status -> question id
	var leadCardID string

	err = cs.InTx(ctx, func(tx *core.Tx) error {
		if _, err := core.EnsureStaff(ctx, tx, "p1", core.Staffing{Roles: roles, Nodes: []store.Node{{ID: "n1"}}, Hair: func(int) *string { return nil }}); err != nil {
			return err
		}
		var err error
		if th, err = core.CreateThread(ctx, tx, core.NewThread{ProjectID: "p1", UserID: "u1", Title: "T", Roles: []store.Role{leadRole}}); err != nil {
			return err
		}
		if _, err = core.InstantiateThread(ctx, tx, th, nil); err != nil {
			return err
		}
		if _, err = store.Exec(ctx, tx, `UPDATE at_threads SET status = 'waiting' WHERE id = $1`, th.ID); err != nil {
			return err
		}
		dev1, err := core.ProjectMemberByName(ctx, tx, "p1", "dev-1")
		if err != nil {
			return err
		}
		closedSess, err := core.InsertSession(ctx, tx, core.NewSession{
			EmployeeID: dev1.ID, NodeID: "n1", Runtime: "claude", Cwd: "w", Branch: "thread/1/dev-1", PermissionMode: "default", ThreadID: &th.ID,
		})
		if err != nil {
			return err
		}
		if err := core.CloseSession(ctx, tx, closedSess.ID, "thread_done"); err != nil {
			return err
		}
		if err := tx.Gorm(ctx).Table("at_tool_calls").Create(map[string]any{
			"session_id": closedSess.ID, "call_id": "tc_legacy", "tool": "ask_user", "args": []byte(`{"question":"ended-done"}`), "status": "waiting", "result": []byte(`{}`),
		}).Error; err != nil {
			return err
		}
		mkTask := func(st string) (core.Task, error) {
			tk, err := core.InsertTask(ctx, tx, core.NewTask{Thread: th, Assignee: "dev-1", Role: "dev", Instruction: st})
			if err != nil {
				return tk, err
			}
			now := time.Now().UTC()
			patch := map[string]any{"status": st, "claimed_by": "dev-1", "claimed_at": now}
			if st == "done" || st == "failed" || st == "cancelled" {
				patch["finished_at"] = now
			}
			return core.UpdateTask(ctx, tx, tk, patch)
		}

		for _, st := range []string{"done", "failed", "cancelled"} {
			tk, err := mkTask(st)
			if err != nil {
				return err
			}
			tid := tk.ID
			nq := core.NewQuestion{
				ConversationID: th.ID, ProjectID: "p1", ThreadID: &th.ID, Asker: "dev-1",
				TaskID: &tid, Audience: "user", Kind: "question", Text: "ended-" + st, Blocking: true,
			}
			if st == "done" {
				cid := "tc_legacy"
				nq.SessionID = &closedSess.ID
				nq.CallID = &cid
			}
			q, err := core.InsertQuestion(ctx, tx, nq)
			if err != nil {
				return err
			}
			endedIDs[st] = q.ID
			if st == "cancelled" {
				ap := "ap_legacy_cancelled"
				aq, err := core.InsertQuestion(ctx, tx, core.NewQuestion{
					ConversationID: th.ID, ProjectID: "p1", ThreadID: &th.ID, Asker: "dev-1",
					TaskID: &tid, Audience: "user", Kind: "approval", Text: "ended-approval",
					ApprovalID: &ap, Detail: map[string]any{"tool_name": "Bash"},
				})
				if err != nil {
					return err
				}
				endedApprovalID = aq.ID
			}
		}

		for _, st := range []string{"pending", "claimed", "running", "review", "blocked"} {
			tk, err := mkTask(st)
			if err != nil {
				return err
			}
			tid := tk.ID
			q, err := core.InsertQuestion(ctx, tx, core.NewQuestion{
				ConversationID: th.ID, ProjectID: "p1", ThreadID: &th.ID, Asker: "dev-1",
				TaskID: &tid, Audience: "user", Kind: "question", Text: "active-" + st, Blocking: true,
			})
			if err != nil {
				return err
			}
			activeIDs[st] = q.ID
		}

		lq, err := core.InsertQuestion(ctx, tx, core.NewQuestion{
			ConversationID: th.ID, ProjectID: "p1", ThreadID: &th.ID, Asker: "lead-1",
			Audience: "user", Kind: "question", Text: "lead-open", Blocking: false,
		})
		if err != nil {
			return err
		}
		leadCardID = lq.ID
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// First pass: closes all ended tasks' cards, leaves active tasks' and lead's cards open.
	svc.CleanEndedTaskCards(ctx)

	answeredAt := map[string]time.Time{}
	for st, qid := range endedIDs {
		q, err := core.QuestionByID(ctx, pool, th.ID, qid)
		if err != nil {
			t.Fatal(err)
		}
		if q.Status != "cancelled" || q.Answer == nil || *q.Answer != taskEndedNote || q.DecidedBy != "task:ended" || q.AnsweredAt == nil {
			t.Fatalf("ended(%s) card %s after 1st pass: %+v", st, qid, q)
		}
		answeredAt[qid] = *q.AnsweredAt
	}
	aq, err := core.QuestionByID(ctx, pool, th.ID, endedApprovalID)
	if err != nil {
		t.Fatal(err)
	}
	if aq.Status != "answered" || aq.Answer == nil || *aq.Answer != "deny" || aq.DecidedBy != "task:ended" || aq.AnsweredAt == nil {
		t.Fatalf("ended approval card after 1st pass: %+v", aq)
	}
	answeredAt[endedApprovalID] = *aq.AnsweredAt
	var tcStatus string
	if err := store.QueryRow(ctx, pool, `SELECT status FROM at_tool_calls WHERE call_id = 'tc_legacy'`).Scan(&tcStatus); err != nil || tcStatus != "done" {
		t.Fatalf("legacy waiting tool call status=%q err=%v", tcStatus, err)
	}

	for st, qid := range activeIDs {
		q, err := core.QuestionByID(ctx, pool, th.ID, qid)
		if err != nil {
			t.Fatal(err)
		}
		if q.Status != "open" || q.Answer != nil || q.DecidedBy != "" || q.AnsweredAt != nil {
			t.Fatalf("active(%s) card %s touched by cleanup: %+v", st, qid, q)
		}
	}
	if lq, err := core.QuestionByID(ctx, pool, th.ID, leadCardID); err != nil || lq.Status != "open" {
		t.Fatalf("lead card touched by cleanup: %+v err=%v", lq, err)
	}

	var eventsAfterFirst int
	if err := store.QueryRow(ctx, pool, `SELECT count(*) FROM at_events WHERE project_id = 'p1'`).Scan(&eventsAfterFirst); err != nil {
		t.Fatal(err)
	}

	// Second pass (idempotence): exact same state, timestamps, and no extra events emitted.
	svc.CleanEndedTaskCards(ctx)

	for _, qid := range []string{endedIDs["done"], endedIDs["failed"], endedIDs["cancelled"], endedApprovalID} {
		q, err := core.QuestionByID(ctx, pool, th.ID, qid)
		if err != nil {
			t.Fatal(err)
		}
		if q.AnsweredAt == nil || !q.AnsweredAt.Equal(answeredAt[qid]) {
			t.Fatalf("card %s mutated on 2nd pass: got %v, want %v", qid, q.AnsweredAt, answeredAt[qid])
		}
	}
	var eventsAfterSecond int
	if err := store.QueryRow(ctx, pool, `SELECT count(*) FROM at_events WHERE project_id = 'p1'`).Scan(&eventsAfterSecond); err != nil {
		t.Fatal(err)
	}
	if eventsAfterSecond != eventsAfterFirst {
		t.Fatalf("2nd pass emitted extra events: got %d, want %d", eventsAfterSecond, eventsAfterFirst)
	}
}
