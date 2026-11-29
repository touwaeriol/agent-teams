package servergit

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/auth"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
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

func (r *localRunner) sh(line string, stdin []byte) (string, error) {
	r.ran = append(r.ran, line)
	cmd := exec.Command("sh", "-c", line)
	cmd.Env = append(os.Environ(), "HOME="+r.home)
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
	mu      sync.Mutex
	repos   []string
	minted  []string
	revoked []string
	write   bool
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
	cmd.Env = append(os.Environ(), "HOME="+f.run.home, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/false", "SSH_ASKPASS=/bin/false")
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
	t.Cleanup(func() { _ = os.Remove(row.Path) })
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
