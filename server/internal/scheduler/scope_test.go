package scheduler

import (
	"context"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestScopeNote: a reviewer's brief on a branch that carries an upstream task names that upstream
// as out of scope and the task's own range with the files the platform computed; without them
// (not computed yet, or compare failed) it names the range in words; a branch without upstreams
// adds nothing. A rework round's range (from the first round's base) says that files the rework
// sync brought in may be listed.
func TestScopeNote(t *testing.T) {
	ctx := context.Background()
	pool, err := store.OpenPool(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cs := core.New(pool, nil)
	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
		INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A')`); err != nil {
		t.Fatal(err)
	}
	var th core.Thread
	if err := cs.InTx(ctx, func(tx *core.Tx) error {
		th, err = core.CreateThread(ctx, tx, core.NewThread{ProjectID: "p1", UserID: "u1", Title: "T"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := store.Exec(ctx, pool, sql, th.ID); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO at_tasks (conversation_id, id, thread_id, assignee, role, claimed_by, instruction, depends_on, dep_wait, status, pushed, sync, created_by) VALUES
		($1, 't1', $1, 'dev', 'dev', 'dev-1', 'up', '[]', 'submitted', 'review', '{"o/r": "aaaaaaaa11"}', '{}', 'lead'),
		($1, 't2', $1, 'dev', 'dev', 'dev-2', 'down', '["t1"]', 'submitted', 'review', '{"o/r": "cccccccc33"}', '{"o/r": {"action": "merged", "head_sha": "bbbbbbbb22"}}', 'lead'),
		($1, 't3', $1, 'reviewer', 'reviewer', 'reviewer-1', 'gate', '[]', 'submitted', 'claimed', '{}', '{}', 'platform'),
		($1, 't4', $1, 'dev', 'dev', 'dev-3', 'alone', '[]', 'submitted', 'review', '{"o/r": "dddddddd44"}', '{}', 'lead'),
		($1, 't5', $1, 'reviewer', 'reviewer', 'reviewer-2', 'gate', '[]', 'submitted', 'claimed', '{}', '{}', 'platform')`)
	exec(`UPDATE at_tasks SET kind = 'review', parent = CASE id WHEN 't3' THEN 't2' ELSE 't4' END WHERE conversation_id = $1 AND id IN ('t3', 't5')`)
	note := func(gate string) string {
		t.Helper()
		var b strings.Builder
		if err := cs.InTx(ctx, func(tx *core.Tx) error {
			g, err := core.TaskByID(ctx, tx, th.ID, gate)
			if err != nil {
				return err
			}
			return scopeNote(ctx, tx, &b, g)
		}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}

	got := note("t3")
	for _, want := range []string{"上游 t1（dev-1，review）@aaaaaaaa", "不在本次审查范围", "o/r：bbbbbbbb..cccccccc（平台没能列出文件"} {
		if !strings.Contains(got, want) {
			t.Fatalf("not computed: lacks %q in %s", want, got)
		}
	}
	exec(`UPDATE at_tasks SET review_scope = '{"o/r": {"base": "bbbbbbbb22", "head": "cccccccc33", "files": ["a.go", "b.go"]}}' WHERE conversation_id = $1 AND id = 't2'`)
	if got := note("t3"); !strings.Contains(got, "o/r：bbbbbbbb..cccccccc，改动的文件：a.go、b.go") {
		t.Fatalf("computed: %s", got)
	}
	exec(`UPDATE at_tasks SET review_scope = '{"o/r": {"base": "bbbbbbbb22", "head": "", "files": []}}' WHERE conversation_id = $1 AND id = 't2'`)
	if got := note("t3"); !strings.Contains(got, "o/r：bbbbbbbb..cccccccc（平台没能列出文件") {
		t.Fatalf("compare failed: %s", got)
	}
	exec(`UPDATE at_tasks SET review_scope = '{"o/r": {"base": "eeeeeeee55", "head": "ffffffff66", "files": ["old.go"]}}' WHERE conversation_id = $1 AND id = 't2'`)
	if got := note("t3"); strings.Contains(got, "old.go") || !strings.Contains(got, "o/r：eeeeeeee..cccccccc（平台没能列出文件") {
		t.Fatalf("stale scope of an earlier round: %s", got)
	}
	exec(`UPDATE at_tasks SET review_scope = '{"o/r": {"base": "eeeeeeee55", "head": "cccccccc33", "files": ["a.go"]}}' WHERE conversation_id = $1 AND id = 't2'`)
	if got := note("t3"); !strings.Contains(got, "o/r：eeeeeeee..cccccccc，改动的文件：a.go（返工轮") || !strings.Contains(got, "同步带入的文件可能也在列表里") {
		t.Fatalf("rework round: %s", got)
	}
	if got := note("t5"); got != "" {
		t.Fatalf("no upstream: %q", got)
	}
}
