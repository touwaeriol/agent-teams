package engine_test

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// waitingSignals counts the user events "project" {op: waiting} of the project.
func (tm *team) waitingSignals(t *testing.T) int {
	t.Helper()
	var n int64
	err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Table("at_user_events").
		Where("type = 'project' AND payload->>'op' = ? AND payload->>'project_id' = ?", core.EvProjectWaiting, tm.projectID).
		Count(&n).Error
	if err != nil {
		t.Fatal(err)
	}
	return int(n)
}

// waitingCounts is the project's waiting count in the sidebar list and in GET /waiting.
func (tm *team) waitingCounts(t *testing.T) (sidebar, page int) {
	t.Helper()
	var list []struct {
		ID      string `json:"id"`
		Waiting int    `json:"waiting"`
	}
	tm.b.must(200, "GET", "/api/projects", nil, &list)
	for _, p := range list {
		if p.ID == tm.projectID {
			sidebar = p.Waiting
		}
	}
	var w struct {
		Questions []core.QuestionView `json:"questions"`
		Reviews   []core.ThreadView   `json:"reviews"`
	}
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/waiting", nil, &w)
	return sidebar, len(w.Questions) + len(w.Reviews)
}

// expectWaiting runs change, then waits for a waiting signal and for both counts to read want.
func (tm *team) expectWaiting(t *testing.T, what string, want int, change func()) {
	t.Helper()
	before := tm.waitingSignals(t)
	change()
	eventually(t, what+": waiting signal", func() bool { return tm.waitingSignals(t) > before })
	if sidebar, page := tm.waitingCounts(t); sidebar != want || page != want {
		t.Fatalf("%s: sidebar waiting %d, /waiting %d, want %d", what, sidebar, page, want)
	}
}

func (tm *team) inTx(t *testing.T, fn func(tx *core.Tx) error) {
	t.Helper()
	if err := tm.w.e.Core.InTx(tm.w.ctx, fn); err != nil {
		t.Fatal(err)
	}
}

// TestProjectWaitingSignal (#92): whatever changes what waits on the user in a project (a card
// to the user opened, answered, cancelled or closed with its thread; a thread entering or leaving
// review, its merge_error; a deleted thread) tells the owner's stream (user event "project"
// {op: waiting}), so the sidebar badge refetches; the sidebar count and GET /waiting agree.
func TestProjectWaitingSignal(t *testing.T) {
	tm := startTeam(t)

	var ask string
	tm.expectWaiting(t, "member asks the user", 1, func() { ask = tm.dev.startCall("ask_user", `{"question":"A 还是 B？","options":["A","B"]}`) })
	cards := tm.userCards(t)
	tm.expectWaiting(t, "user answers", 0, func() {
		tm.b.must(200, "POST", "/api/conversations/"+tm.thread.ID+"/questions/"+cards[0].ID+"/answer", map[string]string{"answer": "A"}, nil)
	})
	tm.dev.result(ask)

	tm.expectWaiting(t, "member asks again", 1, func() { tm.dev.startCall("ask_user", `{"question":"C 还是 D？","options":["C","D"]}`) })
	open := tm.userCards(t)[0]
	tm.expectWaiting(t, "card cancelled", 0, func() {
		tm.inTx(t, func(tx *core.Tx) error {
			q, err := core.LockQuestion(tm.w.ctx, tx, open.ConversationID, open.ID)
			if err != nil {
				return err
			}
			closed, err := core.CloseQuestion(tm.w.ctx, tx, q, "cancelled", nil, "test")
			if err != nil {
				return err
			}
			return tx.EmitQuestion(tm.w.ctx, closed)
		})
	})

	tm.expectWaiting(t, "lead asks the user", 1, func() { tm.lead.mustCall("ask_user", map[string]any{"question": "要不要暗色模式？"}) })
	tm.expectWaiting(t, "thread completed closes its card", 0, func() {
		tm.b.must(200, "POST", "/api/threads/"+tm.thread.ID+"/complete", map[string]string{}, nil)
	})

	// The project's merge_policy is pr: a thread in review waits on its checks, not on the user.
	setStatus := func(status string) func() {
		return func() {
			tm.inTx(t, func(tx *core.Tx) error {
				_, err := core.SetThreadStatus(tm.w.ctx, tx, tm.thread.ID, status, "")
				return err
			})
		}
	}
	tm.expectWaiting(t, "thread enters review", 0, setStatus("review"))
	tm.expectWaiting(t, "its merge failed", 1, func() {
		tm.inTx(t, func(tx *core.Tx) error {
			return core.UpdateThread(tm.w.ctx, tx, tm.thread.ID, map[string]any{"merge_error": "checks failed"})
		})
	})
	tm.expectWaiting(t, "thread leaves review", 0, setStatus("running"))
	setStatus("review")()
	if sidebar, _ := tm.waitingCounts(t); sidebar != 1 {
		t.Fatalf("back in review with merge_error: sidebar waiting %d", sidebar)
	}
	tm.expectWaiting(t, "thread deleted", 0, func() { tm.b.must(204, "DELETE", "/api/threads/"+tm.thread.ID, nil, nil) })
}
