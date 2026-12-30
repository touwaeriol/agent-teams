package browserhub

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browsers/browserstest"
	"github.com/touwaeriol/agent-teams/server/internal/core"
)

func redirecting(ws, away string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/away") {
			http.Redirect(w, r, away, http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(`{"webSocketDebuggerUrl":"` + ws + `"}`))
	})
}

// TestIsolation: two employees in one browser see and touch only their own tabs, popups included.
func TestIsolation(t *testing.T) {
	w, cs := withChromes(t, nil)
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	a1, a2 := w.agent("s1"), w.agent("s2")
	for _, a := range []*agent{a1, a2} {
		a.must("", "Target.setDiscoverTargets", args{"discover": true}, nil)
		a.must("", "Target.setAutoAttach", args{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}, nil)
	}
	mine, session := a1.open("https://one.example/")
	theirs, _ := a2.open("https://two.example/")
	popup := cs.of(b.ID).popup(mine, "https://one.example/popup")
	eventually(t, "the popup", func() bool { return a1.heard(popup) })

	if got := a1.targets(); len(got) != 2 || !slices.Contains(got, popup) || slices.Contains(got, theirs) {
		t.Fatalf("s1 sees %v", got)
	}
	if got := a2.targets(); len(got) != 1 || got[0] != theirs {
		t.Fatalf("s2 sees %v", got)
	}
	for _, id := range []string{mine, popup, "blank"} {
		if a2.heard(id) {
			t.Fatalf("s2 heard of %s", id)
		}
	}
	for _, m := range []string{"Target.attachToTarget", "Target.activateTarget", "Target.closeTarget", "Target.getTargetInfo",
		"Target.autoAttachRelated", "Browser.getWindowForTarget"} {
		a2.refused("", m, args{"targetId": mine, "flatten": true}, noTarget)
		a2.refused("", m, args{"targetId": "blank", "flatten": true}, noTarget)
	}
	// Another's page that waits for its debuggers is told to go on, then let go of.
	eventually(t, "s2 to let go of s1's tabs", func() bool {
		return len(cs.of(b.ID).sent("Target.detachFromTarget")) >= 2 && len(cs.of(b.ID).sent("Runtime.runIfWaitingForDebugger")) >= 4
	})

	a1.must("", "Browser.close", nil, nil)
	a1.must(session, "Browser.close", nil, nil)
	if len(cs.of(b.ID).sent("Browser.close")) != 0 {
		t.Fatal("closed the shared browser")
	}
	a1.refused("", "Browser.crash", nil, "not allowed")
	a1.refused("", "Target.createBrowserContext", nil, "not allowed")
	a1.refused("", "Target.exposeDevToolsProtocol", args{"targetId": mine}, "not allowed")
	a1.refused(session, "SystemInfo.getInfo", nil, "not allowed")
	a1.refused("", "Tracing.start", nil, "not allowed")
	a1.refused("SmadeUp", "Runtime.evaluate", nil, noSession)
	a1.refused("", "Target.attachToTarget", args{"targetId": mine}, "flatten")
	a1.refused("", "Browser.setWindowBounds", args{"windowId": 7}, "not found")
	a1.must("", "Browser.getWindowForTarget", args{"targetId": mine}, nil)
	a1.must("", "Browser.setWindowBounds", args{"windowId": 7}, nil)

	a1.must("", "Browser.setDownloadBehavior", args{"behavior": "allow", "downloadPath": "/etc", "eventsEnabled": true}, nil)
	for _, m := range cs.of(b.ID).sent("Browser.setDownloadBehavior") {
		if strings.Contains(string(m.Params), "/etc") {
			t.Fatal("an employee moved the downloads")
		}
	}
	tab, err := w.hub.SessionTab(w.ctx, "s1")
	if err != nil || tab.OwnerLabel != "lead" || tab.ConversationID != "c1" {
		t.Fatalf("tab %+v %v", tab, err)
	}
}

// TestAddresses: only web addresses, and localhost gets the name of the employee's node.
func TestAddresses(t *testing.T) {
	w, cs := withChromes(t, nil)
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	a := w.agent("s1")
	target, session := a.open("http://localhost:3000/a?b=1")
	want := "http://" + HostLabel("n1") + ".localhost:3000/a?b=1"
	pages, err := w.hub.Pages(w.ctx, b.ID)
	if err != nil || pages[target].URL != want || !pages[target].Busy {
		t.Fatalf("pages %+v %v, want %s", pages, err, want)
	}
	for _, bad := range []string{"file:///etc/passwd", " FILE:///x", "chrome://settings", "view-source:https://a.b", "about:version",
		"devtools://devtools", "javascript:alert(1)", "example.com", "\x01file:///x", "http://"} {
		if a.try("", "Target.createTarget", args{"url": bad}, nil) == nil {
			t.Errorf("createTarget opened %q", bad)
		}
		if a.try(session, "Page.navigate", args{"url": bad}, nil) == nil {
			t.Errorf("navigate opened %q", bad)
		}
	}
	page, err := w.hub.Attach(w.ctx, b.ID, target)
	ok(t, err)
	defer page.Close()
	is(t, page.Call(w.ctx, "Page.navigate", args{"url": "file:///etc/passwd"}, nil), browsers.ErrBadURL)
	ok(t, page.Call(w.ctx, "Page.navigate", args{"url": "http://127.0.0.1:81/"}, nil))
	nav := cs.of(b.ID).sent("Page.navigate")
	if got := string(nav[len(nav)-1].Params); !strings.Contains(got, HostLabel("n1")+".localhost:81") {
		t.Fatalf("navigated to %s", got)
	}
	// The user's own tab: only when the task's employees are all on one machine.
	_, err = w.hub.OpenTab(w.ctx, browsers.Tab{BrowserID: b.ID, ConversationID: "c1"}, "http://localhost:3000/")
	ok(t, err)
	_, err = w.hub.OpenTab(w.ctx, browsers.Tab{BrowserID: b.ID, ConversationID: "c2"}, "http://localhost:3000/")
	is(t, err, ErrNoLocal)
	if strings.Contains(w.log.String(), "b=1") {
		t.Fatal("an address's query is in the log")
	}
}

// TestFiles: a page gets only files its employee uploaded; a download only goes to its session.
func TestFiles(t *testing.T) {
	w, cs := withChromes(t, func(d *Deps) { d.Cfg.KeepTaken = 50 * time.Millisecond })
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	a1, a2 := w.agent("s1"), w.agent("s2")
	target, p1 := a1.open("about:blank")
	_, p2 := a2.open("about:blank")
	up, err := w.hub.Upload(w.ctx, w.access("s1"), "a.txt", strings.NewReader("hi"))
	ok(t, err)
	a1.must(p1, "DOM.setFileInputFiles", args{"files": []string{up.Path}}, nil)
	a2.refused(p2, "DOM.setFileInputFiles", args{"files": []string{up.Path}}, noUpload)
	a1.refused(p1, "DOM.setFileInputFiles", args{"files": []string{up.Path, "/data/p/Default/Cookies"}}, noUpload)
	a1.refused(p1, "Input.dispatchDragEvent", args{"data": args{"files": []string{"/data/p/Default/Cookies"}}}, noUpload)
	a1.must(p1, "Input.dispatchDragEvent", args{"data": args{"items": []string{}}}, nil)

	for _, a := range []*agent{a1, a2} {
		a.must("", "Browser.setDownloadBehavior", args{"behavior": "allow", "eventsEnabled": true}, nil)
	}
	w.svc.PutDownload(b.ID, "guid-1", []byte("data"))
	chrome := cs.of(b.ID)
	chrome.mu.Lock()
	chrome.all(func(f *fakeConn) {
		f.emit(event("Browser.downloadWillBegin", args{"frameId": target, "guid": "guid-1", "suggestedFilename": "x"}))
		f.emit(event("Browser.downloadProgress", args{"guid": "guid-1", "state": "completed"}))
	})
	chrome.mu.Unlock()
	begun := func(m message) bool { return m.Method == "Browser.downloadProgress" }
	eventually(t, "the download's events", func() bool { return len(a1.events(begun)) == 1 })
	if len(a2.events(begun)) != 0 || a2.heard("guid-1") {
		t.Fatal("the other session heard of the download")
	}
	_, _, err = w.hub.Download(w.ctx, w.access("s2"), "guid-1")
	is(t, err, browsers.ErrNotFound)
	take := func() (taken func()) {
		t.Helper()
		r, taken, err := w.hub.Download(w.ctx, w.access("s1"), "guid-1")
		ok(t, err)
		data, err := io.ReadAll(r)
		ok(t, err)
		ok(t, r.Close())
		if string(data) != "data" {
			t.Fatalf("read %q", data)
		}
		return taken
	}
	take()
	time.Sleep(100 * time.Millisecond)
	take()() // the first time it did not arrive
	eventually(t, "the file to be removed", func() bool {
		_, err := w.svc.Download(w.ctx, b.ID, "guid-1")
		return errors.Is(err, browsers.ErrNotFound)
	})
}

// TestTypingWaits: the user's keys wait for an employee's fill, but only for a moment.
func TestTypingWaits(t *testing.T) {
	w, cs := withChromes(t, nil)
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	a := w.agent("s1")
	target, session := a.open("about:blank")
	page, err := w.hub.Attach(w.ctx, b.ID, target)
	ok(t, err)
	defer page.Close()
	key := func() time.Duration {
		start := time.Now()
		ok(t, page.Type(w.ctx, "Input.insertText", args{"text": "x"}))
		return time.Since(start)
	}
	gate := make(chan struct{})
	chrome := cs.of(b.ID)
	chrome.mu.Lock()
	chrome.hold["Input.dispatchMouseEvent"] = gate
	chrome.mu.Unlock()
	go func() { _ = a.try(session, "Input.dispatchMouseEvent", args{}, nil) }()
	eventually(t, "the click", func() bool { return len(chrome.sent("Input.dispatchMouseEvent")) == 1 })
	if d := key(); d < typingWait/2 || d > 5*typingWait {
		t.Fatalf("waited %s during a click", d)
	}
	close(gate)
	time.Sleep(2 * handsQuiet)
	if d := key(); d > typingWait/2 {
		t.Fatalf("waited %s for nothing", d)
	}
}

// TestKeys: a key is for one session in one generation on one node, and what it opened ends with it.
func TestKeys(t *testing.T) {
	w, _ := withChromes(t, nil)
	_, err := w.hub.IssueKey(w.ctx, "n2", "h", "s1", 1) // another node's session
	is(t, err, browsers.ErrNotFound)
	_, err = w.hub.IssueKey(w.ctx, "n1", "h", "s1", 2)
	is(t, err, browsers.ErrNotFound)
	_, err = w.hub.Open(w.ctx, "atb_madeup")
	is(t, err, errKey)
	a := w.agent("s1")
	a.must("", "Browser.getVersion", nil, nil)
	key := w.keys["s1"]
	ok(t, w.kv.Del(w.ctx, grantKey(key))) // it expired: no new connection, the open one stays
	_, err = w.hub.Open(w.ctx, key)
	is(t, err, errKey)
	w.hub.recheck(w.ctx)
	a.must("", "Browser.getVersion", nil, nil)
	key = w.key("s1")
	ok(t, w.core.InTx(w.ctx, func(tx *core.Tx) error { _, err := core.BumpOpenGen(w.ctx, tx, "s1"); return err }))
	select {
	case <-a.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the old generation is still connected")
	}
	_, err = w.hub.Open(w.ctx, key)
	is(t, err, errKey)

	other := w.agent("s2")
	other.must("", "Browser.getVersion", nil, nil)
	w.mu.Lock()
	w.stale["n2"] = true // its token was rotated
	w.mu.Unlock()
	w.hub.recheck(w.ctx)
	select {
	case <-other.done:
	case <-time.After(5 * time.Second):
		t.Fatal("a revoked node is still connected")
	}
	for _, k := range w.keys {
		if strings.Contains(w.log.String(), k) {
			t.Fatal("a key is in the log")
		}
	}
}

// TestNotReady: an employee whose browser cannot start is told so in the answer to the command.
func TestNotReady(t *testing.T) {
	w, _ := withChromes(t, func(d *Deps) { d.Cfg.ReadyWait = 300 * time.Millisecond })
	w.svc.Set(func(f *browserstest.Fake) { f.Max = 1 })
	_, err := w.hub.Ensure(w.ctx, w.create(browsers.KindTask, "c1"))
	ok(t, err)
	w.agent("s1").refused("", "Target.getTargets", nil, "slots are in use")

	w.svc.Set(func(f *browserstest.Fake) { f.Max, f.Dial = 0, nil })
	w.agent("s2").refused("", "Target.getTargets", nil, "The browser")
}

// TestSwitchCuts: use_browser drops the CDP connection, the next one goes to the new browser.
func TestSwitchCuts(t *testing.T) {
	w, _ := withChromes(t, nil)
	a := w.agent("s1")
	a.open("about:blank")
	ok(t, w.hub.UseBrowser(w.ctx, "s1", w.create(browsers.KindIncognito, "c1")))
	select {
	case <-a.done:
	case <-time.After(5 * time.Second):
		t.Fatal("still connected to the old browser")
	}
	if got := w.agent("s1").targets(); len(got) != 0 {
		t.Fatalf("tabs in the new browser: %v", got)
	}
}

// TestOnlyConnecting: a client that connects and says nothing starts no browser.
func TestOnlyConnecting(t *testing.T) {
	w, _ := withChromes(t, nil)
	ws, _, err := websocket.Dial(w.ctx, w.url("/cdp"), bearer(w.key("s1")))
	ok(t, err)
	defer ws.CloseNow()
	time.Sleep(200 * time.Millisecond)
	if list, _ := w.svc.List(w.ctx); len(list) != 0 {
		t.Fatalf("started %v", list)
	}
}

// TestEmployeeTab: the hub tells of the tabs employees open and of their popups, not of the user's.
func TestEmployeeTab(t *testing.T) {
	told := make(chan browsers.Tab, 10)
	w, cs := withChromes(t, func(d *Deps) {
		d.EmployeeTab = func(_ context.Context, t browsers.Tab) error { told <- t; return nil }
	})
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	mine, _ := w.agent("s1").open("https://one.example/")
	user, err := w.hub.OpenTab(w.ctx, browsers.Tab{BrowserID: b.ID, ConversationID: "c1"}, "https://user.example/")
	ok(t, err)
	cs.of(b.ID).popup(user.TargetID, "https://user.example/popup")
	popup := cs.of(b.ID).popup(mine, "https://one.example/popup")
	for _, want := range []string{mine, popup} {
		select {
		case got := <-told:
			if got.TargetID != want || got.ConversationID != "c1" || got.OwnerLabel != "lead" || got.BrowserID != b.ID {
				t.Fatalf("told of %+v, want %s", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("not told of %s", want)
		}
	}
}
