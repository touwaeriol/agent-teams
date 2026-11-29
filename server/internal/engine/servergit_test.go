package engine_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
	"github.com/touwaeriol/agent-teams/server/internal/servergit"
)

// fakeServerGit plans "private" as a standalone repository (needs the user's yes) and anything else
// as a GitHub App one, and records the grants.
type fakeServerGit struct {
	mu     sync.Mutex
	grants []servergit.Request
}

func (f *fakeServerGit) Plan(_ context.Context, r servergit.Request) (servergit.Plan, error) {
	return servergit.Plan{Server: r.Server, Repo: delivery.ServerRepo{Slug: r.Repo, Standalone: r.Repo == "private"}, Confirm: r.Repo == "private"}, nil
}

func (f *fakeServerGit) Grant(_ context.Context, r servergit.Request) (servergit.Grant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.grants = append(f.grants, r)
	return servergit.Grant{Server: r.Server, Repo: r.Repo, Standalone: r.Confirmed, CloneURL: "https://x/" + r.Repo, ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func (f *fakeServerGit) granted() []servergit.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]servergit.Request(nil), f.grants...)
}

// TestServerGitAccessConfirmation: a GitHub repository is installed at once; a standalone
// repository's credential waits on a card for the user: "拒绝" fails the call without installing,
// "允许" installs it (Confirmed) and answers the call.
func TestServerGitAccessConfirmation(t *testing.T) {
	tm := startTeam(t)
	fake := &fakeServerGit{}
	tm.w.e.Tools.ServerGit = fake

	if res := tm.dev.call("server_git_access", map[string]any{"server": "web", "repo": "acme/app"}); !res.Ok || !strings.Contains(text(res), "acme/app") {
		t.Fatalf("github: %+v", res)
	}
	if g := fake.granted(); len(g) != 1 || g[0].Confirmed {
		t.Fatalf("github grant %+v", g)
	}

	openCard := func() core.QuestionView {
		t.Helper()
		var cards []core.QuestionView
		eventually(t, "server_git card", func() bool {
			tm.b.must(200, "GET", "/api/conversations/"+tm.thread.ID+"/questions?status=open", nil, &cards)
			return len(cards) == 1
		})
		c := cards[0]
		if !c.Blocking || strings.Join(c.Options, ",") != "允许,拒绝" || c.Detail["server_git"] == nil || !strings.Contains(c.Text, "private") {
			t.Fatalf("card %+v", c)
		}
		return c
	}
	answer := func(c core.QuestionView, a string) {
		tm.b.must(200, "POST", "/api/conversations/"+tm.thread.ID+"/questions/"+c.ID+"/answer", map[string]any{"answer": a}, nil)
	}

	deny := tm.dev.startCall("server_git_access", `{"server":"web","repo":"private","minutes":10}`)
	tm.dev.noResult(deny)
	answer(openCard(), "拒绝")
	if res := tm.dev.result(deny); res.Ok || !strings.Contains(text(res), "did not allow") {
		t.Fatalf("denied: %+v", res)
	}
	if len(fake.granted()) != 1 {
		t.Fatal("installed after a refusal")
	}

	allow := tm.dev.startCall("server_git_access", `{"server":"web","repo":"private","minutes":10}`)
	tm.dev.noResult(allow)
	answer(openCard(), "允许")
	if res := tm.dev.result(allow); !res.Ok || !strings.Contains(text(res), "own credential") {
		t.Fatalf("allowed: %+v", res)
	}
	g := fake.granted()
	if len(g) != 2 || !g[1].Confirmed || g[1].Repo != "private" || g[1].TTL != 10*time.Minute || g[1].SessionID != tm.dev.session {
		t.Fatalf("confirmed grant %+v", g)
	}
}
