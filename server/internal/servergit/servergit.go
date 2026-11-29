// Package servergit installs short-lived GitHub App tokens on remote servers for member sessions
// (server_git_access), so git on a server the member reaches through the SSH gateway can fetch
// (and, when asked, push to) the project's repositories. The gateway writes the token with its own
// login; the member never sees it. A token lives at most an hour: the cleanup job revokes it on
// GitHub and deletes its file when it expires or the session ends.
package servergit

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/auth"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/github"
	"github.com/touwaeriol/agent-teams/server/internal/sshgw"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

//go:embed install.sh
var installScript string

// tool names the platform commands in the SSH audit.
const tool = "server_git_access"

// Lifetimes: GitHub installation tokens live one hour; members may ask for less.
const (
	MinTTL     = 5 * time.Minute
	MaxTTL     = time.Hour
	revokeOpen = 65 * time.Minute // after this a token is dead on GitHub anyway: stop retrying its revocation
	sweepBatch = 50
)

var (
	// ErrUnavailable: the console cannot seal tokens (no secret key) or has no SSH gateway.
	ErrUnavailable = errors.New("the platform has no secret key configured, so it cannot install tokens on servers")
	// ErrServerNotGranted: the session may not use that server.
	ErrServerNotGranted = errors.New("you may not use this server (it is not in the project, or not granted to your role)")
	// ErrRepoRequired: the project has several repositories and none was named.
	ErrRepoRequired = errors.New("the project has several repositories; name one with repo (owner/name)")
	slugRE          = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	pathRE          = regexp.MustCompile(`^/[A-Za-z0-9/._-]+$`)
)

// Runner runs the platform's own commands on servers (sshgw.Gateway).
type Runner interface {
	RunForSession(ctx context.Context, sessionID, name string, cmd sshgw.Command) (string, error)
	RunOnServer(ctx context.Context, userID, serverID string, cmd sshgw.Command) (string, error)
}

// Tokens mints and revokes the tokens (delivery.Engine).
type Tokens interface {
	ServerToken(ctx context.Context, projectID, slug string, write bool) (string, github.Token, error)
	ProjectRepos(ctx context.Context, projectID string) ([]string, error)
	RevokeServerToken(ctx context.Context, token string) error
}

// Service installs and cleans up server tokens.
type Service struct {
	Store  *store.Store
	Run    Runner
	Tokens Tokens
	Box    *auth.SecretBox
	Log    *slog.Logger
	Now    func() time.Time
}

// Request is one server_git_access call.
type Request struct {
	SessionID    string
	Server, Repo string // Repo "" = the project's only repository
	Write        bool
	TTL          time.Duration
}

// Grant is what was installed.
type Grant struct {
	Server, Repo, CloneURL string
	Write                  bool
	ExpiresAt              time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Grant mints a token for the repository and writes it to the server for git.
func (s *Service) Grant(ctx context.Context, r Request) (Grant, error) {
	if s.Box == nil || !s.Box.Ready() || s.Run == nil {
		return Grant{}, ErrUnavailable
	}
	x, srv, err := s.Store.SessionServerGrant(ctx, r.SessionID, r.Server)
	if err != nil {
		return Grant{}, ErrServerNotGranted
	}
	slug, err := s.repo(ctx, x.ProjectID, r.Repo)
	if err != nil {
		return Grant{}, err
	}
	slug, tok, err := s.Tokens.ServerToken(ctx, x.ProjectID, slug, r.Write)
	if err != nil {
		return Grant{}, err
	}
	if !slugRE.MatchString(slug) {
		s.revoke(ctx, tok.Value)
		return Grant{}, fmt.Errorf("repository name %q cannot be used for git on a server", slug)
	}
	exp := s.now().Add(clampTTL(r.TTL))
	if !tok.ExpiresAt.IsZero() && tok.ExpiresAt.Before(exp) {
		exp = tok.ExpiresAt
	}
	row, err := s.record(ctx, x, srv.RemoteServer, r.Write, slug, tok.Value, exp)
	if err != nil {
		s.revoke(ctx, tok.Value)
		return Grant{}, err
	}
	cmd := sshgw.Command{Line: installLine(row.ID, exp, slug), Stdin: []byte(tok.Value), Tool: tool}
	out, err := s.Run.RunForSession(ctx, r.SessionID, r.Server, cmd)
	if err == nil && !pathRE.MatchString(out) {
		err = fmt.Errorf("server %s answered with an unexpected path", r.Server)
	}
	if err != nil {
		s.revoke(ctx, tok.Value)
		s.finish(ctx, row.ID, "")
		if errors.Is(err, sshgw.ErrNotGranted) {
			return Grant{}, ErrServerNotGranted
		}
		return Grant{}, err
	}
	if err := s.Store.SetServerGitTokenPath(ctx, row.ID, out); err != nil {
		s.Log.Warn("server git token: record path", "id", row.ID, "err", err)
	}
	return Grant{Server: srv.Name, Repo: slug, Write: r.Write, ExpiresAt: exp.UTC(), CloneURL: "https://github.com/" + slug + ".git"}, nil
}

// repo is the repository asked for, or the project's only one.
func (s *Service) repo(ctx context.Context, projectID, repo string) (string, error) {
	if repo != "" {
		return strings.TrimSuffix(strings.TrimPrefix(repo, "https://github.com/"), ".git"), nil
	}
	repos, err := s.Tokens.ProjectRepos(ctx, projectID)
	if err != nil {
		return "", err
	}
	if len(repos) != 1 {
		return "", fmt.Errorf("%w: %s", ErrRepoRequired, strings.Join(repos, ", "))
	}
	return repos[0], nil
}

func clampTTL(d time.Duration) time.Duration {
	if d <= 0 {
		return MaxTTL
	}
	return min(max(d, MinTTL), MaxTTL)
}

func (s *Service) record(ctx context.Context, x store.SSHSession, srv store.RemoteServer, write bool, slug, token string, exp time.Time) (store.ServerGitToken, error) {
	sealed, err := s.Box.Seal(token)
	if err != nil {
		return store.ServerGitToken{}, err
	}
	row := store.ServerGitToken{ID: core.NewID("sgt"), UserID: srv.UserID, ProjectID: x.ProjectID, SessionID: x.SessionID,
		Employee: x.Employee, ServerID: srv.ID, ServerName: srv.Name, Repo: slug, Write: write, TokenSealed: sealed, ExpiresAt: exp}
	return row, s.Store.InsertServerGitToken(ctx, row)
}

// installLine is the audited command: the install script with its arguments (no secret).
func installLine(id string, exp time.Time, slug string) string {
	return "sh -c '" + installScript + "' agent-teams-git " + id + " " + strconv.FormatInt(exp.Unix(), 10) + " " + slug
}

// Sweep cleans up due tokens: revoke on GitHub, delete the file on the server. A revocation that
// fails is retried while the token can still be alive; a file that cannot be deleted is only
// recorded (the token in it is already revoked, and the helper deletes expired files itself).
func (s *Service) Sweep(ctx context.Context) (string, error) {
	due, err := s.Store.DueServerGitTokens(ctx, s.now(), sweepBatch)
	if err != nil {
		return "", err
	}
	done := 0
	for _, t := range due {
		if s.clean(ctx, t) {
			done++
		}
	}
	if done == 0 {
		return "", nil
	}
	return fmt.Sprintf("清理了 %d 个服务器令牌", done), nil
}

func (s *Service) clean(ctx context.Context, t store.ServerGitToken) bool {
	if tok, err := s.Box.Open(t.TokenSealed); err == nil && tok != "" {
		if err := s.Tokens.RevokeServerToken(ctx, tok); err != nil && s.now().Before(t.CreatedAt.Add(revokeOpen)) {
			s.Log.Warn("server git token: revoke", "id", t.ID, "err", err)
			return false
		}
	}
	cleanErr := ""
	if t.Path != "" && s.Run != nil {
		if _, err := s.Run.RunOnServer(ctx, t.UserID, t.ServerID, sshgw.Command{Line: "rm -f -- " + t.Path, Tool: tool}); err != nil {
			cleanErr = err.Error()
		}
	}
	s.finish(ctx, t.ID, cleanErr)
	return true
}

func (s *Service) revoke(ctx context.Context, token string) {
	if err := s.Tokens.RevokeServerToken(context.WithoutCancel(ctx), token); err != nil {
		s.Log.Warn("server git token: revoke", "err", err)
	}
}

func (s *Service) finish(ctx context.Context, id, cleanErr string) {
	if err := s.Store.FinishServerGitToken(context.WithoutCancel(ctx), id, cleanErr, s.now()); err != nil {
		s.Log.Warn("server git token: finish", "id", id, "err", err)
	}
}
