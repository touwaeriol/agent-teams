package delivery

import (
	"context"
	"encoding/pem"
	"errors"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/github"
)

// ServerRepo is a project repository as server_git_access installs it on a remote server.
type ServerRepo struct {
	Slug       string // owner/name, or host/path for a standalone repository
	CloneURL   string
	Standalone bool
	Transport  string // https | ssh
	Public     bool   // a standalone repository without a credential: git needs nothing
}

// ServerRepo resolves one repository of the project.
func (e *Engine) ServerRepo(ctx context.Context, projectID, slug string) (ServerRepo, error) {
	repo, err := e.repoIn(ctx, projectID, slug)
	if err != nil {
		return ServerRepo{}, err
	}
	g := repo.GitRepo()
	if g == nil {
		return ServerRepo{Slug: repo.Slug, CloneURL: "https://github.com/" + repo.Slug + ".git", Transport: "https"}, nil
	}
	return ServerRepo{Slug: repo.Slug, CloneURL: g.URL, Standalone: true, Transport: g.Transport, Public: g.CredentialID == nil}, nil
}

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

// ServerSecret is a standalone repository's own credential for a remote server: the username and
// token or password (HTTPS), or the private key in OpenSSH format with the pinned host key line (SSH).
type ServerSecret struct {
	Username, Password    string
	PrivateKey, KnownHost string
}

// StandaloneSecret opens a standalone repository's credential for server_git_access (after the
// user confirmed it): it is long-lived, so it is only ever installed with the user's yes.
func (e *Engine) StandaloneSecret(ctx context.Context, projectID, slug string) (ServerSecret, error) {
	p, repos, err := e.reposOf(ctx, projectID)
	if err != nil {
		return ServerSecret{}, err
	}
	repo, ok := ghops.Find(repos, slug)
	g := repo.GitRepo()
	switch {
	case !ok || g == nil:
		return ServerSecret{}, errors.New("not a standalone repository of this project")
	case g.CredentialID == nil:
		return ServerSecret{}, errors.New("the repository is public: git needs no credential")
	case g.Transport == "ssh" && g.HostKey == "":
		return ServerSecret{}, errors.New("the repository's SSH host key is not pinned yet: ask the user to test its connection in the settings")
	case e.gh.Relay == nil || e.gh.Relay.Store == nil || g.UserID != p.UserID:
		return ServerSecret{}, errors.New("the repository's credential is unavailable")
	}
	rem, err := e.gh.Relay.Open(ctx, *g)
	if err != nil {
		return ServerSecret{}, err
	}
	if g.Transport != "ssh" {
		return ServerSecret{Username: rem.Username, Password: rem.Cred.Password}, nil
	}
	key, err := openSSHKey(rem.Cred)
	if err != nil {
		return ServerSecret{}, err
	}
	return ServerSecret{Username: rem.Username, PrivateKey: key, KnownHost: knownHostsLine(g.Host, g.HostKey)}, nil
}

// openSSHKey is the private key in OpenSSH format without its passphrase (what ssh -i reads on
// any OpenSSH, unlike PKCS#8 Ed25519).
func openSSHKey(c credvault.Credential) (string, error) {
	raw, err := rawKey(c)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(raw, "agent-teams")
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(block)), nil
}

// knownHostsLine pins host (host[:port]) to hostKey.
func knownHostsLine(host, hostKey string) string {
	pattern := host
	if h, port, ok := strings.Cut(host, ":"); ok {
		pattern = "[" + h + "]:" + port
	}
	return pattern + " " + strings.TrimSpace(hostKey)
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
