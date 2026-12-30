package browserhub

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browsers/browserstest"
)

func (c *fakeChrome) at(url string) (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range c.targets {
		if t.URL == url {
			n++
		}
	}
	return n
}

// TestExternalMoved: with another address, or none, a running external browser is let go of and the
// employee's next command works where the settings say now.
func TestExternalMoved(t *testing.T) {
	one, two := newFakeChrome(t), newFakeChrome(t)
	w, cs := withChromes(t, nil)
	w.hub.cfg.Public = func(netip.Addr) bool { return true }
	save := func(address string) {
		t.Helper()
		ok(t, browsers.SaveExternal(w.ctx, w.db.Pool, w.hub.Vault, "u1", "p1", address))
		w.hub.ExternalChanged(w.ctx, "u1", "p1")
	}
	save(one.srv.URL)
	a := w.agent("s1")
	a.open("https://example.com/first")
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	save(one.srv.URL) // the same again
	a.open("https://example.com/first")

	save(two.srv.URL)
	select {
	case <-a.done:
	case <-time.After(5 * time.Second):
		t.Fatal("still connected to the old browser")
	}
	w.agent("s1").open("https://example.com/second")
	if one.at("https://example.com/first") != 0 || one.at("https://example.com/second") != 0 || two.at("https://example.com/second") != 1 {
		t.Fatal("tabs left in the old browser, or none in the new one")
	}
	pages, err := w.hub.Pages(w.ctx, b.ID)
	if err != nil || len(pages) != 1 {
		t.Fatalf("the platform sees %v %v", pages, err)
	}

	save("")
	w.agent("s1").open("https://example.com/third")
	if _, up := w.svc.Running(b.ID); !up || w.browser(b.ID).External || cs.of(b.ID).at("https://example.com/third") != 1 {
		t.Fatal("not in the platform's browser")
	}
	// A container goes on when the project names an address.
	save(one.srv.URL)
	if w.hub.running(b.ID) == nil || w.browser(b.ID).External {
		t.Fatal("the container was given up")
	}
}

// TestExternalMovedUnheard: the settings changed and the hub was not told; the next command still finds the new address.
func TestExternalMovedUnheard(t *testing.T) {
	one, two := newFakeChrome(t), newFakeChrome(t)
	w, _ := withChromes(t, nil)
	w.hub.cfg.Public = func(netip.Addr) bool { return true }
	ok(t, browsers.SaveExternal(w.ctx, w.db.Pool, w.hub.Vault, "u1", "p1", one.srv.URL))
	w.agent("s1").open("https://example.com/first")
	ok(t, browsers.SaveExternal(w.ctx, w.db.Pool, w.hub.Vault, "u1", "p1", two.srv.URL))
	w.agent("s1").open("https://example.com/second")
	if two.at("https://example.com/second") != 1 {
		t.Fatal("not in the new browser")
	}
}

// TestNoDeny: without BROWSER_DENY this machine's own addresses would pass for public ones.
func TestNoDeny(t *testing.T) {
	w := newWorld(t, nil)
	_, err := w.hub.TestExternal(w.ctx, "http://8.8.8.8:9222")
	is(t, err, errExternalOff)
	if !strings.Contains(w.log.String(), "BROWSER_DENY is empty") {
		t.Fatal("not in the log")
	}
	ok(t, browsers.SaveExternal(w.ctx, w.db.Pool, w.hub.Vault, "u1", "p1", "http://8.8.8.8:9222"))
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	if b, err = w.hub.Ensure(w.ctx, b); err != nil || b.Phase != browsers.PhaseFailed || b.Error != errExternalOff.Error() {
		t.Fatalf("%+v %v", b, err)
	}
}

// stopFails is a browser service that cannot stop containers for a while.
type stopFails struct {
	browsers.Service
	on atomic.Bool
}

func (s *stopFails) Stop(ctx context.Context, id string) error {
	if s.on.Load() {
		return browsers.ErrUnavailable
	}
	return s.Service.Stop(ctx, id)
}

// TestLeftoverContainer: a container that could not be stopped does not keep its slot for good.
func TestLeftoverContainer(t *testing.T) {
	var svc *stopFails
	w, _ := withChromes(t, func(d *Deps) { svc = &stopFails{Service: d.Service}; d.Service = svc })
	b, err := w.hub.Ensure(w.ctx, w.create(browsers.KindTask, "c1"))
	ok(t, err)
	svc.on.Store(true)
	dial := w.svc.Dial
	w.svc.Set(func(f *browserstest.Fake) { f.Dial = nil })
	w.hub.running(b.ID).cdp.close()
	w.phase(b.ID, browsers.PhaseFailed)
	_, err = w.hub.Sweep(w.ctx)
	ok(t, err)
	if _, up := w.svc.Running(b.ID); !up {
		t.Fatal("the test needs it to be left")
	}
	svc.on.Store(false)
	_, err = w.hub.Sweep(w.ctx)
	ok(t, err)
	if _, up := w.svc.Running(b.ID); up {
		t.Fatal("the container was left running")
	}
	w.svc.Set(func(f *browserstest.Fake) { f.Dial = dial })
	if b, err = w.hub.Ensure(w.ctx, b); err != nil || b.Phase != browsers.PhaseLive {
		t.Fatalf("%+v %v", b, err)
	}
	_, err = w.hub.Sweep(w.ctx)
	ok(t, err)
	if _, up := w.svc.Running(b.ID); !up {
		t.Fatal("stopped one in use")
	}
}

// TestProfileLeft: the sign-ins of a project deleted while the browser service was away go later,
// also after a restart of the console.
func TestProfileLeft(t *testing.T) {
	w, _ := withChromes(t, nil)
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	_, err = w.hub.Ensure(w.ctx, b)
	ok(t, err)
	w.svc.Set(func(f *browserstest.Fake) { f.Down = browsers.ErrUnavailable })
	eventually(t, "the service to be away", func() bool { return !w.hub.Available(w.ctx) })
	ok(t, w.db.DeleteProject(w.ctx, "u1", "p1"))
	w.hub.ProjectGone("p1")
	w.svc.Set(func(f *browserstest.Fake) { f.Down = nil })
	again := New(w.hub.Deps) // a new console knows only what is in the database
	eventually(t, "the service to be back", func() bool { return again.Available(w.ctx) })
	_, err = again.Sweep(w.ctx)
	ok(t, err)
	if left, err := browsers.LeftProfiles(w.ctx, w.db.Pool); w.svc.HasProfile("p-p1") || len(left) != 0 || err != nil {
		t.Fatalf("the profile stayed: %v %v", left, err)
	}
}

// TestShare: one user's browsers beyond their share wait, say why, and hold up nobody else.
func TestShare(t *testing.T) {
	w, _ := withChromes(t, func(d *Deps) { d.Cfg.MaxPerUser = 2; d.Cfg.ReadyWait = 300 * time.Millisecond })
	var bs []browsers.Browser
	for range 4 {
		bs = append(bs, w.create(browsers.KindTask, "c1"))
	}
	done := make(chan browsers.Browser, len(bs))
	for _, b := range bs { // at once
		go func() { b, _ := w.hub.Ensure(w.ctx, b); done <- b }()
	}
	var live, queued []browsers.Browser
	for range bs {
		if b := <-done; b.Phase == browsers.PhaseLive {
			live = append(live, b)
		} else if b.Phase == browsers.PhaseQueued && b.Error == whyShare {
			queued = append(queued, b)
		} else {
			t.Fatalf("%+v", b)
		}
	}
	if len(live) != 2 {
		t.Fatalf("%d run", len(live))
	}
	ok(t, w.hub.UseBrowser(w.ctx, "s1", queued[0]))
	w.agent("s1").refused("", "Target.createTarget", args{"url": "about:blank"}, "as many browsers as one user may")

	theirs := browsers.Browser{UserID: "u2", ProjectID: "p2", Kind: browsers.KindTask, Name: "b"}
	d1 := "d1"
	theirs.ConversationID, theirs.ThreadID = &d1, &d1
	theirs, err := browsers.Create(w.ctx, w.db.Pool, nil, theirs)
	ok(t, err)
	if theirs, err = w.hub.Ensure(w.ctx, theirs); err != nil || theirs.Phase != browsers.PhaseLive {
		t.Fatalf("another user waits: %+v %v", theirs, err)
	}
	ok(t, w.hub.Close(w.ctx, live[0]))
	eventually(t, "one that waited to start", func() bool {
		return w.browser(queued[0].ID).Phase == browsers.PhaseLive || w.browser(queued[1].ID).Phase == browsers.PhaseLive
	})
}

// TestConnectionLimit: a session has no use for more CDP connections, and each can cost much memory.
func TestConnectionLimit(t *testing.T) {
	w, _ := withChromes(t, nil)
	var all []*agent
	for range maxCDP {
		all = append(all, w.agent("s1"))
	}
	try := func(session string) error {
		ws, resp, err := websocket.Dial(w.ctx, w.url("/cdp"), bearer(w.key(session)))
		if err == nil {
			_ = ws.CloseNow()
		} else if resp == nil || resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("%v", err)
		}
		return err
	}
	if try("s1") == nil {
		t.Fatal("no limit")
	}
	ok(t, try("s2"))
	all[0].close()
	eventually(t, "a place", func() bool { return try("s1") == nil })
}

// TestSharedWindow: tabs of several tasks may be in one window of the project's browser.
func TestSharedWindow(t *testing.T) {
	w, cs := withChromes(t, nil)
	a := w.agent("s1")
	target, _ := a.open("about:blank")
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	a.must("", "Browser.getWindowForTarget", args{"targetId": target}, nil)
	a.must("", "Browser.setWindowBounds", args{"windowId": 7, "bounds": args{"width": 1}}, nil)
	a.must("", "Browser.setContentsSize", args{"windowId": 7, "width": 1}, nil)
	if n := len(cs.of(b.ID).sent("Browser.setWindowBounds")) + len(cs.of(b.ID).sent("Browser.setContentsSize")); n != 0 {
		t.Fatal("resized everybody's window")
	}
	own := w.create(browsers.KindTask, "c1")
	ok(t, w.hub.UseBrowser(w.ctx, "s1", own))
	a = w.agent("s1")
	target, _ = a.open("about:blank")
	a.must("", "Browser.getWindowForTarget", args{"targetId": target}, nil)
	a.must("", "Browser.setWindowBounds", args{"windowId": 7, "bounds": args{"width": 1}}, nil)
	if len(cs.of(own.ID).sent("Browser.setWindowBounds")) != 1 {
		t.Fatal("a task's own window kept its size")
	}
}

// TestLongMethod: what a client calls a method is not repeated at length.
func TestLongMethod(t *testing.T) {
	w, _ := withChromes(t, nil)
	r := w.raw("s1")
	r.send(`{"id":1,"method":%q}`, strings.Repeat("x", 1<<20))
	if m := r.answers(1, 1)[0]; m.Error == nil || len(m.Error.Message) > 300 {
		t.Fatalf("answered with %d bytes", len(asJSON(m)))
	}
	if n := len(w.log.String()); n > 100_000 {
		t.Fatalf("logged %d bytes", n)
	}
}

// TestAttachLate: a view attached as the connection ends is refused, not left without an end.
func TestAttachLate(t *testing.T) {
	w, _ := withChromes(t, nil)
	b, err := w.hub.Ensure(w.ctx, w.create(browsers.KindTask, "c1"))
	ok(t, err)
	tab, err := w.hub.OpenTab(w.ctx, browsers.Tab{BrowserID: b.ID, ConversationID: "c1"}, "https://example.com/")
	ok(t, err)
	l := w.hub.running(b.ID)
	l.cdp.close()
	eventually(t, "the platform to let go of it", func() bool { return w.hub.running(b.ID) != l })
	_, err = l.view(tab.TargetID, "S")
	is(t, err, browsers.ErrNotRunning)
}
