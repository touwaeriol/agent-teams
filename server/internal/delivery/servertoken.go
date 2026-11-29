package delivery

import (
	"context"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/github"
)

// ServerToken mints a fresh token for one GitHub App repository of the project, to be installed on
// a remote server (server_git_access): read-only, or contents write (plus workflows when the
// project allows workflow edits). It returns the repository's owner/name.
func (e *Engine) ServerToken(ctx context.Context, projectID, slug string, write bool) (string, github.Token, error) {
	repo, err := e.repoIn(ctx, projectID, slug)
	if err != nil {
		return "", github.Token{}, err
	}
	scope := ghops.ScopeRead
	if write {
		scope = ghops.ScopePush
		if d, err := core.DeliveryOf(ctx, e.core.Pool, projectID); err == nil && d.AllowWorkflowEdits {
			scope = ghops.ScopePushFlows
		}
	}
	tok, err := e.gh.FreshToken(ctx, repo, scope)
	return repo.Slug, tok, err
}

// ProjectRepos lists the owner/name of the project's repositories.
func (e *Engine) ProjectRepos(ctx context.Context, projectID string) ([]string, error) {
	_, repos, err := e.reposOf(ctx, projectID)
	out := make([]string, 0, len(repos))
	for _, r := range repos {
		out = append(out, r.Slug)
	}
	return out, err
}

// RevokeServerToken revokes a token ServerToken minted.
func (e *Engine) RevokeServerToken(ctx context.Context, token string) error {
	return e.gh.RevokeToken(ctx, token)
}
