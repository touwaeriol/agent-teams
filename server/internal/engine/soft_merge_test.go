package engine_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// softTask puts a member's task straight into a thread: status, soft dependencies and the commit
// it pushed to its member branch (the fake GitHub gets the branch).
func (tm *team) softTask(t *testing.T, gh *fakeGitHub, th core.ThreadView, id, member, status, sha string, deps ...string) {
	t.Helper()
	branch := "thread/1/" + member
	pushed := "{}"
	if sha != "" {
		pushed = fmt.Sprintf(`{"o/r": %q}`, sha)
		gh.setRef(branch, sha)
	}
	if deps == nil {
		deps = []string{}
	}
	tm.sql(t, `INSERT INTO at_tasks (conversation_id, id, thread_id, assignee, role, claimed_by, kind, instruction, depends_on, dep_wait,
		status, branch, pushed, created_by) VALUES ($1, $2, $1, 'dev', 'dev', $3, 'work', $2, to_jsonb($4::text[]), $5, $6, $7, $8::jsonb, 'lead')`,
		th.ID, id, member, deps, core.DepWaitSubmitted, status, branch, pushed)
}

// gate puts a platform review gate on task parent.
func (tm *team) gate(t *testing.T, th core.ThreadView, id, parent, status string) {
	t.Helper()
	tm.sql(t, `INSERT INTO at_tasks (conversation_id, id, thread_id, assignee, role, kind, instruction, depends_on, status, parent, created_by)
		VALUES ($1, $2, $1, 'reviewer', 'reviewer', 'review', 'review', '[]', $3, $4, 'platform')`, th.ID, id, status, parent)
}

// mergedBefore reports whether the fake GitHub merged branch a before branch b.
func mergedBefore(gh *fakeGitHub, a, b string) bool {
	log := gh.mergeLog()
	at := func(branch string) int {
		return slices.IndexFunc(log, func(m string) bool { return strings.HasPrefix(m, "o/r:"+branch+"→") })
	}
	i, j := at(a), at(b)
	return i >= 0 && j >= 0 && i < j
}

// TestSoftUpstreamQueuedFirst: enqueue_merge of a task whose branch carries a handed-in upstream
// with no open gate (here: no gate at all, a project without review) queues that upstream first
// by itself, so the upstream merges before it.
func TestSoftUpstreamQueuedFirst(t *testing.T) {
	tm, gh, th, lead := reviewedTeam(t, "soft-first@example.com")
	tm.softTask(t, gh, th, "t1", "dev-1", "review", "sha-up")
	tm.softTask(t, gh, th, "t2", "dev-2", "review", "sha-down", "t1")

	res := lead.mustCall("enqueue_merge", map[string]any{"task_id": "t2"})
	if text := fmt.Sprint(res.Content); !strings.Contains(text, "merge queue") {
		t.Fatalf("enqueue t2: %s", text)
	}
	if task := tm.taskRow(t, th.ID, "t1"); task.Status != "merging" && task.Status != "done" {
		t.Fatalf("upstream t1 not queued with t2: %s", task.Status)
	}
	eventually(t, "both merged", func() bool {
		return tm.taskRow(t, th.ID, "t1").Status == "done" && tm.taskRow(t, th.ID, "t2").Status == "done"
	})
	if !mergedBefore(gh, "thread/1/dev-1", "thread/1/dev-2") {
		t.Fatalf("merge order %v", gh.mergeLog())
	}
}

// TestSoftUpstreamRefusals: while an upstream's review gate is open, enqueue_merge refuses the
// downstream and every later task of the same member (its branch carries the upstream too), and
// queues nothing; a cancelled upstream refuses them with the way out (revert, then drop the
// dependency): set_task_deps may drop it from a task already in review but adds nothing there,
// and once dropped the branch is taken again.
func TestSoftUpstreamRefusals(t *testing.T) {
	tm, gh, th, lead := reviewedTeam(t, "soft-refuse@example.com")
	tm.softTask(t, gh, th, "t1", "dev-1", "review", "sha-up")
	tm.gate(t, th, "t2", "t1", "pending")
	tm.softTask(t, gh, th, "t3", "dev-2", "review", "sha-down", "t1")
	tm.softTask(t, gh, th, "t4", "dev-2", "review", "sha-later")

	refused := func(task, want string) {
		t.Helper()
		res := lead.call("enqueue_merge", map[string]any{"task_id": task})
		if text := fmt.Sprint(res.Content); res.Ok || !strings.Contains(text, want) {
			t.Fatalf("enqueue %s: ok=%v %s", task, res.Ok, text)
		}
	}
	refused("t3", "上游 t1（dev-1）的审查关还没结束")
	refused("t4", "上游 t1（dev-1）的审查关还没结束")
	if task := tm.taskRow(t, th.ID, "t1"); task.Status != "review" {
		t.Fatalf("t1 queued by a refused call: %s", task.Status)
	}

	tm.sql(t, `UPDATE at_tasks SET status = 'cancelled' WHERE thread_id = $1 AND id IN ('t1', 't2')`, th.ID)
	refused("t4", "请 dev-2 在分支上 revert t1 的提交，再用 set_task_deps 把 t1 从 t3 的依赖里删掉")
	res := lead.call("set_task_deps", map[string]any{"task_id": "t4", "depends_on": []string{"t3"}})
	if text := fmt.Sprint(res.Content); res.Ok || !strings.Contains(text, "只能删依赖") {
		t.Fatalf("adding a dependency to a task in review: ok=%v %s", res.Ok, text)
	}
	lead.mustCall("set_task_deps", map[string]any{"task_id": "t3", "depends_on": []string{}})
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t4"})
	if task := tm.taskRow(t, th.ID, "t4"); task.Status != "merging" && task.Status != "done" {
		t.Fatalf("t4 after the dependency was dropped: %s", task.Status)
	}
}

// TestMergeLoopReleasesDownstreamOfFailedUpstream: a downstream queued while its upstream was
// merging is cancelled by the merge loop once the upstream's merge failed (no active entry ahead):
// the task goes back to blocked, the lead is told, and the entries behind it still merge.
func TestMergeLoopReleasesDownstreamOfFailedUpstream(t *testing.T) {
	tm, gh, th, lead := reviewedTeam(t, "soft-loop@example.com")
	tm.softTask(t, gh, th, "t1", "dev-1", "merging", "sha-up")
	tm.sql(t, `INSERT INTO at_merge_queue (id, thread_id, task_id, employee, head_branch, repo, status)
		VALUES ('mq-up', $1, 't1', 'dev-1', 'thread/1/dev-1', 'o/r', 'conflict')`, th.ID)
	tm.softTask(t, gh, th, "t2", "dev-2", "review", "sha-down", "t1")
	tm.softTask(t, gh, th, "t3", "dev-3", "review", "sha-other")

	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t2"})
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t3"})
	note := lead.expectSend("上游未合并")
	if !strings.Contains(note.Text, "上游 t1（dev-1）还没合并（merging）") {
		t.Fatalf("lead note %s", note.Text)
	}
	eventually(t, "t2 blocked, t3 merged", func() bool {
		return tm.taskRow(t, th.ID, "t2").Status == "blocked" && tm.taskRow(t, th.ID, "t3").Status == "done"
	})
	if slices.ContainsFunc(gh.mergeLog(), func(m string) bool { return strings.HasPrefix(m, "o/r:thread/1/dev-2→") }) {
		t.Fatalf("t2 merged without its upstream: %v", gh.mergeLog())
	}
}

// TestReviewScopeRecorded: after a task on a branch carrying an upstream is handed in, the
// platform records per repository its own range (sync head to push) and the files compare lists;
// a failed compare keeps only the base (the brief then names the range in words); rework keeps the
// first round's base.
func TestReviewScopeRecorded(t *testing.T) {
	tm, gh, th, _ := reviewedTeam(t, "soft-scope@example.com")
	tm.softTask(t, gh, th, "t1", "dev-1", "review", "sha-up")
	tm.softTask(t, gh, th, "t2", "dev-2", "review", "sha-down", "t1")
	tm.sql(t, `UPDATE at_tasks SET sync = '{"o/r": {"action": "merged", "head_sha": "sha-synced"}}' WHERE thread_id = $1 AND id = 't2'`, th.ID)

	gh.mu.Lock()
	gh.compareFail = true
	gh.mu.Unlock()
	if err := tm.w.e.Delivery.RecordScope(tm.w.ctx, th.ID, "t2"); err != nil {
		t.Fatal(err)
	}
	if got := tm.taskRow(t, th.ID, "t2").ReviewScope["o/r"]; got.Base != "sha-synced" || got.Head != "" {
		t.Fatalf("scope after a failed compare: %+v", got)
	}
	gh.mu.Lock()
	gh.compareFail = false
	gh.mu.Unlock()
	if err := tm.w.e.Delivery.RecordScope(tm.w.ctx, th.ID, "t2"); err != nil {
		t.Fatal(err)
	}
	got := tm.taskRow(t, th.ID, "t2").ReviewScope["o/r"]
	if got.Base != "sha-synced" || got.Head != "sha-down" || !slices.Equal(got.Files, []string{"src/sha-synced...sha-down.go"}) {
		t.Fatalf("scope %+v", got)
	}

	// Rework: the new claim's sync head already holds the first round; the range keeps its base.
	tm.sql(t, `UPDATE at_tasks SET sync = '{"o/r": {"action": "current", "head_sha": "sha-down"}}', pushed = '{"o/r": "sha-fixed"}'
		WHERE thread_id = $1 AND id = 't2'`, th.ID)
	if err := tm.w.e.Delivery.RecordScope(tm.w.ctx, th.ID, "t2"); err != nil {
		t.Fatal(err)
	}
	if got := tm.taskRow(t, th.ID, "t2").ReviewScope["o/r"]; got.Base != "sha-synced" || got.Head != "sha-fixed" ||
		!slices.Equal(got.Files, []string{"src/sha-synced...sha-fixed.go"}) {
		t.Fatalf("rework scope %+v", got)
	}
	// A failed compare on the next round keeps the range without files (not the stale list).
	gh.mu.Lock()
	gh.compareFail = true
	gh.mu.Unlock()
	tm.sql(t, `UPDATE at_tasks SET pushed = '{"o/r": "sha-again"}' WHERE thread_id = $1 AND id = 't2'`, th.ID)
	if err := tm.w.e.Delivery.RecordScope(tm.w.ctx, th.ID, "t2"); err != nil {
		t.Fatal(err)
	}
	if got := tm.taskRow(t, th.ID, "t2").ReviewScope["o/r"]; got.Base != "sha-synced" || got.Head != "" || len(got.Files) != 0 {
		t.Fatalf("scope after a failed compare %+v", got)
	}
}

// TestBranchesCarryingEachOther: dev-1 does t1, dev-2 t2 on it, dev-1 then t3 on t2: dev-1's
// branch carries t2 and dev-2's carries t1. Queuing t1 queues t2 first; the merge loop lets the
// first of the two merge (the other is queued behind it) and both end merged.
func TestBranchesCarryingEachOther(t *testing.T) {
	tm, gh, th, lead := reviewedTeam(t, "soft-mutual@example.com")
	tm.softTask(t, gh, th, "t1", "dev-1", "review", "sha-a")
	tm.softTask(t, gh, th, "t2", "dev-2", "review", "sha-b", "t1")
	tm.softTask(t, gh, th, "t3", "dev-1", "running", "", "t2")
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t1"})
	eventually(t, "t1 and t2 merged", func() bool {
		return tm.taskRow(t, th.ID, "t1").Status == "done" && tm.taskRow(t, th.ID, "t2").Status == "done"
	})
	if !mergedBefore(gh, "thread/1/dev-2", "thread/1/dev-1") {
		t.Fatalf("merge order %v", gh.mergeLog())
	}
}

// TestUpstreamQueuedOnce: an upstream reached twice in one enqueue_merge (directly, and through
// another upstream's branch) gets one merge entry.
func TestUpstreamQueuedOnce(t *testing.T) {
	tm, gh, th, lead := reviewedTeam(t, "soft-once@example.com")
	tm.softTask(t, gh, th, "t1", "dev-2", "review", "sha-u2")
	tm.softTask(t, gh, th, "t2", "dev-3", "review", "sha-u")
	tm.softTask(t, gh, th, "t3", "dev-2", "running", "", "t2")
	tm.softTask(t, gh, th, "t4", "dev-1", "review", "sha-down", "t1", "t2")
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t4"})
	var n int
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Raw(`SELECT count(*) FROM at_merge_queue WHERE thread_id = ? AND task_id = 't2'`, th.ID).
		Scan(&n).Error; err != nil || n != 1 {
		t.Fatalf("t2 entries %d %v", n, err)
	}
}

// TestCarryingEachOtherAfterConflict: the first of two branches carrying each other conflicts. Its
// fix task stands in for it: the other entry is cancelled until the fix is handed in (the refusal
// names the fix), then enqueue_merge of the fix queues the other first and both tasks end merged.
func TestCarryingEachOtherAfterConflict(t *testing.T) {
	tm, gh, th, lead := reviewedTeam(t, "soft-mutual-fix@example.com")
	tm.softTask(t, gh, th, "t1", "dev-1", "review", "sha-a")
	tm.softTask(t, gh, th, "t2", "dev-2", "review", "sha-b", "t1")
	tm.softTask(t, gh, th, "t3", "dev-1", "running", "", "t2")
	gh.setConflict("o/r", "thread/1/dev-2", true)
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t1"})
	var fix string
	eventually(t, "t2 conflicted, t1 released", func() bool {
		_ = tm.w.e.Core.Pool.Gorm(tm.w.ctx).Raw(`SELECT id FROM at_tasks WHERE thread_id = ? AND kind = 'fix' AND parent = 't2'`, th.ID).Scan(&fix).Error
		return fix != "" && tm.taskRow(t, th.ID, "t1").Status == "blocked" && tm.taskRow(t, th.ID, "t2").Status == "blocked"
	})
	if note := lead.expectSend("上游未合并"); !strings.Contains(note.Text, "它的修复任务 "+fix) {
		t.Fatalf("lead note %s", note.Text)
	}
	res := lead.call("enqueue_merge", map[string]any{"task_id": "t1"})
	if text := fmt.Sprint(res.Content); res.Ok || !strings.Contains(text, "上游 t2 合并没成功，它的修复任务 "+fix) {
		t.Fatalf("enqueue t1 before the fix is handed in: ok=%v %s", res.Ok, text)
	}

	gh.setConflict("o/r", "thread/1/dev-2", false)
	gh.setRef("thread/1/dev-2", "sha-b2")
	tm.sql(t, `UPDATE at_tasks SET status = 'review', claimed_by = 'dev-2', reserved_for = '', branch = 'thread/1/dev-2',
		pushed = '{"o/r": "sha-b2"}' WHERE thread_id = $1 AND id = $2`, th.ID, fix)
	lead.mustCall("enqueue_merge", map[string]any{"task_id": fix})
	eventually(t, "t1, t2 and the fix merged", func() bool {
		return tm.taskRow(t, th.ID, "t1").Status == "done" && tm.taskRow(t, th.ID, "t2").Status == "done" &&
			tm.taskRow(t, th.ID, fix).Status == "done"
	})
}

// TestUpstreamFixOfFix: an upstream's fix that conflicts again gets a fix of its own. The newest
// fix stands in for the upstream (named by the member it is reserved for while unclaimed), and
// enqueue_merge of the downstream once it is handed in queues it first: everything ends merged.
func TestUpstreamFixOfFix(t *testing.T) {
	tm, gh, th, lead := reviewedTeam(t, "soft-fix-chain@example.com")
	tm.softTask(t, gh, th, "t1", "dev-2", "review", "sha-up")
	tm.softTask(t, gh, th, "t2", "dev-1", "review", "sha-down", "t1")
	gh.setConflict("o/r", "thread/1/dev-2", true)
	fixOf := func(parent string) string {
		t.Helper()
		var id string
		eventually(t, "fix of "+parent, func() bool {
			_ = tm.w.e.Core.Pool.Gorm(tm.w.ctx).Raw(`SELECT id FROM at_tasks WHERE thread_id = ? AND kind = 'fix' AND parent = ?`, th.ID, parent).Scan(&id).Error
			return id != ""
		})
		return id
	}
	handIn := func(id, sha string) {
		t.Helper()
		gh.setRef("thread/1/dev-2", sha)
		tm.sql(t, `UPDATE at_tasks SET status = 'review', claimed_by = 'dev-2', reserved_for = '', branch = 'thread/1/dev-2',
			pushed = jsonb_build_object('o/r', $3::text) WHERE thread_id = $1 AND id = $2`, th.ID, id, sha)
	}
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t1"})
	f := fixOf("t1")
	handIn(f, "sha-fix")
	lead.mustCall("enqueue_merge", map[string]any{"task_id": f})
	f2 := fixOf(f)
	eventually(t, "the fix blocked", func() bool { return tm.taskRow(t, th.ID, f).Status == "blocked" })
	tm.sql(t, `UPDATE at_tasks SET claimed_by = '', status = 'pending', reserved_for = 'dev-2' WHERE thread_id = $1 AND id = $2`, th.ID, f2)

	res := lead.call("enqueue_merge", map[string]any{"task_id": "t2"})
	if text := fmt.Sprint(res.Content); res.Ok || !strings.Contains(text, "上游 t1 合并没成功，它的修复任务 "+f2+"（dev-2）") {
		t.Fatalf("enqueue t2 while the fix of the fix is open: ok=%v %s", res.Ok, text)
	}
	gh.setConflict("o/r", "thread/1/dev-2", false)
	handIn(f2, "sha-fix2")
	lead.mustCall("enqueue_merge", map[string]any{"task_id": "t2"})
	eventually(t, "all merged", func() bool {
		for _, id := range []string{"t1", f, f2, "t2"} {
			if tm.taskRow(t, th.ID, id).Status != "done" {
				t.Logf("%s %s", id, tm.taskRow(t, th.ID, id).Status)
				return false
			}
		}
		return true
	})
}
