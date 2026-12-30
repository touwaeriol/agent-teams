package browsers_test

import (
	"sync"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// TestProjectBrowserOnce: the first who needs the project's browser makes its row, idle; everyone
// else finds it, also at the same moment.
func TestProjectBrowserOnce(t *testing.T) {
	ctx, db, _ := fixture(t)
	var wg sync.WaitGroup
	got := make([]browsers.Browser, 8)
	for i := range got {
		wg.Go(func() {
			var err error
			if got[i], err = browsers.ProjectBrowser(ctx, db, "u1", "p1"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, b := range got {
		if b.ID != got[0].ID || b.Phase != browsers.PhaseIdle || b.External {
			t.Fatalf("browser %+v, want %s", b, got[0].ID)
		}
	}
	_, err := browsers.ProjectBrowser(ctx, db, "u2", "p1")
	is(t, err, browsers.ErrNotFound)
}

// TestPlace: a session's task browser is its session browser; a place uses its own browsers and its
// project's, a session no project's.
func TestPlace(t *testing.T) {
	ctx, db, _ := fixture(t)
	c1 := browsers.Place{UserID: "u1", ProjectID: "p1", ConversationID: "c1"}
	c2 := browsers.Place{UserID: "u1", ProjectID: "p1", ConversationID: "c2", Session: true}
	first, err := browsers.OwnBrowser(ctx, db, c1.New(browsers.KindTask))
	ok(t, err)
	again, err := browsers.OwnBrowser(ctx, db, c1.New(browsers.KindTask))
	ok(t, err)
	if first.ID != again.ID || first.Kind != browsers.KindTask || first.Phase != browsers.PhaseIdle {
		t.Fatalf("own browser %+v then %+v", first, again)
	}
	session, err := browsers.OwnBrowser(ctx, db, c2.New(browsers.KindTask))
	ok(t, err)
	project, err := browsers.ProjectBrowser(ctx, db, "u1", "p1")
	ok(t, err)
	if session.Kind != browsers.KindSession {
		t.Fatalf("session browser %+v", session)
	}
	for _, c := range []struct {
		place browsers.Place
		b     browsers.Browser
		may   bool
	}{{c1, first, true}, {c1, project, true}, {c1, session, false}, {c2, session, true}, {c2, project, false}, {c2, first, false},
		{browsers.Place{UserID: "u2", ProjectID: "p1", ConversationID: "c1"}, first, false}} {
		if c.place.May(c.b) != c.may {
			t.Errorf("%+v may use %s: want %v", c.place, c.b.Kind, c.may)
		}
	}
}

// TestSaveExternal: a bad address is refused; saving one moves the project's browser over unless
// it runs.
func TestSaveExternal(t *testing.T) {
	ctx, db, v := fixture(t)
	b, err := browsers.ProjectBrowser(ctx, db, "u1", "p1")
	ok(t, err)
	external := func() bool {
		t.Helper()
		got, err := browsers.Get(ctx, db, "u1", b.ID)
		ok(t, err)
		return got.External
	}
	for _, bad := range []string{"chrome:9222", "ftp://h/", "ws://", "file:///x"} {
		is(t, browsers.SaveExternal(ctx, db, v, "u1", "p1", bad), browsers.ErrBadExternal)
	}
	ok(t, browsers.SaveExternal(ctx, db, v, "u1", "p1", "wss://chrome.test/?token=s"))
	if !external() {
		t.Fatal("idle browser kept its container")
	}
	ok(t, browsers.SetPhase(ctx, db, b.ID, browsers.PhaseLive, ""))
	ok(t, browsers.SaveExternal(ctx, db, v, "u1", "p1", ""))
	if !external() {
		t.Fatal("changed under a running browser")
	}
}

func TestPageURLs(t *testing.T) {
	for address, good := range map[string]bool{"https://a.test/x": true, "http://localhost:3000": true, "about:blank": true, "": false, "a.test": false,
		"file:///etc/passwd": false, "javascript:1": false, "about:config": false, "https://": false} {
		if (browsers.CheckPageURL(address) == nil) != good {
			t.Errorf("%q: want allowed %v", address, good)
		}
	}
	for in, want := range map[string]string{"http://n7f3a.localhost:5173/a?b#c": "http://localhost:5173/a?b#c", "http://n7f3a.localhost/": "http://localhost/",
		"https://a.test/": "https://a.test/", "http://a.b.localhost/": "http://a.b.localhost/", "about:blank": "about:blank"} {
		if got := browsers.ShownURL(in); got != want {
			t.Errorf("shown %s = %s", in, got)
		}
	}
	if got := browsers.NodeURL("http://localhost:8080/x", "https://a.test/"); got != "http://localhost:8080/x" {
		t.Errorf("no node to take: %s", got)
	}
}
