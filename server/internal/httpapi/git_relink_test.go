package httpapi

import (
	"context"
	"net/url"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/ghops"
)

// projectConn is the connection of the project's only repository ("" when it has none).
func projectConn(c *client, id string) string {
	var p ProjectView
	c.must(200, "GET", "/api/projects/"+id, nil, &p)
	if len(p.Repos) != 1 || p.Repos[0].GitConnectionID == nil {
		return ""
	}
	return *p.Repos[0].GitConnectionID
}

// TestRelinkAfterReconnect: removing a connection leaves its projects' repositories without one;
// connecting again (a new connection row) re-attaches them, only for the same user.
func TestRelinkAfterReconnect(t *testing.T) {
	h := newHarness(t)
	c, me := h.signUp("a@example.com")
	other, _ := h.signUp("b@example.com")
	var conn, otherConn GitConnectionView
	c.must(201, "POST", "/api/git/connections", map[string]string{"token": "ghp_good"}, &conn)
	other.must(201, "POST", "/api/git/connections", map[string]string{"token": "ghp_good"}, &otherConn)
	var p, op ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": "R", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &p)
	other.must(201, "POST", "/api/projects", map[string]any{"name": "R", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": otherConn.ID}}}, &op)
	other.must(204, "DELETE", "/api/git/connections/"+otherConn.ID, nil, nil)

	c.must(204, "DELETE", "/api/git/connections/"+conn.ID, nil, nil)
	if got := projectConn(c, p.ID); got != "" {
		t.Fatalf("repository kept removed connection %q", got)
	}
	orphans, err := h.db.OrphanRepos(context.Background(), me.ID)
	if err != nil || len(orphans) != 1 || orphans[0] != "o/r" {
		t.Fatalf("orphans %v %v", orphans, err)
	}
	var again GitConnectionView
	c.must(201, "POST", "/api/git/connections", map[string]string{"token": "ghp_good", "name": "again"}, &again)
	if got := projectConn(c, p.ID); got != again.ID {
		t.Fatalf("repository connection %q, want the new %q", got, again.ID)
	}
	if got := projectConn(other, op.ID); got != "" {
		t.Fatalf("other user's repository attached to %q", got)
	}
}

// TestRelinkAfterAppReinstall: uninstalling the App on GitHub drops its connection (webhook);
// installing it again re-attaches the project's repository to the new connection.
func TestRelinkAfterAppReinstall(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.signUp("a@example.com")
	user, _ := h.signUp("b@example.com")
	var form struct {
		Action string `json:"action"`
	}
	admin.must(200, "POST", "/api/admin/github-app/manifest", map[string]string{}, &form)
	anon := h.client()
	anon.do("GET", "/api/git/github-app/created?code=good-code&state="+url.QueryEscape(mustURL(form.Action).Query().Get("state")), nil)
	install := func() string {
		r := user.do("GET", "/api/git/github-app/installed?installation_id=42&code=oauth-code&setup_action=install", nil)
		if loc := r.Header.Get("Location"); mustURL(loc).Query().Get("connected") == "" {
			t.Fatalf("install = %s", loc)
		}
		var conns []GitConnectionView
		user.must(200, "GET", "/api/git/connections", nil, &conns)
		if len(conns) != 1 {
			t.Fatalf("connections %+v", conns)
		}
		return conns[0].ID
	}
	first := install()
	var p ProjectView
	user.must(201, "POST", "/api/projects", map[string]any{"name": "A", "repos": []map[string]any{{"repo": "octo-org/app", "git_connection_id": first}}}, &p)

	body := `{"action":"deleted","installation":{"id":42,"account":{"login":"octo-org","type":"Organization"}}}`
	if r := postWebhook(t, h, "installation", body, "whsecret"); r.StatusCode != 202 {
		t.Fatalf("webhook = %d", r.StatusCode)
	}
	var conns []GitConnectionView
	user.must(200, "GET", "/api/git/connections", nil, &conns)
	if len(conns) != 0 || projectConn(user, p.ID) != "" {
		t.Fatalf("uninstalled connection kept: %+v", conns)
	}
	second := install()
	if second == first || projectConn(user, p.ID) != second {
		t.Fatalf("repository connection %q, want %q", projectConn(user, p.ID), second)
	}
}

// TestRelinkAll: the git-relink job re-attaches repositories whose new connection was added
// without the console relinking them (nothing asked for a credential yet).
func TestRelinkAll(t *testing.T) {
	h := newHarness(t)
	c, me := h.signUp("a@example.com")
	var conn GitConnectionView
	c.must(201, "POST", "/api/git/connections", map[string]string{"token": "ghp_good"}, &conn)
	var p ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": "R", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &p)
	c.must(204, "DELETE", "/api/git/connections/"+conn.ID, nil, nil)
	sealed, err := h.server.box.Seal("ghp_good")
	if err != nil {
		t.Fatal(err)
	}
	again, err := h.db.CreateConnection(context.Background(), me.ID, "again", "octo", sealed, nil)
	if err != nil {
		t.Fatal(err)
	}
	gh := &ghops.GitHub{Client: h.server.gh, Tokens: h.server.tokens, Box: h.server.box, Store: h.db}
	if sum, err := gh.RelinkAll(context.Background()); err != nil || sum != "re-attached 1" {
		t.Fatalf("RelinkAll = %q %v", sum, err)
	}
	if got := projectConn(c, p.ID); got != again.ID {
		t.Fatalf("repository connection %q, want %q", got, again.ID)
	}
	if sum, _ := gh.RelinkAll(context.Background()); sum != "" {
		t.Fatalf("second run %q", sum)
	}
}
