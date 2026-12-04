package engine_test

import (
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
)

// TestOfficeBoardQueue: the office board lists the project queue (pending tasks only); a task
// waiting for an unfinished dependency is locked, names that dependency and where it stands, and
// counts as waiting rather than claimable; a rework reservation names the member only while it
// holds. Employees carry their role order and instance number for the desk rows.
func TestOfficeBoardQueue(t *testing.T) {
	tm := sharedTeam(t)
	one, lead := tm.openThread(t, "One", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "first", "main": "做"})
	startTask(t, tm, "dev-1", "first")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "second", "main": "做", "depends_on": []string{"t1"},
		"dep_wait": "done"})

	office := tm.office(t)
	if len(office.Board.Queue) != 1 {
		t.Fatalf("queue %+v", office.Board.Queue)
	}
	want := orchapi.QueueCard{ThreadNo: one.No, ID: "t2", Role: "dev", Locked: true, Upstream: []orchapi.Upstream{{ID: "t1", State: "running"}}}
	if got := office.Board.Queue[0]; !reflect.DeepEqual(got, want) {
		t.Fatalf("card %+v, want %+v", got, want)
	}
	key := strconv.Itoa(one.No)
	if b := office.Board; b.Claimable != 0 || b.Waiting != 1 || b.Pool[key] != (orchapi.PoolCounts{Waiting: 1}) {
		t.Fatalf("claimable %d, waiting %d, pool %v", b.Claimable, b.Waiting, b.Pool)
	}

	db := tm.w.e.Core.Pool.Gorm(tm.w.ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	upstream := func() string {
		t.Helper()
		return cardOf(t, tm.office(t).Board, one.No, "t2").Upstream[0].State
	}
	exec(`UPDATE at_tasks SET status = 'review' WHERE thread_id = ? AND id = 't1'`, one.ID)
	if got := upstream(); got != "awaiting_merge" {
		t.Fatalf("reviewed, not queued: %q", got)
	}
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "gate", "main": "做"})
	exec(`UPDATE at_tasks SET kind = 'review', parent = 't1' WHERE thread_id = ? AND id = 't3'`, one.ID)
	if got := upstream(); got != "awaiting_merge" {
		t.Fatalf("a member's own review request is no gate: %q", got)
	}
	exec(`UPDATE at_tasks SET created_by = 'platform' WHERE thread_id = ? AND id = 't3'`, one.ID)
	if got := upstream(); got != "reviewing" {
		t.Fatalf("open gate: %q", got)
	}
	exec(`UPDATE at_tasks SET status = 'done' WHERE thread_id = ? AND id = 't3'`, one.ID)
	exec(`UPDATE at_tasks SET status = 'blocked' WHERE thread_id = ? AND id = 't1'`, one.ID)
	if got := upstream(); got != "blocked" {
		t.Fatalf("blocked: %q", got)
	}
	merge := func(id, repo, status string) {
		t.Helper()
		exec(`INSERT INTO at_merge_queue (id, thread_id, task_id, employee, head_branch, repo, status) VALUES (?, ?, 't1', 'dev-1', 'b', ?, ?)`, id, one.ID, repo, status)
	}
	merge("mq-a1", "o/a", "conflict")
	merge("mq-b1", "o/b", "merged")
	if got := upstream(); got != "merge_failed" {
		t.Fatalf("one repository's merge conflict: %q", got)
	}
	merge("mq-a2", "o/a", "cancelled")
	if got := upstream(); got != "blocked" {
		t.Fatalf("conflict superseded in its repository: %q", got)
	}
	exec(`UPDATE at_tasks SET status = 'done' WHERE thread_id = ? AND id = 't1'`, one.ID)
	exec(`UPDATE at_tasks SET ready_at = now() WHERE thread_id = ? AND id = 't2'`, one.ID)
	if b := tm.office(t).Board; b.Claimable != 1 || b.Waiting != 0 || cardOf(t, b, one.No, "t2").Upstream != nil {
		t.Fatalf("ready: claimable %d, waiting %d, card %+v", b.Claimable, b.Waiting, cardOf(t, b, one.No, "t2"))
	}
	exec(`UPDATE at_tasks SET reserved_for = 'dev-2', reserved_until = now() + interval '5 minutes' WHERE id = 't2'`)
	if got := cardOf(t, tm.office(t).Board, one.No, "t2").ReservedFor; got != "dev-2" {
		t.Fatalf("reserved_for %q", got)
	}
	exec(`UPDATE at_tasks SET reserved_until = now() - interval '1 minute' WHERE id = 't2'`)
	if got := cardOf(t, tm.office(t).Board, one.No, "t2").ReservedFor; got != "" {
		t.Fatalf("expired reservation still shown: %q", got)
	}

	dev1, dev2, lead1 := briefOf(t, office.Employees, "dev-1"), briefOf(t, office.Employees, "dev-2"), briefOf(t, office.Employees, "lead-1")
	if dev1.Instance != 1 || dev2.Instance != 2 || dev1.Sort != dev2.Sort || dev1.Sort <= lead1.Sort {
		t.Fatalf("desk order: dev-1 %d/%d dev-2 %d/%d lead-1 %d", dev1.Sort, dev1.Instance, dev2.Sort, dev2.Instance, lead1.Sort)
	}
}

// TestOfficeBoardSoftUpstream: a task waiting for submitted dependencies (the default) names only
// the ones not handed in yet: an upstream in review no longer holds it, while a task waiting for
// done still names it.
func TestOfficeBoardSoftUpstream(t *testing.T) {
	tm := sharedTeam(t)
	one, lead := tm.openThread(t, "Soft", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "first", "main": "做"})
	startTask(t, tm, "dev-1", "first")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "second", "main": "做"})
	startTask(t, tm, "dev-2", "second")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "soft", "main": "做", "depends_on": []string{"t1", "t2"}})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "hard", "main": "做", "depends_on": []string{"t1", "t2"},
		"dep_wait": "done"})
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Exec(`UPDATE at_tasks SET status = 'review' WHERE thread_id = ? AND id = 't1'`, one.ID).Error; err != nil {
		t.Fatal(err)
	}
	ids := func(id string) []string {
		var out []string
		for _, u := range cardOf(t, tm.office(t).Board, one.No, id).Upstream {
			out = append(out, u.ID)
		}
		return out
	}
	if got := ids("t3"); !slices.Equal(got, []string{"t2"}) {
		t.Fatalf("soft upstream %v", got)
	}
	if got := ids("t4"); !slices.Equal(got, []string{"t1", "t2"}) {
		t.Fatalf("hard upstream %v", got)
	}
}

func (tm *team) office(t *testing.T) orchapi.OfficeSnapshot {
	t.Helper()
	var office orchapi.OfficeSnapshot
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/office", nil, &office)
	return office
}

// TestOfficeBoardQueueOrder: the board lists each thread's queue in claim order (lower priority
// number first, then the longest waiting), at most 12 cards per thread so a later thread's cards
// still show; tasks of a paused thread are not claimable and leave the board; a task named to a
// retired member shows as the role's.
func TestOfficeBoardQueueOrder(t *testing.T) {
	tm := sharedTeam(t)
	one, lead1 := tm.openThread(t, "One", nil)
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "first", "main": "做"})
	startTask(t, tm, "dev-1", "first")
	for i := 0; i < 13; i++ {
		lead1.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "later", "main": "做", "depends_on": []string{"t1"}})
	}
	two, lead2 := tm.openThread(t, "Two", nil)
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "other", "main": "做"})
	startTask(t, tm, "dev-2", "other")
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "next", "main": "做", "depends_on": []string{"t1"}})

	db := tm.w.e.Core.Pool.Gorm(tm.w.ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE at_tasks SET priority = 500 WHERE thread_id = ? AND id = 't2'`, one.ID)
	exec(`UPDATE at_tasks SET priority = 1 WHERE thread_id = ? AND id = 't9'`, one.ID)

	board := tm.office(t).Board
	var ids []string
	perThread := map[int]int{}
	for _, c := range board.Queue {
		perThread[c.ThreadNo]++
		if c.ThreadNo == one.No {
			ids = append(ids, c.ID)
		}
	}
	if perThread[one.No] != 12 || perThread[two.No] != 1 {
		t.Fatalf("cards per thread %v", perThread)
	}
	if ids[0] != "t9" || ids[1] != "t3" || slices.Contains(ids, "t2") {
		t.Fatalf("thread #%d order %v", one.No, ids)
	}
	if board.Claimable != 0 || board.Waiting != 14 {
		t.Fatalf("claimable %d, waiting %d", board.Claimable, board.Waiting)
	}

	exec(`UPDATE at_tasks SET assignee = 'dev-9' WHERE thread_id = ? AND id = 't2'`, two.ID)
	if got := cardOf(t, tm.office(t).Board, two.No, "t2").Assignee; got != "" {
		t.Fatalf("retired member shown as assignee %q", got)
	}
	exec(`UPDATE at_tasks SET assignee = 'dev-1' WHERE thread_id = ? AND id = 't2'`, two.ID)
	if got := cardOf(t, tm.office(t).Board, two.No, "t2").Assignee; got != "dev-1" {
		t.Fatalf("named member %q", got)
	}

	exec(`UPDATE at_threads SET status = 'paused' WHERE id = ?`, two.ID)
	board = tm.office(t).Board
	for _, c := range board.Queue {
		if c.ThreadNo == two.No {
			t.Fatalf("paused thread's card on the board: %+v", c)
		}
	}
	if board.Claimable != 0 || board.Waiting != 13 || board.ByThread[strconv.Itoa(two.No)]["pending"] != 1 || len(board.Pool) != 1 {
		t.Fatalf("claimable %d, waiting %d, by thread %v, pool %v", board.Claimable, board.Waiting, board.ByThread, board.Pool)
	}
}

func cardOf(t *testing.T, b orchapi.Board, no int, id string) orchapi.QueueCard {
	t.Helper()
	for _, c := range b.Queue {
		if c.ThreadNo == no && c.ID == id {
			return c
		}
	}
	t.Fatalf("#%d %s not on the board %+v", no, id, b.Queue)
	return orchapi.QueueCard{}
}
