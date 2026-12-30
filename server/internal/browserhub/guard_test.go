package browserhub

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// What a client may write to get past the relay's rules. The commands go out as they are written:
// encoding them with Go would tidy up what matters here.

type rawAgent struct {
	w  *world
	ws *websocket.Conn
	in chan message
}

func (w *world) raw(session string) *rawAgent {
	w.t.Helper()
	ws, _, err := websocket.Dial(w.ctx, w.url("/cdp"), bearer(w.key(session)))
	ok(w.t, err)
	ws.SetReadLimit(browsers.MaxMessage)
	r := &rawAgent{w: w, ws: ws, in: make(chan message, 4096)}
	go func() {
		defer close(r.in)
		for {
			_, b, err := ws.Read(context.Background())
			if err != nil {
				return
			}
			var m message
			_ = json.Unmarshal(b, &m)
			r.in <- m
		}
	}()
	w.t.Cleanup(func() { _ = ws.CloseNow() })
	return r
}

func (r *rawAgent) send(format string, a ...any) {
	r.w.t.Helper()
	ok(r.w.t, r.ws.Write(r.w.ctx, websocket.MessageText, []byte(fmt.Sprintf(format, a...))))
}

// answers are the next n answers to id, without the events between them.
func (r *rawAgent) answers(id int64, n int) []message {
	r.w.t.Helper()
	var out []message
	late := time.After(10 * time.Second)
	for len(out) < n {
		select {
		case m, open := <-r.in:
			if !open {
				r.w.t.Fatalf("the connection ended before the answer to %d", id)
			}
			if m.ID == id && m.Method == "" {
				out = append(out, m)
			}
		case <-late:
			r.w.t.Fatalf("no answer to %d", id)
		}
	}
	return out
}

func (r *rawAgent) refused(id int64, why string) {
	r.w.t.Helper()
	if m := r.answers(id, 1)[0]; m.Error == nil || !strings.Contains(m.Error.Message, why) {
		r.w.t.Fatalf("command %d was let through, want a refusal with %q: %s", id, why, asJSON(m))
	}
}

// tab opens a tab and attaches to it.
func (r *rawAgent) tab() (target, session string) {
	r.w.t.Helper()
	var t struct{ TargetID, SessionID string }
	r.send(`{"id":1,"method":"Target.createTarget","params":{"url":"about:blank"}}`)
	ok(r.w.t, json.Unmarshal(r.answers(1, 1)[0].Result, &t))
	r.send(`{"id":2,"method":"Target.attachToTarget","params":{"targetId":%q,"flatten":true}}`, t.TargetID)
	ok(r.w.t, json.Unmarshal(r.answers(2, 1)[0].Result, &t))
	return t.TargetID, t.SessionID
}

// TestExactKeys: Chrome knows a param by its exact name; the relay must look at the same one, and
// what it did not look at must not reach Chrome.
func TestExactKeys(t *testing.T) {
	w, cs := withChromes(t, nil)
	theirs, _ := w.agent("s2").open("https://example.com/theirs")
	r := w.raw("s1")
	mine, session := r.tab()
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	chrome := cs.of(b.ID)

	r.send(`{"id":3,"method":"Target.attachToTarget","params":{"targetId":%q,"TARGETID":%q,"flatten":true}}`, theirs, mine)
	r.refused(3, noTarget)
	r.send(`{"id":4,"sessionId":%q,"method":"Target.attachToTarget","params":{"targetId":%q,"TargetID":%q,"flatten":true}}`, session, theirs, mine)
	r.refused(4, noTarget)
	r.send(`{"id":5,"method":"Target.closeTarget","params":{"targetId":%q,"TARGETID":%q}}`, theirs, mine)
	r.refused(5, noTarget)
	r.send(`{"id":6,"method":"Target.attachToTarget","params":{"targetId":%q,"flatten":false,"FLATTEN":true}}`, mine)
	r.refused(6, "flatten")
	r.send(`{"id":12,"method":"Target.attachToTarget","params":{"targetId":%q,"autoAttach":false}}`, mine)
	r.refused(12, "flatten")
	r.send(`{"id":7,"method":"Target.detachFromTarget","params":{"sessionId":"other","SESSIONID":%q}}`, session)
	r.refused(7, noSession)
	r.send(`{"id":8,"method":"Browser.setWindowBounds","params":{"windowId":7,"WINDOWID":0}}`)
	r.refused(8, "window")

	r.send(`{"id":9,"METHOD":"Browser.getVersion","SESSIONID":"nobody","x":1,"method":"Target.getTargetInfo","params":{"targetId":%q,"targetId":%q}}`, theirs, mine)
	r.answers(9, 1)
	sent := chrome.sent("Target.getTargetInfo")
	if len(sent) != 1 || string(sent[0].Params) != fmt.Sprintf(`{"targetId":%q}`, mine) {
		t.Fatalf("Chrome got %s", asJSON(sent))
	}
	r.send(`{"id":10,"sessionId":%q,"method":"DOM.setFileInputFiles","params":{"files":["/etc/passwd"],"files":[],"FILES":[]}}`, session)
	r.answers(10, 1)
	r.send(`{"id":11,"sessionId":%q,"method":"Input.dispatchDragEvent","params":{"type":"drop","data":{"items":[],"files":["/etc/passwd"],"files":[]}}}`, session)
	r.answers(11, 1)
	for _, m := range append(chrome.sent("DOM.setFileInputFiles"), chrome.sent("Input.dispatchDragEvent")...) {
		if strings.Contains(string(m.Params), "passwd") {
			t.Fatalf("Chrome got %s", m.Params)
		}
	}
	if len(chrome.sent("Input.dispatchDragEvent")) != 1 {
		t.Fatal("the drag did not arrive")
	}
}

// TestRepeatedID: an answer is matched to its command by id, so an id in use cannot be taken again.
func TestRepeatedID(t *testing.T) {
	w, cs := withChromes(t, nil)
	theirs, _ := w.agent("s2").open("https://example.com/theirs")
	r := w.raw("s1")
	r.tab()
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	chrome, gate := cs.of(b.ID), make(chan struct{})
	chrome.mu.Lock()
	chrome.hold["Target.getTargets"] = gate
	chrome.mu.Unlock()
	r.send(`{"id":9,"method":"Target.getTargets"}`)
	r.send(`{"id":9,"method":"Browser.getVersion"}`)
	r.refused(9, "id")
	close(gate)
	if m := r.answers(9, 1)[0]; m.Error != nil || strings.Contains(string(m.Result), theirs) {
		t.Fatalf("the list got past the filter: %s", asJSON(m))
	}
	r.send(`{"id":9,"method":"Browser.getVersion"}`) // free again
	if m := r.answers(9, 1)[0]; m.Error != nil {
		t.Fatal(m.Error)
	}
}

// TestOddID: a command whose answer could not be told is refused. A createTarget waiting for ever
// would hold back what Chrome says of others' new tabs, which stay paused meanwhile.
func TestOddID(t *testing.T) {
	w, cs := withChromes(t, nil)
	r := w.raw("s1")
	r.tab()
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	before := len(cs.of(b.ID).sent("Target.createTarget"))
	for _, id := range []string{`"id":0,`, `"id":"a",`, `"id":7.5,`, `"id":null,`, `"id":-1,`, ``} {
		r.send(`{%s"method":"Target.createTarget","params":{"url":"about:blank"}}`, id)
		select {
		case m := <-r.in:
			for m.Method != "" {
				m = <-r.in
			}
			if m.Error == nil {
				t.Errorf("%s was let through: %s", id, asJSON(m))
			}
		case <-time.After(3 * time.Second):
			t.Errorf("%s: no answer", id)
		}
	}
	if n := len(cs.of(b.ID).sent("Target.createTarget")); n != before {
		t.Errorf("%d reached Chrome", n-before)
	}
}

// TestChromeTakeover: with a real Chrome, a page's own CDP session does not lead to another's tab.
func TestChromeTakeover(t *testing.T) {
	w, _ := realWorld(t)
	a2 := w.agent("s2")
	theirs, p2 := a2.open("http://localhost:3000/secret-of-s2")
	a2.shows(p2, title, "two")
	r := w.raw("s1")
	mine, session := r.tab()
	for i, params := range []string{`"targetId":%[1]q,"TARGETID":%[2]q`, `"TARGETID":%[2]q,"targetId":%[1]q`, `"targetId":%[2]q,"targetId":%[1]q`} {
		r.send(`{"id":%d,"sessionId":%q,"method":"Target.attachToTarget","params":{"flatten":true,%s}}`, 10+i, session, fmt.Sprintf(params, theirs, mine))
		r.refused(int64(10+i), noTarget)
	}
	if got := a2.eval(p2, title); got != "two" {
		t.Fatalf("title %q", got)
	}
}

// TestChromePageSession: what Chrome tells or does on a page's session about the whole browser stays
// with the relay.
func TestChromePageSession(t *testing.T) {
	w, _ := realWorld(t)
	a1, a2 := w.agent("s1"), w.agent("s2")
	theirs, p2 := a2.open("http://localhost:3000/secret-of-s2")
	a2.shows(p2, title, "two")
	_, p1 := a1.open("http://localhost:3000/")
	a1.shows(p1, title, "one")
	a1.must(p1, "Target.setDiscoverTargets", args{"discover": true}, nil)
	later, _ := a2.open("http://localhost:3000/later")
	a1.must(p1, "Page.reload", nil, nil)
	a1.eval(p1, "1")
	if a1.heard(theirs) || a1.heard(later) {
		t.Fatal("heard of another's tab")
	}
	for _, m := range []string{"Tracing.start", "Storage.clearDataForOrigin", "ServiceWorker.enable", "CacheStorage.requestCacheNames",
		"BackgroundService.startObserving", "SystemInfo.getInfo", "HeapProfiler.takeHeapSnapshot", "Security.enable", "Target.createBrowserContext", "NewDomain.enable"} {
		a1.refused(p1, m, args{}, "not allowed")
	}
	if len(a1.targets()) != 1 {
		t.Fatalf("targets %v", a1.targets())
	}
}

// TestPageAttachment: should Chrome attach a page's session to another's tab anyway, the relay lets go of it there.
func TestPageAttachment(t *testing.T) {
	w, cs := withChromes(t, nil)
	theirs, _ := w.agent("s2").open("https://example.com/theirs")
	a1 := w.agent("s1")
	_, p1 := a1.open("https://example.com/mine")
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	chrome := cs.of(b.ID)
	chrome.mu.Lock()
	chrome.all(func(f *fakeConn) {
		if f.sessions[p1] == "" {
			return
		}
		m := event("Target.attachedToTarget", args{"sessionId": "Sx", "targetInfo": chrome.targets[theirs], "waitingForDebugger": true})
		m.SessionID = p1
		f.emit(m)
	})
	chrome.mu.Unlock()
	eventually(t, "the relay to let go", func() bool {
		for _, m := range chrome.sent("Target.detachFromTarget") {
			if m.SessionID == p1 && strings.Contains(string(m.Params), "Sx") {
				return true
			}
		}
		return false
	})
	a1.refused("Sx", "Runtime.evaluate", args{"expression": "1"}, noSession)
	if a1.heard("Sx") {
		t.Fatal("heard of the attachment")
	}
}
