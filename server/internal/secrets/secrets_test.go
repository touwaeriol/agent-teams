package secrets

import (
	"context"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestRefsAndExpand: ${secret:NAME} references are found once each and replaced; unknown names stay.
func TestRefsAndExpand(t *testing.T) {
	if got := Refs("Bearer ${secret:GH}", "${secret:GH}-${secret:PG_URL}", "${secret:lower}"); len(got) != 2 || got[0] != "GH" || got[1] != "PG_URL" {
		t.Fatalf("refs %v", got)
	}
	out, missing := Expand("a=${secret:A} b=${secret:B}", map[string]string{"A": "1"})
	if out != "a=1 b=${secret:B}" || len(missing) != 1 || missing[0] != "B" {
		t.Fatalf("expand %q %v", out, missing)
	}
}

// TestStore: values are sealed per user and name, replaced in place, never listed, and opened
// only for the owner; names and empty values are checked; no key means nothing is stored.
func TestStore(t *testing.T) {
	ctx := context.Background()
	pool, err := store.OpenPool(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1','a@x','h'), ('u2','b@x','h')`); err != nil {
		t.Fatal(err)
	}
	v, _ := credvault.New("test-secret-key-for-secrets")
	if _, err := Put(ctx, pool, v, "u1", "GH_TOKEN", "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := Put(ctx, pool, v, "u1", "GH_TOKEN", "two"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{"gh", "x"}, {"GH", ""}, {"1GH", "x"}} {
		if _, err := Put(ctx, pool, v, "u1", bad[0], bad[1]); !IsProblem(err) {
			t.Fatalf("%v accepted: %v", bad, err)
		}
	}
	if _, err := Put(ctx, pool, &credvault.Vault{}, "u1", "X", "y"); err != credvault.ErrNoKey {
		t.Fatalf("no key: %v", err)
	}
	list, _ := List(ctx, pool, "u1")
	if len(list) != 1 || list[0].Name != "GH_TOKEN" {
		t.Fatalf("list %+v", list)
	}
	vals, err := Values(ctx, pool, v, "u1", []string{"GH_TOKEN", "NOPE"})
	if err != nil || len(vals) != 1 || vals["GH_TOKEN"] != "two" {
		t.Fatalf("values %v %v", vals, err)
	}
	if other, _ := Values(ctx, pool, v, "u2", []string{"GH_TOKEN"}); len(other) != 0 {
		t.Fatalf("u2 opened %v", other)
	}
	var raw string
	if err := store.QueryRow(ctx, pool, `SELECT sealed::text FROM at_secrets WHERE user_id = 'u1'`).Scan(&raw); err != nil || len(raw) < 20 {
		t.Fatalf("sealed %q %v", raw, err)
	}
	if _, err := store.Exec(ctx, pool, `INSERT INTO at_secrets (id, user_id, name, sealed) SELECT 'sec_copy', 'u2', name, sealed FROM at_secrets WHERE user_id = 'u1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := Values(ctx, pool, v, "u2", []string{"GH_TOKEN"}); err == nil {
		t.Fatal("a value copied to another user must not open")
	}
	if err := Delete(ctx, pool, "u1", "GH_TOKEN"); err != nil {
		t.Fatal(err)
	}
	if err := Delete(ctx, pool, "u1", "GH_TOKEN"); err != ErrNotFound {
		t.Fatalf("second delete: %v", err)
	}
}
