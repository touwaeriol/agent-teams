package engine_test

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// parallelTeam is a project with devs dev-1 … dev-<devs> on one node, no thread yet.
func parallelTeam(t *testing.T, devs int) *team {
	t.Helper()
	w := newWorld(t, nil)
	tm := &team{w: w, b: w.signUp("parallel@example.com")}
	var node nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		if roles.Roles[i].Role == "dev" {
			roles.Roles[i].Count = devs
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	tm.projectID, tm.token = project.ID, node.Token
	tm.n = w.connect(node.Token, nodetest.Options{})
	return tm
}

// parallelNotes counts the low-parallelism notes of the thread.
func (tm *team) parallelNotes(t *testing.T, threadID string) int {
	t.Helper()
	return tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND (meta->>'parallel')::boolean`, threadID)
}

// leadTurnEnds reports the end of a lead turn and waits until the platform handled it.
func (tm *team) leadTurnEnds(t *testing.T, lead *fakeAgent) {
	t.Helper()
	before := tm.count(t, `SELECT count(*) FROM at_usage WHERE session_id = ?`, lead.session)
	lead.turnEnded(1000, 200000)
	eventually(t, "lead turn recorded", func() bool {
		return tm.count(t, `SELECT count(*) FROM at_usage WHERE session_id = ?`, lead.session) > before
	})
}

// TestParallelNote: with one task moving, two devs idle and the plan open, the lead's turn end
// brings one note, not again for the same state; two moving tasks bring none; a task done that
// leaves a new single task brings another; a plan all done brings none.
func TestParallelNote(t *testing.T) {
	tm := parallelTeam(t, 3)
	th, lead := tm.openThread(t, "One", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "build the api", "main": "做"})
	dev1, _ := startTask(t, tm, "dev-1", "build the api")

	tm.leadTurnEnds(t, lead)
	note := lead.expectSend("只有 dev-1（t1）在干活")
	if n := tm.parallelNotes(t, th.ID); n != 1 {
		t.Fatalf("notes after the first turn = %d", n)
	}
	r := newestEvent(t, tm.w, th.ID, "（平台）现在只有 dev-1（t1）在干活", core.EventCheck)
	if r.To != "lead-1" {
		t.Fatalf("note to %q: %s", r.To, note.Text)
	}
	tm.leadTurnEnds(t, lead)
	if n := tm.parallelNotes(t, th.ID); n != 1 {
		t.Fatalf("same state noted again: %d", n)
	}

	// Two tasks moving: no note.
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "write the docs", "main": "做"})
	startTask(t, tm, "dev-2", "write the docs")
	tm.leadTurnEnds(t, lead)
	if n := tm.parallelNotes(t, th.ID); n != 1 {
		t.Fatalf("noted with two moving tasks: %d", n)
	}

	// t1 done leaves t2 alone: a new state, noted on the done event.
	dev1.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "api done"})
	lead.expectSend("只有 dev-2（t2）在干活")
	if n := tm.parallelNotes(t, th.ID); n != 2 {
		t.Fatalf("notes after t1 done = %d", n)
	}

	// The plan all done: nothing to parallelize.
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}})
	tm.leadTurnEnds(t, lead)
	if n := tm.parallelNotes(t, th.ID); n != 2 {
		t.Fatalf("noted with the plan done: %d", n)
	}
}

// TestParallelNoteNeedsIdleMembers: one task moving with a single idle dev brings no note.
func TestParallelNoteNeedsIdleMembers(t *testing.T) {
	tm := parallelTeam(t, 2)
	th, lead := tm.openThread(t, "One", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "build the api", "main": "做"})
	startTask(t, tm, "dev-1", "build the api")
	tm.leadTurnEnds(t, lead)
	if n := tm.parallelNotes(t, th.ID); n != 0 {
		t.Fatalf("noted with one idle dev: %d", n)
	}
}
