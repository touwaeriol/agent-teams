package mcpservers

import (
	"context"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/secrets"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestValidate: names avoid the session's own (platform, plugin_*); stdio needs a command, http a
// URL; normalizing drops the other transport's fields.
func TestValidate(t *testing.T) {
	ok := []Draft{
		{Name: "pg", Transport: Stdio, Command: "npx", Args: []string{"pg-mcp"}, Env: map[string]string{"DATABASE_URL": "${secret:PG_URL}"}},
		{Name: "github", Transport: HTTP, URL: "https://api.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer ${secret:GH}"}},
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

// TestLibraryAndSession: servers are per user; a rename and a delete follow into the roles; the
// session gets secrets filled in, leaves out a server whose secret is missing, and gives
// read-only sessions only reading servers.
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
	pg, err := Create(ctx, pool, "u1", Draft{Name: "pg", Transport: Stdio, Command: "npx", Args: []string{"pg-mcp"}, Env: map[string]string{"DATABASE_URL": "${secret:PG_URL}"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Create(ctx, pool, "u1", Draft{Name: "pg", Transport: Stdio, Command: "x"}); !IsProblem(err) {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, err := Create(ctx, pool, "u1", Draft{Name: "github", Transport: HTTP, URL: "https://api.example.com/mcp", ReadOnly: true,
		Headers: map[string]string{"Authorization": "Bearer ${secret:GH_TOKEN}"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(ctx, pool, "u1", Draft{Name: "wiki", Transport: HTTP, URL: "https://wiki.example.com/mcp", ReadOnly: true,
		Headers: map[string]string{"X-Key": "${secret:WIKI_KEY}"}}); err != nil {
		t.Fatal(err)
	}
	if got := pg.SecretRefs(); len(got) != 1 || got[0] != "PG_URL" {
		t.Fatalf("refs %v", got)
	}
	if other, _ := List(ctx, pool, "u2"); len(other) != 0 {
		t.Fatalf("u2 sees %+v", other)
	}
	for name, val := range map[string]string{"PG_URL": "postgres://dev:pw@db/app", "GH_TOKEN": "ghp_x"} {
		if _, err := secrets.Put(ctx, pool, vault, "u1", name, val); err != nil {
			t.Fatal(err)
		}
	}
	got, skipped, err := ForSession(ctx, pool, vault, "u1", []string{"pg", "github", "wiki", "gone"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["pg"].Env["DATABASE_URL"] != "postgres://dev:pw@db/app" || got["github"].Headers["Authorization"] != "Bearer ghp_x" {
		t.Fatalf("session servers %+v", got)
	}
	if len(skipped) != 1 || skipped[0].Name != "wiki" || skipped[0].Reason != "缺少密钥 WIKI_KEY" {
		t.Fatalf("skipped %+v", skipped)
	}
	ro, skipped, _ := ForSession(ctx, pool, vault, "u1", []string{"pg", "github"}, true)
	if len(ro) != 1 || ro["github"].ReadOnly == nil || !*ro["github"].ReadOnly || len(skipped) != 1 || skipped[0].Name != "pg" {
		t.Fatalf("read-only session %+v %+v", ro, skipped)
	}
	if other, _, _ := ForSession(ctx, pool, vault, "u2", []string{"pg"}, false); len(other) != 0 {
		t.Fatalf("u2 got %+v", other)
	}
	renamed := Draft{Name: "postgres", Transport: Stdio, Command: "npx", Env: map[string]string{"DATABASE_URL": "${secret:PG_URL}"}}
	if err := testRename(ctx, pool, pg.ID, renamed); err != nil {
		t.Fatal(err)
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

func testRename(ctx context.Context, pool store.DB, id string, d Draft) error {
	_, err := Update(ctx, pool, "u1", id, d)
	return err
}

func rolePicks(t *testing.T, ctx context.Context, pool store.DB) string {
	t.Helper()
	var picks string
	if err := store.QueryRow(ctx, pool, `SELECT mcp_servers::text FROM at_roles WHERE id = 'r1'`).Scan(&picks); err != nil {
		t.Fatal(err)
	}
	return picks
}
