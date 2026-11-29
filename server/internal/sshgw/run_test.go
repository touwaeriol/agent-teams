package sshgw

import (
	"errors"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestRunForSession: the platform's own command runs under the session's grant with stdin, is audited
// as an exec by the platform (without stdin), and a non-zero exit comes back as an error with stderr.
func TestRunForSession(t *testing.T) {
	f := newFixture(t)
	sid := f.session("dev-1", "member", "dev", `{}`)
	out, err := f.g.RunForSession(f.ctx, sid, "prod", Command{Line: "cat", Stdin: []byte("secret-token"), Tool: "server_git_access"})
	if err != nil || out != "secret-token" {
		t.Fatalf("out %q err %v", out, err)
	}
	var kind, cmd, detail string
	var exit int
	err = store.QueryRow(f.ctx, f.s.Pool, `SELECT kind, command, exit_code, detail::text FROM at_ssh_audit
		WHERE session_id = $1 AND kind = 'exec'`, sid).Scan(&kind, &cmd, &exit, &detail)
	if err != nil || cmd != "cat" || exit != 0 || !strings.Contains(detail, `"by": "platform"`) || strings.Contains(detail, "secret-token") {
		t.Fatalf("audit %s %q %d %s %v", kind, cmd, exit, detail, err)
	}
	if _, err := f.g.RunForSession(f.ctx, sid, "prod", Command{Line: "exit 3"}); err == nil || !strings.Contains(err.Error(), "failing with 3") {
		t.Fatalf("exit 3: %v", err)
	}
	ops := f.session("ops-1", "member", "ops", `{}`)
	if _, err := f.g.RunForSession(f.ctx, ops, "prod", Command{Line: "cat"}); !errors.Is(err, ErrNotGranted) {
		t.Fatalf("ungranted role: %v", err)
	}
	var denied int
	if err := store.QueryRow(f.ctx, f.s.Pool, `SELECT count(*) FROM at_ssh_audit WHERE session_id = $1 AND kind = $2`, ops, store.SSHAuditDenied).Scan(&denied); err != nil || denied != 1 {
		t.Fatalf("denied audit %d %v", denied, err)
	}
}

// TestRunOnServer: cleanup runs on a user's server without a session.
func TestRunOnServer(t *testing.T) {
	f := newFixture(t)
	out, err := f.g.RunOnServer(f.ctx, f.user, f.server.ID, Command{Line: "rm -f -- /tmp/x", Tool: "server_git_access"})
	if err != nil || out != "ran: rm -f -- /tmp/x\n" {
		t.Fatalf("out %q err %v", out, err)
	}
	if _, err := f.g.RunOnServer(f.ctx, "someone-else", f.server.ID, Command{Line: "true"}); err == nil {
		t.Fatal("another user's server ran")
	}
}
