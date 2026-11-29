package toolsvc

import (
	"context"
	"fmt"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/servergit"
)

// ServerGit installs repository tokens on remote servers (server_git_access; servergit.Service).
type ServerGit interface {
	Grant(ctx context.Context, r servergit.Request) (servergit.Grant, error)
}

// serverGitAccess: the gateway logs in to the server and installs the token after the call is
// recorded (network work, so it runs in Later).
func (s *Service) serverGitAccess(_ context.Context, _ *core.Tx, c *call) (Result, error) {
	var in protocol.ServerGitAccessInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if s.ServerGit == nil {
		return failText("installing repository tokens on servers is not available on this platform"), nil
	}
	req := servergit.Request{SessionID: c.sc.Session.ID, Server: in.Server, Repo: deref(in.Repo), Write: in.Write != nil && *in.Write}
	if in.Minutes != nil {
		req.TTL = time.Duration(*in.Minutes) * time.Minute
	}
	return Result{Later: func(ctx context.Context) Result {
		g, err := s.ServerGit.Grant(ctx, req)
		if err != nil {
			return failure(err)
		}
		mode := "read-only"
		if g.Write {
			mode = "read and push"
		}
		out := protocol.ServerGitAccessResult{Server: g.Server, Repo: g.Repo, Write: g.Write, ExpiresAt: g.ExpiresAt, CloneURL: g.CloneURL}
		return okJSON(fmt.Sprintf("git on %s now has %s access to %s until %s UTC; use %s there (no credential needed).",
			g.Server, mode, g.Repo, g.ExpiresAt.Format("15:04"), g.CloneURL), out)
	}}, nil
}
