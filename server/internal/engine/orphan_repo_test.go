package engine_test

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

// TestOrphanRepoKeepsGitCredentials: a session opened while the project's repository has lost
// its connection (the user is authorizing GitHub again) still gets the credential channel, so
// the repository works in that session once it is re-attached, without a restart.
func TestOrphanRepoKeepsGitCredentials(t *testing.T) {
	_, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	b := w.signUp("dev@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "web", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	b.must(204, "DELETE", "/api/git/connections/"+conn.ID, nil, nil)
	n := w.connect(node.Token, nodetest.Options{})

	var thread core.ThreadView
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Login", "brief": "登录页"}, &thread)
	_, open := expectOpen(t, w, n, "lead-1")
	if open.GitCredentials == nil || !*open.GitCredentials {
		t.Fatalf("lead opened without the credential channel: %+v", open.GitCredentials)
	}
}
