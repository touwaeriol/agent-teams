package browserhub

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browsers/browserstest"
	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// chromes gives every browser a fakeChrome of its own.
type chromes struct {
	t   *testing.T
	mu  sync.Mutex
	all map[string]*fakeChrome
}

func (c *chromes) of(id string) *fakeChrome {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.all[id] == nil {
		c.all[id] = newFakeChrome(c.t)
	}
	return c.all[id]
}

func (c *chromes) dial(ctx context.Context, id string) (*websocket.Conn, error) {
	return c.of(id).dial(ctx, id)
}

func withChromes(t *testing.T, tune func(*Deps)) (*world, *chromes) {
	t.Helper()
	cs := &chromes{t: t, all: map[string]*fakeChrome{}}
	w := newWorld(t, func(d *Deps) {
		if tune != nil {
			tune(d)
		}
	})
	w.svc.Set(func(f *browserstest.Fake) { f.Dial = cs.dial })
	return w, cs
}

func (w *world) phase(id string, want browsers.Phase) {
	w.t.Helper()
	eventually(w.t, fmt.Sprintf("%s to be %s", id, want), func() bool { return w.browser(id).Phase == want })
}

// TestOneBrowserPerProject: employees of two tasks who come at once get the same browser, started once.
func TestOneBrowserPerProject(t *testing.T) {
	w, _ := withChromes(t, nil)
	var wg sync.WaitGroup
	got := make([]string, 8)
	for i := range got {
		wg.Go(func() {
			b, err := w.hub.SessionBrowser(w.ctx, []string{"s1", "s2"}[i%2])
			if err == nil {
				b, err = w.hub.Ensure(w.ctx, b)
			}
			if err != nil || b.Phase != browsers.PhaseLive {
				t.Errorf("browser %+v: %v", b, err)
			}
			got[i] = b.ID
		})
	}
	wg.Wait()
	for _, id := range got {
		if id != got[0] {
			t.Fatalf("several browsers: %v", got)
		}
	}
	if c, _ := w.svc.Running(got[0]); c.Spec.Profile != "p-p1" {
		t.Fatalf("spec %+v", c.Spec)
	}
}

// TestSessionChoice: the project's setting is for sessions that have no browser yet; a session stays
// with its own, also when the cache forgot, and may only switch to one of its task or project.
func TestSessionChoice(t *testing.T) {
	w, cs := withChromes(t, nil)
	shared, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	ok(t, browsers.SetDefault(w.ctx, w.db.Pool, "u1", "p1", browsers.KindTask))
	again, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	own, err := w.hub.SessionBrowser(w.ctx, "s2")
	ok(t, err)
	if shared.Kind != browsers.KindProject || again.ID != shared.ID || own.Kind != browsers.KindTask || *own.ConversationID != "c2" {
		t.Fatalf("%+v %+v %+v", shared, again, own)
	}
	_, err = w.hub.Ensure(w.ctx, shared)
	ok(t, err)
	w.agent("s1").open("about:blank")
	_ = cs
	eventually(t, "the tab to be recorded", func() bool { ts, _ := browsers.TabsOfSession(w.ctx, w.db.Pool, "s1"); return len(ts) == 1 })
	ok(t, w.kv.Del(w.ctx, choiceKey("s1")))
	if again, err = w.hub.SessionBrowser(w.ctx, "s1"); err != nil || again.ID != shared.ID {
		t.Fatalf("after the cache was emptied: %+v %v", again, err)
	}
	is(t, w.hub.UseBrowser(w.ctx, "s1", own), browsers.ErrNotFound)
	is(t, w.hub.UseBrowser(w.ctx, "x1", shared), browsers.ErrNotFound)
	mine := w.create(browsers.KindIncognito, "c1")
	ok(t, w.hub.UseBrowser(w.ctx, "s1", mine))
	if again, err = w.hub.SessionBrowser(w.ctx, "s1"); err != nil || again.ID != mine.ID {
		t.Fatalf("after the switch: %+v %v", again, err)
	}
	// A plain session has its own whatever the project says.
	w.exec(`UPDATE at_threads SET roles_snapshot = '[{"role":"s","tier":"lead","solo":true}]' WHERE id = 'd1'`)
	if b, err := w.hub.SessionBrowser(w.ctx, "x1"); err != nil || b.Kind != browsers.KindSession {
		t.Fatalf("plain session: %+v %v", b, err)
	}
}

// TestQueue: with every slot taken browsers wait and start in the order they came.
func TestQueue(t *testing.T) {
	w, _ := withChromes(t, nil)
	w.svc.Set(func(f *browserstest.Fake) { f.Max = 1 })
	var bs []browsers.Browser
	for range 4 {
		b, err := w.hub.Ensure(w.ctx, w.create(browsers.KindTask, "c1"))
		ok(t, err)
		bs = append(bs, b)
	}
	if bs[0].Phase != browsers.PhaseLive || bs[1].Phase != browsers.PhaseQueued || bs[3].Phase != browsers.PhaseQueued {
		t.Fatalf("phases %s %s %s", bs[0].Phase, bs[1].Phase, bs[3].Phase)
	}
	// Asking again does not move it back in the queue.
	_, err := w.hub.Ensure(w.ctx, bs[1])
	ok(t, err)
	for i := range 3 {
		ok(t, w.hub.Close(w.ctx, w.browser(bs[i].ID)))
		w.phase(bs[i+1].ID, browsers.PhaseLive)
		for _, later := range bs[i+2:] {
			if _, runs := w.svc.Running(later.ID); runs {
				t.Fatalf("%s runs before its turn", later.ID)
			}
		}
	}
}

// TestQueuePlace: a try in between that finds no slot costs a browser nothing, however often its employee asks.
func TestQueuePlace(t *testing.T) {
	w, _ := withChromes(t, nil)
	w.svc.Set(func(f *browserstest.Fake) { f.Max = 1 })
	var ids []string
	for range 3 {
		b, err := w.hub.Ensure(w.ctx, w.create(browsers.KindTask, "c1"))
		ok(t, err)
		ids = append(ids, b.ID)
	}
	var asking sync.WaitGroup
	for range 4 {
		asking.Go(func() {
			for range 25 {
				if _, err := w.hub.Ensure(w.ctx, browsers.Browser{ID: ids[1]}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	asking.Wait()
	waiting, err := browsers.Queued(w.ctx, w.db.Pool)
	ok(t, err)
	if len(waiting) != 0 && waiting[0].ID == ids[2] && w.browser(ids[1]).Phase == browsers.PhaseQueued {
		t.Fatal("asking again moved it back")
	}
	ok(t, w.hub.Close(w.ctx, w.browser(ids[0])))
	w.phase(ids[1], browsers.PhaseLive)
}

// TestDiskLow: without disk space browsers wait like without a slot, and say why.
func TestDiskLow(t *testing.T) {
	w, _ := withChromes(t, func(d *Deps) { d.Cfg.ReadyWait = 300 * time.Millisecond })
	w.svc.Set(func(f *browserstest.Fake) { f.Full = browsers.ErrDiskLow })
	first, err := w.hub.Ensure(w.ctx, w.create(browsers.KindTask, "c1"))
	ok(t, err)
	next, err := w.hub.Ensure(w.ctx, w.create(browsers.KindTask, "c1"))
	ok(t, err)
	for _, b := range []browsers.Browser{first, next} {
		if b.Phase != browsers.PhaseQueued || b.Error != whyDisk {
			t.Fatalf("%s %q", b.Phase, b.Error)
		}
	}
	w.agent("s1").refused("", "Target.getTargets", nil, "short of disk space")
	w.svc.Set(func(f *browserstest.Fake) { f.Full = nil })
	_, err = w.hub.Sweep(w.ctx)
	ok(t, err)
	w.phase(first.ID, browsers.PhaseLive)
	w.phase(next.ID, browsers.PhaseLive)
	if got := w.browser(next.ID).Error; got != "" {
		t.Fatalf("still says %q", got)
	}
}

// TestIdle: only a browser nobody watches, works in or waits for goes idle, and it starts again.
func TestIdle(t *testing.T) {
	w, cs := withChromes(t, func(d *Deps) { d.Cfg.IdleAfter = time.Millisecond })
	b, err := w.hub.Ensure(w.ctx, w.create(browsers.KindTask, "c1"))
	ok(t, err)
	ok(t, w.hub.UseBrowser(w.ctx, "s1", b))
	sweep := func(want browsers.Phase) {
		t.Helper()
		time.Sleep(5 * time.Millisecond)
		_, err := w.hub.Sweep(w.ctx)
		ok(t, err)
		if got := w.browser(b.ID).Phase; got != want {
			t.Fatalf("phase %s, want %s", got, want)
		}
	}
	a := w.agent("s1")
	target, session := a.open("about:blank")

	page, err := w.hub.Attach(w.ctx, b.ID, target)
	ok(t, err)
	sweep(browsers.PhaseLive)
	page.Close()

	gate := make(chan struct{})
	chrome := cs.of(b.ID)
	chrome.mu.Lock()
	chrome.hold["Runtime.evaluate"] = gate
	chrome.mu.Unlock()
	finished := make(chan error, 1)
	go func() { finished <- a.try(session, "Runtime.evaluate", args{"expression": "1"}, nil) }()
	eventually(t, "the command to arrive", func() bool { return len(chrome.sent("Runtime.evaluate")) == 1 })
	sweep(browsers.PhaseLive)
	close(gate)
	ok(t, <-finished)

	w.exec(`INSERT INTO at_questions (conversation_id, id, asker, audience, kind, text, status, project_id, detail)
		VALUES ('c1', 'q1', 'lead', 'user', 'question', 'log in', 'open', 'p1', jsonb_build_object('browser', jsonb_build_object('browser_id', $1::text)))`, b.ID)
	sweep(browsers.PhaseLive)
	w.exec(`UPDATE at_questions SET status = 'answered'`)
	sweep(browsers.PhaseIdle)
	if _, up := w.svc.Running(b.ID); up {
		t.Fatal("the container still runs")
	}
	if ts, _ := browsers.Tabs(w.ctx, w.db.Pool, b.ID); len(ts) != 0 {
		t.Fatalf("tabs left: %v", ts)
	}
	w.agent("s1").must("", "Browser.getVersion", nil, nil) // the next command starts it again
	w.phase(b.ID, browsers.PhaseLive)
}

// TestLostBrowser: a broken connection to a browser that runs is made again with its tabs; one whose
// container is gone is failed, with a reason, until the next command.
func TestLostBrowser(t *testing.T) {
	w, cs := withChromes(t, nil)
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	a := w.agent("s1")
	target, _ := a.open("about:blank")
	cs.of(b.ID).crash()
	<-a.done
	eventually(t, "the connection to be back", func() bool { return w.hub.running(b.ID) != nil })
	if got := w.agent("s1").targets(); len(got) != 1 || got[0] != target {
		t.Fatalf("tabs after the reconnection: %v", got)
	}
	ok(t, w.svc.Stop(w.ctx, b.ID))
	cs.of(b.ID).crash()
	w.phase(b.ID, browsers.PhaseFailed)
	if w.browser(b.ID).Error != whyLost {
		t.Fatalf("reason %q", w.browser(b.ID).Error)
	}
	w.agent("s1").must("", "Browser.getVersion", nil, nil)
	w.phase(b.ID, browsers.PhaseLive)
}

// TestProxyForgotten: after a restart of the browser service a browser with a proxy gets it again and
// keeps its tabs: it is never stopped.
func TestProxyForgotten(t *testing.T) {
	w, cs := withChromes(t, nil)
	b := w.create(browsers.KindTask, "c1")
	w.exec(`UPDATE at_browsers SET setup = '{"proxy": "socks5h://proxy.example:1080"}' WHERE id = '` + b.ID + `'`)
	ok(t, w.hub.UseBrowser(w.ctx, "s1", b))
	a := w.agent("s1")
	target, _ := a.open("about:blank")
	w.svc.Set(func(f *browserstest.Fake) { f.Forgotten = map[string]bool{b.ID: true} })
	cs.of(b.ID).crash()
	<-a.done
	eventually(t, "the connection to be back", func() bool { return w.hub.running(b.ID) != nil })
	if got := w.agent("s1").targets(); len(got) != 1 || got[0] != target {
		t.Fatalf("tabs after the restart: %v", got)
	}
	if c, _ := w.svc.Running(b.ID); c.Spec.Proxy != "socks5h://proxy.example:1080" || c.Starts != 2 {
		t.Fatalf("container %+v", c)
	}
}

// TestRestart: a new console takes over the browsers that run, knows whose their tabs are, gives up
// the ones that are gone and stops containers nobody knows.
func TestRestart(t *testing.T) {
	w, cs := withChromes(t, nil)
	runs, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	a := w.agent("s1")
	target, _ := a.open("about:blank")
	eventually(t, "the tab to be recorded", func() bool { ts, _ := browsers.Tabs(w.ctx, w.db.Pool, runs.ID); return len(ts) == 1 })
	gone := w.create(browsers.KindTask, "c1")
	ok(t, browsers.SetPhase(w.ctx, w.db.Pool, gone.ID, browsers.PhaseLive, ""))
	ok(t, w.svc.Start(w.ctx, "br_nobody", browsers.Spec{}))

	next := New(w.hub.Deps)
	ctx, cancel := context.WithCancel(w.ctx)
	done := make(chan struct{})
	go func() { next.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	eventually(t, "the takeover", func() bool { return next.running(runs.ID) != nil && w.browser(gone.ID).Phase == browsers.PhaseFailed })
	if !next.running(runs.ID).owns("s1", target) {
		t.Fatal("the tab lost its owner")
	}
	eventually(t, "the stray container to stop", func() bool { _, up := w.svc.Running("br_nobody"); return !up })
	if _, err := next.Open(w.ctx, w.keys["s1"]); err != nil {
		t.Fatalf("the key did not survive the restart: %v", err)
	}
	_ = cs
}

// TestEnds: an ended session's tabs close, an ended task's own browsers and its tabs in the shared one.
func TestEnds(t *testing.T) {
	w, cs := withChromes(t, nil)
	shared, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	a1, a2 := w.agent("s1"), w.agent("s2")
	mine, _ := a1.open("about:blank")
	theirs, _ := a2.open("about:blank")
	byUser, err := w.hub.OpenTab(w.ctx, browsers.Tab{BrowserID: shared.ID, ConversationID: "c1"}, "https://example.com/")
	ok(t, err)
	own, err := w.hub.Ensure(w.ctx, w.create(browsers.KindIncognito, "c1"))
	ok(t, err)

	ok(t, w.core.InTx(w.ctx, func(tx *core.Tx) error { return core.CloseSession(w.ctx, tx, "s1", "done") }))
	has := func(id string) bool {
		c := cs.of(shared.ID)
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.targets[id] != nil
	}
	select {
	case <-a1.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the ended session is still connected")
	}
	eventually(t, "the session's tab to close", func() bool { return !has(mine) })
	if !has(theirs) || !has(byUser.TargetID) {
		t.Fatal("closed somebody else's tab")
	}
	w.hub.ConversationEnded(w.ctx, "c1")
	eventually(t, "the task's tabs to close", func() bool { return !has(byUser.TargetID) })
	if _, up := w.svc.Running(own.ID); up || !has(theirs) {
		t.Fatal("the task's browser stayed, or the other task's tab went")
	}
	if _, err := browsers.ByID(w.ctx, w.db.Pool, own.ID); err == nil {
		t.Fatal("the task's browser is not closed")
	}
	// The job finishes what a restart cut short.
	left := w.create(browsers.KindTask, "c2")
	w.exec(`UPDATE at_threads SET status = 'done' WHERE id = 'c2'`)
	_, err = w.hub.Sweep(w.ctx)
	ok(t, err)
	if _, err := browsers.ByID(w.ctx, w.db.Pool, left.ID); err == nil || has(theirs) {
		t.Fatal("the job left an ended task's browser or tab")
	}
}

// TestForget: one site's cookies go, or the whole profile; a deleted project leaves nothing.
func TestForget(t *testing.T) {
	w, cs := withChromes(t, nil)
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	target, _ := w.agent("s1").open("https://www.example.com/account?token=secret")
	ok(t, w.hub.SignedIn(w.ctx, b.ID, target))
	sites := func() string {
		ss, err := browsers.Sites(w.ctx, w.db.Pool, "u1", "p1")
		ok(t, err)
		return string(asJSON(ss))
	}
	if s := sites(); !strings.Contains(s, `"www.example.com"`) || strings.Contains(s, "account") {
		t.Fatalf("sites %s", s)
	}
	chrome := cs.of(b.ID)
	chrome.jar = []cookie{{Name: "sid", Domain: ".example.com"}, {Name: "sid", Domain: "other.org"}, {Name: "x", Domain: "notexample.com"}}
	ok(t, w.hub.ForgetSite(w.ctx, "u1", "p1", "www.example.com"))
	if len(chrome.jar) != 2 || sites() != "[]" {
		t.Fatalf("left %v %s", chrome.jar, sites())
	}
	is(t, w.hub.ForgetSite(w.ctx, "u1", "p1", "www.example.com"), browsers.ErrNotFound)
	ok(t, w.hub.ForgetProfile(w.ctx, "u1", "p1"))
	if w.svc.HasProfile("p-p1") || w.browser(b.ID).Phase != browsers.PhaseIdle {
		t.Fatal("the profile stayed")
	}
	_, err = w.hub.Ensure(w.ctx, b)
	ok(t, err)
	w.exec(`DELETE FROM at_projects WHERE id = 'p1'`)
	w.hub.ProjectGone("p1")
	if _, up := w.svc.Running(b.ID); up || w.svc.HasProfile("p-p1") {
		t.Fatal("the deleted project left its browser")
	}
}

type names map[string]string

func (n names) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr(n[host])}, nil
}

// TestExternal: the project's own browser is used at its address, but never one inside our networks,
// whichever way it is named.
func TestExternal(t *testing.T) {
	chrome := newFakeChrome(t)
	inside := chrome.srv.URL // on 127.0.0.1
	port := mustURL(t, inside).Port()
	w, _ := withChromes(t, func(d *Deps) {
		d.Cfg.Resolver = names{"inside.example": "127.0.0.1", "meta.example": "169.254.169.254"}
		d.Cfg.Deny = []netip.Prefix{netip.MustParsePrefix("8.8.4.0/24")}
	})
	for _, address := range []string{inside, "ws://127.0.0.1:" + port, "http://inside.example:" + port, "ws://meta.example/x",
		"http://[::ffff:127.0.0.1]:" + port, "http://10.0.0.1", "ws://8.8.4.4:9222"} {
		_, err := w.hub.TestExternal(w.ctx, address)
		is(t, err, errExternalPrivate)
	}
	for _, address := range []string{"", "file:///etc/passwd", "127.0.0.1:9222", "ftp://example.com"} {
		_, err := w.hub.TestExternal(w.ctx, address)
		is(t, err, errExternalURL)
	}
	// What the debugging port answers is checked too: here it is reachable, the address it names is not.
	public := func(a netip.Addr) bool { return a == netip.MustParseAddr("127.0.0.1") }
	w.hub.cfg.Public = func(a netip.Addr) bool { return public(a) }
	evil := newFakeChrome(t)
	evil.srv.Config.Handler = redirecting("ws://169.254.169.254/devtools", "http://169.254.169.254/latest")
	_, err := w.hub.TestExternal(w.ctx, evil.srv.URL)
	is(t, err, errExternalPrivate)
	_, err = w.hub.TestExternal(w.ctx, evil.srv.URL+"/away")
	is(t, err, errExternalAnswer) // a redirect is not followed

	product, err := w.hub.TestExternal(w.ctx, inside)
	if err != nil || product != "FakeChrome/1" {
		t.Fatalf("%q %v", product, err)
	}
	ok(t, browsers.SetExternal(w.ctx, w.db.Pool, w.hub.Vault, "u1", "p1", inside+"/?token=topsecret"))
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	b, err = w.hub.Ensure(w.ctx, b)
	if err != nil || b.Phase != browsers.PhaseLive || !b.External {
		t.Fatalf("%+v %v", b, err)
	}
	if _, up := w.svc.Running(b.ID); up {
		t.Fatal("a container was started")
	}
	a := w.agent("s1")
	target, session := a.open("https://example.com/")
	a.refused("", "Target.createTarget", args{"url": "http://localhost:3000/"}, "external")
	a.refused(session, "DOM.setFileInputFiles", args{"files": []string{"/x"}}, "external")
	if n := len(chrome.sent("Browser.setDownloadBehavior")); n != 0 {
		t.Fatal("changed the user's own browser's downloads")
	}
	ok(t, w.hub.Close(w.ctx, b))
	chrome.mu.Lock()
	defer chrome.mu.Unlock()
	if chrome.targets[target] != nil || chrome.targets["blank"] == nil {
		t.Fatalf("closing left %v", chrome.targets)
	}
	if strings.Contains(w.log.String(), "topsecret") {
		t.Fatal("the address is in the log")
	}
}

// TestExternalAtStart: a browser starts where the project's settings say at that moment, one that waited
// in the queue too; one that runs stays.
func TestExternalAtStart(t *testing.T) {
	chrome := newFakeChrome(t)
	w, _ := withChromes(t, nil)
	w.hub.cfg.Public = func(netip.Addr) bool { return true }
	w.svc.Set(func(f *browserstest.Fake) { f.Max = 1 })
	blocker, err := w.hub.Ensure(w.ctx, w.create(browsers.KindTask, "c1"))
	ok(t, err)
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	b, err = w.hub.Ensure(w.ctx, b)
	if err != nil || b.Phase != browsers.PhaseQueued {
		t.Fatalf("%+v %v", b, err)
	}
	ok(t, browsers.SetExternal(w.ctx, w.db.Pool, w.hub.Vault, "u1", "p1", chrome.srv.URL)) // the row still says container
	w.hub.kick()
	w.phase(b.ID, browsers.PhaseLive)
	if _, up := w.svc.Running(b.ID); up || !w.browser(b.ID).External {
		t.Fatal("started in a container")
	}
	ok(t, browsers.SetExternal(w.ctx, w.db.Pool, w.hub.Vault, "u1", "p1", ""))
	if now, err := w.hub.Ensure(w.ctx, b); err != nil || !w.browser(b.ID).External || now.Phase != browsers.PhaseLive {
		t.Fatalf("moved while it ran: %+v %v", now, err)
	}
	ok(t, w.hub.Close(w.ctx, blocker))
	w.exec(`UPDATE at_browsers SET phase = 'idle' WHERE id = '` + b.ID + `'`)
	ok(t, w.hub.halt(w.browser(b.ID)))
	_, err = w.hub.Ensure(w.ctx, b)
	ok(t, err)
	w.phase(b.ID, browsers.PhaseLive)
	if _, up := w.svc.Running(b.ID); !up || w.browser(b.ID).External {
		t.Fatal("still external")
	}
}

// TestOneTaskBrowser: employees of a task who come at once share its browser.
func TestOneTaskBrowser(t *testing.T) {
	w, _ := withChromes(t, nil)
	w.exec(`UPDATE at_projects SET browser_default = 'task'`)
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			c1 := "c1"
			if _, err := browsers.OwnBrowser(w.ctx, w.db.Pool, browsers.Browser{UserID: "u1", ProjectID: "p1", Kind: browsers.KindTask, ConversationID: &c1, ThreadID: &c1}); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	list, err := browsers.OwnOfConversation(w.ctx, w.db.Pool, "c1")
	if err != nil || len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("%d browsers, %v", len(list), err)
	}
}
