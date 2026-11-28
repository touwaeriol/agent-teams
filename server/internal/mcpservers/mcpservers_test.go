package mcpservers

import (
	"context"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestValidate: names avoid the session's own (platform, plugin_*); stdio needs a command, http a
// URL; normalizing drops the other transport's fields.
func TestValidate(t *testing.T) {
	ok := []Draft{
		{Name: "pg", Transport: Stdio, Command: "npx", Args: []string{"pg-mcp"}, Env: map[string]string{"DATABASE_URL": "postgres://x"}},
		{Name: "github", Transport: HTTP, URL: "https://api.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer x"}, Icon: "data:image/png;base64,iVBORw0KGgo="},
	}
	for _, d := range ok {
		Normalize(&d)
		if err := Validate(d); err != nil {
			t.Fatalf("%s: %v", d.Name, err)
		}
	}
	bad := map[string]Draft{
		"platform":    {Name: "platform", Transport: HTTP, URL: "https://x.io"},
		"plugin name": {Name: "plugin_x", Transport: HTTP, URL: "https://x.io"},
		"upper":       {Name: "PG", Transport: Stdio, Command: "x"},
		"no command":  {Name: "a", Transport: Stdio},
		"bad url":     {Name: "a", Transport: HTTP, URL: "ftp://x"},
		"transport":   {Name: "a", Transport: "ws", URL: "https://x.io"},
		"env key":     {Name: "a", Transport: Stdio, Command: "x", Env: map[string]string{"A B": "1"}},
		"icon":        {Name: "a", Transport: Stdio, Command: "x", Icon: "https://x.io/a.png"},
	}
	for label, d := range bad {
		Normalize(&d)
		if err := Validate(d); !IsProblem(err) {
			t.Fatalf("%s accepted: %v", label, err)
		}
	}
	d := Draft{Name: " web ", Transport: HTTP, URL: "https://x.io", Command: "x", Env: map[string]string{"A": "1"}}
	Normalize(&d)
	if d.Name != "web" || d.Command != "" || d.Env != nil {
		t.Fatalf("normalize %+v", d)
	}
}

// TestLibraryAndSession: servers are per user; env and header values are sealed (views show
// Masked, an update that sends Masked keeps them); a rename and a delete follow into the roles; the
// session gets the opened values, and read-only sessions only reading servers.
func TestLibraryAndSession(t *testing.T) {
	ctx := context.Background()
	pool, err := store.OpenPool(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1','a@x','h'), ('u2','b@x','h');
		INSERT INTO at_roles (id, user_id, tier, role, title, mcp_servers) VALUES ('r1','u1','member','dev','开发', ARRAY['pg','github','wiki'])`); err != nil {
		t.Fatal(err)
	}
	vault, err := credvault.New("test-secret-key-for-mcp-servers")
	if err != nil {
		t.Fatal(err)
	}
	pgDraft := Draft{Name: "pg", Transport: Stdio, Command: "npx", Args: []string{"pg-mcp"}, Env: map[string]string{"DATABASE_URL": "postgres://dev:pw@db/app", "PGSSL": "1"}}
	if _, err := Create(ctx, pool, nil, "u1", pgDraft); err != credvault.ErrNoKey {
		t.Fatalf("values without a vault: %v", err)
	}
	pg, err := Create(ctx, pool, vault, "u1", pgDraft)
	if err != nil {
		t.Fatal(err)
	}
	if pg.Env["DATABASE_URL"] != Masked || len(pg.Env) != 2 {
		t.Fatalf("view leaks values %+v", pg.Env)
	}
	if _, err := Create(ctx, pool, vault, "u1", Draft{Name: "pg", Transport: Stdio, Command: "x"}); !IsProblem(err) {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, err := Create(ctx, pool, vault, "u1", Draft{Name: "github", Transport: HTTP, URL: "https://api.example.com/mcp", ReadOnly: true,
		Headers: map[string]string{"Authorization": "Bearer ghp_x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(ctx, pool, nil, "u1", Draft{Name: "wiki", Transport: HTTP, URL: "https://wiki.example.com/mcp", ReadOnly: true}); err != nil {
		t.Fatalf("no values need no vault: %v", err)
	}
	if other, _ := List(ctx, pool, "u2"); len(other) != 0 {
		t.Fatalf("u2 sees %+v", other)
	}
	got, skipped, err := ForSession(ctx, pool, vault, "u1", []string{"pg", "github", "wiki", "gone"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got["pg"].Env["DATABASE_URL"] != "postgres://dev:pw@db/app" || got["github"].Headers["Authorization"] != "Bearer ghp_x" || len(skipped) != 0 {
		t.Fatalf("session servers %+v %+v", got, skipped)
	}
	if _, skipped, _ := ForSession(ctx, pool, nil, "u1", []string{"pg"}, false); len(skipped) != 1 {
		t.Fatalf("values that do not open: %+v", skipped)
	}
	ro, skipped, _ := ForSession(ctx, pool, vault, "u1", []string{"pg", "github"}, true)
	if len(ro) != 1 || ro["github"].ReadOnly == nil || !*ro["github"].ReadOnly || len(skipped) != 1 || skipped[0].Name != "pg" {
		t.Fatalf("read-only session %+v %+v", ro, skipped)
	}
	if other, _, _ := ForSession(ctx, pool, vault, "u2", []string{"pg"}, false); len(other) != 0 {
		t.Fatalf("u2 got %+v", other)
	}
	renamed := Draft{Name: "postgres", Transport: Stdio, Command: "npx", Env: map[string]string{"DATABASE_URL": Masked, "NEW": "2"}}
	if _, err := Update(ctx, pool, vault, "u1", pg.ID, renamed); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := ForSession(ctx, pool, vault, "u1", []string{"postgres"}, false); len(got["postgres"].Env) != 2 || got["postgres"].Env["DATABASE_URL"] != "postgres://dev:pw@db/app" || got["postgres"].Env["NEW"] != "2" {
		t.Fatalf("masked value not kept: %+v", got["postgres"].Env)
	}
	if picks := rolePicks(t, ctx, pool); picks != "{postgres,github,wiki}" {
		t.Fatalf("roles after rename %s", picks)
	}
	if err := Delete(ctx, pool, "u2", pg.ID); err != ErrNotFound {
		t.Fatalf("u2 delete: %v", err)
	}
	if err := Delete(ctx, pool, "u1", pg.ID); err != nil {
		t.Fatal(err)
	}
	if picks := rolePicks(t, ctx, pool); picks != "{github,wiki}" {
		t.Fatalf("roles after delete %s", picks)
	}
}

func rolePicks(t *testing.T, ctx context.Context, pool store.DB) string {
	t.Helper()
	var picks string
	if err := store.QueryRow(ctx, pool, `SELECT mcp_servers::text FROM at_roles WHERE id = 'r1'`).Scan(&picks); err != nil {
		t.Fatal(err)
	}
	return picks
}
