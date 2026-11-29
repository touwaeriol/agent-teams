package ghops

import (
	"context"
	"errors"

	"github.com/touwaeriol/agent-teams/server/internal/github"
)

// ErrNotApp: only a repository reached through the GitHub App gets a token that may be written to a
// server (it expires within the hour and can be revoked); a PAT or a standalone repository's
// credential is long-lived and never leaves the platform's nodes.
var ErrNotApp = errors.New("only repositories connected through the GitHub App can get a token on a server (a personal access token or a standalone repository's credential is long-lived and never leaves the nodes)")

// FreshToken mints an uncached installation token for r with scope (server_git_access): the
// caller owns it and revokes it with RevokeToken.
func (g *GitHub) FreshToken(ctx context.Context, r Repo, scope Scope) (github.Token, error) {
	if r.git != nil || !r.IsApp() || r.conn.InstallationID == nil {
		return github.Token{}, ErrNotApp
	}
	return g.Tokens.Fresh(ctx, *r.conn.InstallationID, request(r, scope))
}

// RevokeToken revokes an installation token FreshToken minted.
func (g *GitHub) RevokeToken(ctx context.Context, token string) error {
	return g.Client.RevokeInstallationToken(ctx, token)
}
