package servergit

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/auth"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
	"github.com/touwaeriol/agent-teams/server/internal/github"
	"github.com/touwaeriol/agent-teams/server/internal/sshgw"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// localRunner runs the platform's commands in a local shell with HOME = a temp dir, standing in for
// the server (the gateway's own part is tested in sshgw).
type localRunner struct {
	t    *testing.T
	home string
	fail bool
	ran  []string
}

// env is the "server"'s environment: HOME = the temp dir, and none of the caller's git settings
// (an agent session injects credential helpers through GIT_CONFIG_*, which beat any config file).
func (r *localRunner) env(extra ...string) []string {
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") })
	return append(append(env, "HOME="+r.home, "GIT_CONFIG_NOSYSTEM=1"), extra...)
}

func (r *localRunner) sh(line string, stdin []byte) (string, error) {
	r.ran = append(r.ran, line)
	// /dev/shm is shared by every test run of this user: give each "server" its own.
	shm := r.home + "/shm"
	if err := os.MkdirAll(shm, 0o700); err != nil {
		return "", err
	}
	cmd := exec.Command("sh", "-c", strings.ReplaceAll(line, "/dev/shm", shm))
	cmd.Env = r.env()
	cmd.Stdin = bytes.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New(stderr.String())
	}
	return string(out), nil
}

func (r *localRunner) RunForSession(_ context.Context, _, _ string, c sshgw.Command) (string, error) {
	if r.fail {
		return "", errors.New("connection refused")
	}
	return r.sh(c.Line, c.Stdin)
}

func (r *localRunner) RunOnServer(_ context.Context, _, _ string, c sshgw.Command) (string, error) {
	return r.sh(c.Line, c.Stdin)
}

type fakeTokens struct {
	mu         sync.Mutex
	repos      []string
	standalone map[string]delivery.ServerRepo // by slug; others are GitHub App repositories
	secret     delivery.ServerSecret
	minted     []string
	revoked    []string
	write      bool
}

func (f *fakeTokens) ServerRepo(_ context.Context, _, slug string) (delivery.ServerRepo, error) {
	if r, ok := f.standalone[slug]; ok {
		return r, nil
	}
	return delivery.ServerRepo{Slug: slug, CloneURL: "https://github.com/" + slug + ".git", Transport: "https"}, nil
}

func (f *fakeTokens) StandaloneSecret(context.Context, string, string) (delivery.ServerSecret, error) {
	return f.secret, nil
}

func (f *fakeTokens) ServerToken(_ context.Context, _, slug string, write bool) (string, github.Token, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	tok := "ghs_" + store.NewID("t")
	f.minted, f.write = append(f.minted, tok), write
	return slug, github.Token{Value: tok, ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func (f *fakeTokens) ProjectRepos(context.Context, string) ([]string, error) { return f.repos, nil }

func (f *fakeTokens) RevokeServerToken(_ context.Context, tok string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = append(f.revoked, tok)
	return nil
}

type fixture struct {
	t       *testing.T
	ctx     context.Context
	s       *store.Store
	svc     *Service
	run     *localRunner
	tokens  *fakeTokens
	session string
	ops     string
	now     time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	s, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	u, err := s.CreateUser(ctx, "sg@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	prj, err := s.CreateProject(ctx, u.ID, store.NewProject{Name: "p", WorkMode: "worktree"})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := s.CreateRemoteServer(ctx, store.RemoteServer{ID: store.NewID("srv"), UserID: u.ID, Name: "web", Host: "127.0.0.1",
		Port: 22, Username: "deploy", AuthKind: "password"}, store.ServerCredential{Sealed: credvault.Sealed{Ciphertext: []byte{1}, Nonce: []byte{1}, WrappedDEK: []byte{1}, DEKNonce: []byte{1}, KEKID: "k"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddProjectServer(ctx, u.ID, prj.ID, srv.ID); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, ctx: ctx, s: s, run: &localRunner{t: t, home: t.TempDir()}, tokens: &fakeTokens{repos: []string{"acme/app"}}, now: time.Now()}
	f.exec(`INSERT INTO at_roles (id, user_id, project_id, tier, role, read_only, gate) VALUES
		('ro_sg1', $1, NULL, 'member', 'dev', false, ''), ('ro_sg2', $1, NULL, 'member', 'ops', false, '')`, u.ID)
	if _, err := s.SetProjectServerGrants(ctx, u.ID, prj.ID, srv.ID, []string{"dev"}); err != nil {
		t.Fatal(err)
	}
	f.session = f.addSession(prj.ID, "dev-1", "dev")
	f.ops = f.addSession(prj.ID, "ops-1", "ops")
	f.svc = &Service{Store: s, Run: f.run, Tokens: f.tokens, Box: auth.NewSecretBox("servergit-test"),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return f.now }}
	return f
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := store.Exec(f.ctx, f.s.Pool, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) addSession(project, name, role string) string {
	emp, sess := store.NewID("em"), store.NewID("s")
	f.exec(`INSERT INTO at_employees (id, project_id, name, tier, role, runtime, spec) VALUES ($1, $2, $3, 'member', $4, 'claude', '{}'::jsonb)`,
		emp, project, name, role)
	f.exec(`INSERT INTO at_agent_sessions (id, employee_id, runtime, cwd, state, open_gen) VALUES ($1, $2, 'claude', '/w', 'active', 1)`, sess, emp)
	return sess
}

// fill asks git on the "server" for the credential of url.
func (f *fixture) fill(url string) string {
	f.t.Helper()
	cmd := exec.Command("git", "credential", "fill")
	cmd.Env = f.run.env("GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/false", "SSH_ASKPASS=/bin/false")
	cmd.Stdin = strings.NewReader("url=" + url + "\n\n")
	out, _ := cmd.Output()
	for _, line := range strings.Split(string(out), "\n") {
		if p, ok := strings.CutPrefix(line, "password="); ok {
			return p
		}
	}
	return ""
}

func (f *fixture) row(id string) store.ServerGitToken {
	f.t.Helper()
	var row store.ServerGitToken
	if err := f.s.Pool.Gorm(f.ctx).Where("id = ?", id).Take(&row).Error; err != nil {
		f.t.Fatal(err)
	}
	return row
}

func (f *fixture) onlyRow() store.ServerGitToken {
	f.t.Helper()
	var rows []store.ServerGitToken
	if err := f.s.Pool.Gorm(f.ctx).Find(&rows).Error; err != nil || len(rows) != 1 {
		f.t.Fatalf("rows %d %v", len(rows), err)
	}
	return rows[0]
}

// TestGrantInstallsTokenForThatRepository: git on the server gets the token for the project's only
// repository (both URL spellings), nothing for other repositories, and no secret lands in the
// command line or the config files; the row records the token sealed and its file.
func TestGrantInstallsTokenForThatRepository(t *testing.T) {
	f := newFixture(t)
	g, err := f.svc.Grant(f.ctx, Request{SessionID: f.session, Server: "web", TTL: 30 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	tok := f.tokens.minted[0]
	if g.Repo != "acme/app" || g.Write || g.CloneURL != "https://github.com/acme/app.git" || !g.ExpiresAt.Equal(f.now.Add(30*time.Minute).UTC()) {
		t.Fatalf("grant %+v", g)
	}
	for _, url := range []string{"https://github.com/acme/app.git", "https://github.com/acme/app"} {
		if got := f.fill(url); got != tok {
			t.Fatalf("%s: credential %q", url, got)
		}
	}
	if got := f.fill("https://github.com/acme/other.git"); got == tok {
		t.Fatal("token handed to another repository")
	}
	if strings.Contains(strings.Join(f.run.ran, "\n"), tok) {
		t.Fatal("token on a command line")
	}
	for _, p := range []string{"/.gitconfig", "/.agent-teams/gitconfig", "/.agent-teams/git-credential"} {
		b, err := os.ReadFile(f.run.home + p)
		if err != nil || strings.Contains(string(b), tok) {
			t.Fatalf("%s: %v (token inside: %v)", p, err, strings.Contains(string(b), tok))
		}
	}
	row := f.onlyRow()
	if row.SessionID != f.session || row.ServerName != "web" || row.Repo != "acme/app" || row.TokenSealed == "" || row.TokenSealed == tok ||
		!strings.HasSuffix(row.Path, "/acme__app/"+itoa(f.now.Add(30*time.Minute).Unix())+"-"+row.ID) {
		t.Fatalf("row %+v", row)
	}
}

// TestSweepRevokesAndDeletes: an expired token is revoked and its file deleted; the row forgets
// the token and is not picked up again. A session that ended makes its token due at once.
func TestSweepRevokesAndDeletes(t *testing.T) {
	f := newFixture(t)
	if _, err := f.svc.Grant(f.ctx, Request{SessionID: f.session, Server: "web", Repo: "acme/app", Write: true, TTL: 10 * time.Minute}); err != nil {
		t.Fatal(err)
	}
	row := f.onlyRow()
	if !f.tokens.write || !row.Write {
		t.Fatal("write not passed on")
	}
	if msg, err := f.svc.Sweep(f.ctx); err != nil || msg != "" {
		t.Fatalf("early sweep %q %v", msg, err)
	}
	f.now = f.now.Add(11 * time.Minute)
	if msg, err := f.svc.Sweep(f.ctx); err != nil || msg == "" {
		t.Fatalf("sweep %q %v", msg, err)
	}
	if len(f.tokens.revoked) != 1 || f.tokens.revoked[0] != f.tokens.minted[0] {
		t.Fatalf("revoked %v", f.tokens.revoked)
	}
	if _, err := os.Stat(row.Path); !os.IsNotExist(err) {
		t.Fatalf("token file still there: %v", err)
	}
	if got := f.row(row.ID); got.CleanedAt == nil || got.TokenSealed != "" || got.CleanError != "" {
		t.Fatalf("row %+v", got)
	}
	if msg, _ := f.svc.Sweep(f.ctx); msg != "" || len(f.tokens.revoked) != 1 {
		t.Fatalf("second sweep %q %v", msg, f.tokens.revoked)
	}

	if _, err := f.svc.Grant(f.ctx, Request{SessionID: f.session, Server: "web"}); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE at_agent_sessions SET state = 'closed' WHERE id = $1`, f.session)
	if msg, err := f.svc.Sweep(f.ctx); err != nil || msg == "" || len(f.tokens.revoked) != 2 {
		t.Fatalf("ended session sweep %q %v %v", msg, err, f.tokens.revoked)
	}
}

// TestGrantRefusals: an ungranted server mints nothing; several repositories need repo; a failed
// install revokes the token at once.
func TestGrantRefusals(t *testing.T) {
	f := newFixture(t)
	if _, err := f.svc.Grant(f.ctx, Request{SessionID: f.ops, Server: "web"}); !errors.Is(err, ErrServerNotGranted) {
		t.Fatalf("ops: %v", err)
	}
	if _, err := f.svc.Grant(f.ctx, Request{SessionID: f.session, Server: "db"}); !errors.Is(err, ErrServerNotGranted) {
		t.Fatalf("unknown server: %v", err)
	}
	f.tokens.repos = []string{"acme/app", "acme/web"}
	if _, err := f.svc.Grant(f.ctx, Request{SessionID: f.session, Server: "web"}); !errors.Is(err, ErrRepoRequired) || !strings.Contains(err.Error(), "acme/web") {
		t.Fatalf("several repos: %v", err)
	}
	if len(f.tokens.minted) != 0 {
		t.Fatalf("minted %v", f.tokens.minted)
	}
	f.run.fail = true
	if _, err := f.svc.Grant(f.ctx, Request{SessionID: f.session, Server: "web", Repo: "acme/web"}); err == nil {
		t.Fatal("failed install succeeded")
	}
	if len(f.tokens.revoked) != 1 || f.tokens.revoked[0] != f.tokens.minted[0] || f.onlyRow().CleanedAt == nil {
		t.Fatalf("not revoked: %v", f.tokens.revoked)
	}
}

func TestClampTTL(t *testing.T) {
	for in, want := range map[time.Duration]time.Duration{0: MaxTTL, time.Minute: MinTTL, 2 * time.Hour: MaxTTL, 20 * time.Minute: 20 * time.Minute} {
		if got := clampTTL(in); got != want {
			t.Fatalf("clampTTL(%v) = %v", in, got)
		}
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// git runs git on the "server" (HOME = the runner's) in dir and returns its trimmed output.
func (f *fixture) git(dir string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = f.run.env()
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

// TestStandaloneNeedsConfirmation: a standalone repository's own credential is never installed
// without the user's yes: Plan says so, Grant refuses, nothing is read or written.
func TestStandaloneNeedsConfirmation(t *testing.T) {
	f := newFixture(t)
	f.tokens.repos = []string{"git.example.com/grp/app"}
	f.tokens.standalone = map[string]delivery.ServerRepo{"git.example.com/grp/app": {Slug: "git.example.com/grp/app",
		CloneURL: "https://git.example.com/grp/app.git", Standalone: true, Transport: "https"}}
	plan, err := f.svc.Plan(f.ctx, Request{SessionID: f.session, Server: "web"})
	if err != nil || !plan.Confirm || plan.Server != "web" {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if _, err := f.svc.Grant(f.ctx, Request{SessionID: f.session, Server: "web"}); !errors.Is(err, ErrNeedsConfirm) {
		t.Fatalf("unconfirmed: %v", err)
	}
	if len(f.run.ran) != 0 {
		t.Fatalf("ran %v", f.run.ran)
	}
	f.tokens.standalone["git.example.com/grp/app"] = delivery.ServerRepo{Slug: "git.example.com/grp/app", Standalone: true, Public: true,
		CloneURL: "https://git.example.com/grp/app.git"}
	if _, err := f.svc.Plan(f.ctx, Request{SessionID: f.session, Server: "web"}); err == nil || !strings.Contains(err.Error(), "public") {
		t.Fatalf("public: %v", err)
	}
}

// TestStandaloneHTTPS: once confirmed, git gets the repository's own username and token for its URL
// only; the row keeps nothing to revoke and the sweep deletes the file.
func TestStandaloneHTTPS(t *testing.T) {
	f := newFixture(t)
	f.tokens.repos = []string{"git.example.com:8443/grp/app"}
	f.tokens.standalone = map[string]delivery.ServerRepo{"git.example.com:8443/grp/app": {Slug: "git.example.com:8443/grp/app",
		CloneURL: "https://git.example.com:8443/grp/app.git", Standalone: true, Transport: "https"}}
	f.tokens.secret = delivery.ServerSecret{Username: "deployer", Password: "glpat-secret"}
	g, err := f.svc.Grant(f.ctx, Request{SessionID: f.session, Server: "web", Confirmed: true, TTL: 5 * time.Minute})
	if err != nil || !g.Standalone || g.CloneURL != "https://git.example.com:8443/grp/app.git" || g.Write {
		t.Fatalf("grant %+v %v", g, err)
	}
	for _, url := range []string{"https://git.example.com:8443/grp/app.git", "https://git.example.com:8443/grp/app"} {
		if got := f.fill(url); got != "glpat-secret" {
			t.Fatalf("%s: %q", url, got)
		}
	}
	if got := f.fill("https://git.example.com:8443/grp/other.git"); got != "" {
		t.Fatalf("other repo got %q", got)
	}
	if strings.Contains(strings.Join(f.run.ran, "\n"), "glpat-secret") {
		t.Fatal("secret on a command line")
	}
	row := f.onlyRow()
	if row.TokenSealed != "" || !strings.Contains(row.Path, "/git.example.com_8443__grp__app/") {
		t.Fatalf("row %+v", row)
	}
	f.now = f.now.Add(6 * time.Minute)
	if _, err := f.svc.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(row.Path); !os.IsNotExist(err) || len(f.tokens.revoked) != 0 {
		t.Fatalf("file %v revoked %v", err, f.tokens.revoked)
	}
}

// TestStandaloneSSH: the private key goes to a file only the git-ssh wrapper uses, for checkouts
// whose remote is that repository (includeIf hasconfig), with the pinned host key.
func TestStandaloneSSH(t *testing.T) {
	f := newFixture(t)
	url := "git@git.example.com:grp/app.git"
	f.tokens.repos = []string{"git.example.com/grp/app"}
	f.tokens.standalone = map[string]delivery.ServerRepo{"git.example.com/grp/app": {Slug: "git.example.com/grp/app",
		CloneURL: url, Standalone: true, Transport: "ssh"}}
	key := "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----\n"
	f.tokens.secret = delivery.ServerSecret{PrivateKey: key, KnownHost: "git.example.com ssh-ed25519 AAAAC3Nza"}
	if _, err := f.svc.Grant(f.ctx, Request{SessionID: f.session, Server: "web", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	row := f.onlyRow()
	if b, err := os.ReadFile(row.Path); err != nil || string(b) != key {
		t.Fatalf("key file %q %v", b, err)
	}
	dir := row.Path[:strings.LastIndex(row.Path, "/")]
	if b, _ := os.ReadFile(dir + "/known_hosts"); strings.TrimSpace(string(b)) != "git.example.com ssh-ed25519 AAAAC3Nza" {
		t.Fatalf("known_hosts %q", b)
	}
	repo, other := t.TempDir(), t.TempDir()
	f.git(repo, "init", "-q")
	f.git(repo, "remote", "add", "origin", url)
	f.git(other, "init", "-q")
	f.git(other, "remote", "add", "origin", "git@git.example.com:grp/other.git")
	want := f.run.home + "/.agent-teams/git-ssh " + dir
	if got := f.git(repo, "config", "core.sshCommand"); got != want {
		t.Fatalf("sshCommand %q, want %q", got, want)
	}
	if got := f.git(other, "config", "core.sshCommand"); got != "" {
		t.Fatalf("other repo sshCommand %q", got)
	}
	// The wrapper hands ssh the key and the pinned host key (a fake ssh prints its arguments).
	bin := t.TempDir()
	if err := os.WriteFile(bin+"/ssh", []byte("#!/bin/sh\necho \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", f.run.home+"/.agent-teams/git-ssh", dir, "git@git.example.com", "git-upload-pack 'grp/app.git'")
	cmd.Env = f.run.env("PATH=" + bin + ":" + os.Getenv("PATH"))
	out, err := cmd.Output()
	if err != nil || !strings.Contains(string(out), "-i "+row.Path) || !strings.Contains(string(out), "UserKnownHostsFile="+dir+"/known_hosts") {
		t.Fatalf("wrapper %q %v", out, err)
	}
}

func TestDirNameAndQuote(t *testing.T) {
	if got := dirName("git.example.com:2222/grp/a b"); got != "git.example.com_2222__grp__a_b" {
		t.Fatalf("dirName %q", got)
	}
	if got := shellQuote("it's"); got != `'it'\''s'` {
		t.Fatalf("quote %q", got)
	}
}
