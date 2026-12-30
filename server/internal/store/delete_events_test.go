package store_test

import (
	"context"
	"slices"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestDeleteDropsEventLogs: the event logs (partitioned, no foreign key) of a deleted project or
// of a deleted user's projects go with them; another user's stay. Their browser profiles are noted.
func TestDeleteDropsEventLogs(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	seed := func(email string, projects ...string) string {
		u, err := s.CreateUser(ctx, email, "h")
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range projects {
			for _, q := range []struct {
				sql  string
				args []any
			}{
				{`INSERT INTO at_projects (id, user_id, name) VALUES ($1, $2, $1)`, []any{p, u.ID}},
				{`INSERT INTO at_events (project_id, seq, type, payload) VALUES ($1, 1, 'message', '{}')`, []any{p}},
				{`INSERT INTO at_status_events (project_id, seq, employee_id, tier, role, state)
					VALUES ($1, 1, 'e', 'member', 'dev', 'idle')`, []any{p}},
				{`INSERT INTO at_browsers (id, user_id, project_id, kind) VALUES ('b' || $1, $2, $1, 'project')`, []any{p, u.ID}},
			} {
				if _, err := store.Exec(ctx, s.Pool, q.sql, q.args...); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
		}
		return u.ID
	}
	gone := seed("a@example.com", "pa1", "pa2")
	kept := seed("bb@example.com", "pb1", "pb2")
	if err := s.DeleteUser(ctx, gone); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProject(ctx, kept, "pb1"); err != nil {
		t.Fatal(err)
	}
	left, err := store.Strings(ctx, s.Pool, `SELECT project_id FROM at_events UNION ALL SELECT project_id FROM at_status_events`)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 2 || left[0] != "pb2" || left[1] != "pb2" {
		t.Fatalf("left %v", left)
	}
	profiles, err := store.Strings(ctx, s.Pool, `SELECT project_id FROM at_browser_left_profiles ORDER BY 1`)
	if err != nil || !slices.Equal(profiles, []string{"pa1", "pa2", "pb1"}) {
		t.Fatalf("browser profiles to remove %v %v", profiles, err)
	}
}
