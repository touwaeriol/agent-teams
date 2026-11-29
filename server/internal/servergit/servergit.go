// Package servergit installs repository credentials on remote servers for member sessions
// (server_git_access), so git on a server the member reaches through the SSH gateway can fetch
// (and, when asked, push to) the project's repositories. The gateway writes the credential with its
// own login; the member never sees it. A GitHub App repository gets a fresh token; a standalone
// repository its own long-lived credential, only after the user confirmed it. Either lives at most
// an hour on the server: the cleanup job deletes the file (and revokes a GitHub token) when it
// expires or the session ends.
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
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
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
	// ErrNeedsConfirm: a standalone repository's own credential needs the user's yes first.
	ErrNeedsConfirm = errors.New("installing a standalone repository's credential needs the user's confirmation")
	pathRE          = regexp.MustCompile(`^/[A-Za-z0-9/._-]+$`)
	unsafeRE        = regexp.MustCompile(`[^A-Za-z0-9._-]`)
	safeArgRE       = regexp.MustCompile(`^[A-Za-z0-9._/:@=-]+$`)
)

// Runner runs the platform's own commands on servers (sshgw.Gateway).
type Runner interface {
	RunForSession(ctx context.Context, sessionID, name string, cmd sshgw.Command) (string, error)
	RunOnServer(ctx context.Context, userID, serverID string, cmd sshgw.Command) (string, error)
}

// Tokens resolves repositories and hands out their credentials (delivery.Engine).
type Tokens interface {
	ServerRepo(ctx context.Context, projectID, slug string) (delivery.ServerRepo, error)
	ServerToken(ctx context.Context, projectID, slug string, write bool) (string, github.Token, error)
	StandaloneSecret(ctx context.Context, projectID, slug string) (delivery.ServerSecret, error)
	ProjectRepos(ctx context.Context, projectID string) ([]string, error)
	RevokeServerToken(ctx context.Context, token string) error
}

// Service installs and cleans up server credentials.
type Service struct {
	Store  *store.Store
	Run    Runner
	Tokens Tokens
	Box    *auth.SecretBox
	Log    *slog.Logger
	Now    func() time.Time
}

// Request is one server_git_access call. Confirmed: the user said yes to installing a
// standalone repository's own (long-lived) credential.
type Request struct {
	SessionID    string
	Server, Repo string // Repo "" = the project's only repository
	Write        bool
	TTL          time.Duration
	Confirmed    bool
}

// Plan is what a request would install: the server, the repository, and whether the user must
// confirm first (a standalone repository's own credential).
type Plan struct {
	Server  string
	Repo    delivery.ServerRepo
	Confirm bool
	session store.SSHSession
	server  store.RemoteServer
}

// Grant is what was installed.
type Grant struct {
	Server, Repo, CloneURL string
	Write, Standalone      bool
	ExpiresAt              time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Plan checks the session may use the server and resolves the repository.
func (s *Service) Plan(ctx context.Context, r Request) (Plan, error) {
	x, srv, err := s.Store.SessionServerGrant(ctx, r.SessionID, r.Server)
	if err != nil {
		return Plan{}, ErrServerNotGranted
	}
	slug, err := s.repo(ctx, x.ProjectID, r.Repo)
	if err != nil {
		return Plan{}, err
	}
	repo, err := s.Tokens.ServerRepo(ctx, x.ProjectID, slug)
	if err != nil {
		return Plan{}, err
	}
	if repo.Public {
		return Plan{}, fmt.Errorf("%s is public: clone %s on the server without any credential", repo.Slug, repo.CloneURL)
	}
	return Plan{Server: srv.Name, Repo: repo, Confirm: repo.Standalone, session: x, server: srv.RemoteServer}, nil
}

// Grant installs the repository's credential on the server for git: a fresh GitHub App token, or
// (only with Confirmed) a standalone repository's own credential.
func (s *Service) Grant(ctx context.Context, r Request) (Grant, error) {
	if s.Box == nil || !s.Box.Ready() || s.Run == nil {
		return Grant{}, ErrUnavailable
	}
	plan, err := s.Plan(ctx, r)
	if err != nil {
		return Grant{}, err
	}
	if plan.Confirm && !r.Confirmed {
		return Grant{}, ErrNeedsConfirm
	}
	x, srv := plan.session, plan.server
	sec, err := s.secret(ctx, x.ProjectID, plan.Repo, r.Write)
	if err != nil {
		return Grant{}, err
	}
	exp := s.now().Add(clampTTL(r.TTL))
	if !sec.expires.IsZero() && sec.expires.Before(exp) {
		exp = sec.expires
	}
	row, err := s.record(ctx, x, srv, r.Write && sec.revocable != "", plan.Repo.Slug, sec.revocable, exp)
	if err != nil {
		s.revoke(ctx, sec.revocable)
		return Grant{}, err
	}
	cmd := sshgw.Command{Line: installLine(sec.mode, row.ID, exp, plan.Repo.Slug, sec.knownHost, sec.urls), Stdin: []byte(sec.content), Tool: tool}
	out, err := s.Run.RunForSession(ctx, r.SessionID, r.Server, cmd)
	if err == nil && !pathRE.MatchString(out) {
		err = fmt.Errorf("server %s answered with an unexpected path", r.Server)
	}
	if err != nil {
		s.revoke(ctx, sec.revocable)
		s.finish(ctx, row.ID, "")
		if errors.Is(err, sshgw.ErrNotGranted) {
			return Grant{}, ErrServerNotGranted
		}
		return Grant{}, err
	}
	if err := s.Store.SetServerGitTokenPath(ctx, row.ID, out); err != nil {
		s.Log.Warn("server git token: record path", "id", row.ID, "err", err)
	}
	return Grant{Server: srv.Name, Repo: plan.Repo.Slug, CloneURL: plan.Repo.CloneURL, Write: row.Write, Standalone: plan.Repo.Standalone,
		ExpiresAt: exp.UTC()}, nil
}

// secret is what goes to the server: the stdin content, the install mode, the URLs git uses, and
// for a GitHub token its expiry and value to revoke.
type secret struct {
	mode, content, knownHost string
	urls                     []string
	revocable                string
	expires                  time.Time
}

func (s *Service) secret(ctx context.Context, projectID string, repo delivery.ServerRepo, write bool) (secret, error) {
	urls := urlVariants(repo.CloneURL)
	if !repo.Standalone {
		_, tok, err := s.Tokens.ServerToken(ctx, projectID, repo.Slug, write)
		if err != nil {
			return secret{}, err
		}
		return secret{mode: "https", content: "x-access-token\n" + tok.Value, urls: urls, revocable: tok.Value, expires: tok.ExpiresAt}, nil
	}
	sec, err := s.Tokens.StandaloneSecret(ctx, projectID, repo.Slug)
	if err != nil {
		return secret{}, err
	}
	if repo.Transport == "ssh" {
		return secret{mode: "ssh", content: sec.PrivateKey, knownHost: sec.KnownHost, urls: urls}, nil
	}
	return secret{mode: "https", content: sec.Username + "\n" + sec.Password, urls: urls}, nil
}

// urlVariants is the URL with and without ".git" (git matches credential and includeIf URLs exactly).
func urlVariants(u string) []string {
	if strings.HasSuffix(u, ".git") {
		return []string{u, strings.TrimSuffix(u, ".git")}
	}
	return []string{u, u + ".git"}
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

// record writes the row before anything reaches the server; a GitHub token is kept sealed to revoke it.
func (s *Service) record(ctx context.Context, x store.SSHSession, srv store.RemoteServer, write bool, slug, revocable string, exp time.Time) (store.ServerGitToken, error) {
	sealed := ""
	if revocable != "" {
		var err error
		if sealed, err = s.Box.Seal(revocable); err != nil {
			return store.ServerGitToken{}, err
		}
	}
	row := store.ServerGitToken{ID: core.NewID("sgt"), UserID: srv.UserID, ProjectID: x.ProjectID, SessionID: x.SessionID,
		Employee: x.Employee, ServerID: srv.ID, ServerName: srv.Name, Repo: slug, Write: write, TokenSealed: sealed, ExpiresAt: exp}
	return row, s.Store.InsertServerGitToken(ctx, row)
}

// installLine is the audited command: the install script with its arguments (no secret).
func installLine(mode, id string, exp time.Time, slug, knownHost string, urls []string) string {
	args := []string{"sh", "-c", installScript, "agent-teams-git", mode, id, strconv.FormatInt(exp.Unix(), 10), dirName(slug), knownHost}
	quoted := make([]string, 0, len(args)+len(urls))
	for _, a := range append(args, urls...) {
		quoted = append(quoted, shellQuote(a))
	}
	return strings.Join(quoted, " ")
}

// dirName is the repository's directory on the server: its slug with "/" as "__" and anything
// else outside [A-Za-z0-9._-] as "_".
func dirName(slug string) string {
	return unsafeRE.ReplaceAllString(strings.ReplaceAll(slug, "/", "__"), "_")
}

func shellQuote(s string) string {
	if s != "" && safeArgRE.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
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
