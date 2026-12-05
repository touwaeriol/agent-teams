package store_test

import (
	"context"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestDeleteWithRunSessions: deleting a thread, a project or a user whose thread has a sub-agent
// run with a session succeeds even when the session row was written earlier in the same
// transaction (closing sessions before the delete, as DeleteThread does). The delete reaches the
// session through run_id and through thread_id; with thread_id SET NULL, PostgreSQL re-checked
// the run_id key of the updated row against the run deleted in the same statement (00860).
func TestDeleteWithRunSessions(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i, del := range []string{
		`DELETE FROM at_conversations WHERE id = $3`,
		`DELETE FROM at_projects WHERE id = $2`,
		`DELETE FROM at_users WHERE id = $1`,
	} {
		u, err := s.CreateUser(ctx, string(rune('a'+i))+"@example.com", "h")
		if err != nil {
			t.Fatal(err)
		}
		p := string(rune('a' + i))
		r := strings.NewReplacer("$1", "'"+u.ID+"'", "$2", "'p"+p+"'", "$3", "'th"+p+"'", "$4", "'ar"+p+"'")
		// One Exec: one implicit transaction, like the delete paths.
		q := r.Replace(`INSERT INTO at_projects (id, user_id, name, delivery) VALUES ($2, $1, 'p', '{}');
			INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ($3, $1, 't', $2, 'thread');
			INSERT INTO at_threads (id, project_id, user_id, no, title, status) VALUES ($3, $2, $1, 1, 't', 'running');
			INSERT INTO at_agent_runs (id, thread_id, project_id, user_id, handle, def_kind, def_name, instruction, status)
				VALUES ($4, $3, $2, $1, 'a1', 'role', 'dev', 'x', 'running');
			INSERT INTO at_agent_sessions (id, run_id, thread_id, runtime, cwd, state) VALUES ('as_' || $4, $4, $3, 'claude', '/w', 'idle')`)
		if _, err := store.Exec(ctx, s.Pool, q); err != nil {
			t.Fatalf("seed: %v", err)
		}
		q = r.Replace(`UPDATE at_agent_sessions SET state = 'closed' WHERE run_id = $4; ` + del)
		if _, err := store.Exec(ctx, s.Pool, q); err != nil {
			t.Fatalf("%s: %v", del, err)
		}
	}
	var n int
	if err := store.QueryRow(ctx, s.Pool, `SELECT (SELECT count(*) FROM at_agent_sessions) + (SELECT count(*) FROM at_agent_runs)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("left %d rows (%v)", n, err)
	}
}
