package sshgw

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// runTimeout bounds one platform command (dial, login and the command itself).
const runTimeout = time.Minute

// maxRunOutput is the most stdout or stderr kept from a platform command.
const maxRunOutput = 64 << 10

// ErrNotGranted: the session may not use the server (as its own `ssh` would be refused).
var ErrNotGranted = errors.New("not granted")

// Command is one command the platform itself runs on a server (server_git_access): its own login,
// one exec channel, audited as an exec with detail.by = "platform". Line is audited and never
// carries a secret; Stdin may.
type Command struct {
	Line  string
	Stdin []byte
	Tool  string // shown in the audit detail
}

// RunForSession runs cmd on the server named name under the session's grant, checked as the
// session's own connection would be. It returns stdout.
func (g *Gateway) RunForSession(ctx context.Context, sessionID, name string, cmd Command) (string, error) {
	x, srv, err := g.store.SessionServerGrant(ctx, sessionID, name)
	if errors.Is(err, store.ErrNotGranted) || errors.Is(err, store.ErrNotFound) {
		g.audit(ctx, auditBase(x, x.NodeID, nil, "", name, ""), store.SSHAuditDenied, "not_granted", map[string]any{"by": "platform", "tool": cmd.Tool})
		return "", ErrNotGranted
	}
	if err != nil {
		return "", err
	}
	return g.run(ctx, srv, auditBase(x, x.NodeID, nil, srv.ID, srv.Name, ""), cmd)
}

// RunOnServer runs cmd on one of the user's servers outside any session (cleanup after a session).
func (g *Gateway) RunOnServer(ctx context.Context, userID, serverID string, cmd Command) (string, error) {
	srv, err := g.store.RemoteServerSecret(ctx, userID, serverID)
	if err != nil {
		return "", err
	}
	return g.run(ctx, srv, store.SSHAudit{UserID: userID, ServerID: srv.ID, ServerName: srv.Name}, cmd)
}

func (g *Gateway) run(ctx context.Context, srv store.RemoteServerSecret, a store.SSHAudit, cmd Command) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	a.ConnID = core.NewID("sshc")
	detail := map[string]any{"by": "platform", "tool": cmd.Tool}
	client, secrets, fail := g.dial(ctx, srv)
	if fail != nil {
		for k, v := range fail.detail {
			detail[k] = v
		}
		g.audit(ctx, a, fail.kind, fail.reason, detail)
		return "", errors.New(fail.msg)
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stop()
	started := g.now()
	stdout, stderr, code, err := exec(client, cmd)
	dur := g.now().Sub(started).Milliseconds()
	a.Command, a.ExitCode, a.DurationMS, a.BytesIn, a.BytesOut = cmd.Line, &code, &dur, int64(len(cmd.Stdin)), int64(len(stdout)+len(stderr))
	g.audit(ctx, a, store.SSHAuditExec, "", detail)
	if err != nil {
		msg := Redact(strings.TrimSpace(stderr), secrets...)
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New("the command failed on " + srv.Name + ": " + msg)
	}
	return stdout, nil
}

// exec runs cmd on one session channel: stdout, stderr (each cut to maxRunOutput) and the exit
// status (-1 when the command did not report one).
func exec(client *ssh.Client, cmd Command) (string, string, int, error) {
	s, err := client.NewSession()
	if err != nil {
		return "", "", -1, err
	}
	defer s.Close()
	var out, errOut capped
	s.Stdin, s.Stdout, s.Stderr = bytes.NewReader(cmd.Stdin), &out, &errOut
	err = s.Run(cmd.Line)
	code := 0
	var exit *ssh.ExitError
	switch {
	case errors.As(err, &exit):
		code = exit.ExitStatus()
	case err != nil:
		code = -1
	}
	return out.String(), errOut.String(), code, err
}

// capped keeps the first maxRunOutput bytes written to it.
type capped struct{ bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := maxRunOutput - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
