package browserview

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browserhub/hubtest"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// watcher is the user's end of a view on a fake page.
type watcher struct {
	t    *testing.T
	ctx  context.Context
	page *hubtest.Page
	conn *websocket.Conn
	done chan struct{} // Serve returned
	logs *bytes.Buffer
	used atomic.Int32
}

func watch(t *testing.T, page *hubtest.Page, ownTab bool) *watcher {
	t.Helper()
	w := &watcher{t: t, page: page, done: make(chan struct{}), logs: &bytes.Buffer{}}
	log := slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		defer close(w.done)
		conn, err := websocket.Accept(rw, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		Serve(r.Context(), conn, page, Options{Log: log, TargetID: "T1", OwnTab: ownTab, Used: func(context.Context) { w.used.Add(1) },
			Closed: func(context.Context) string { return browsers.ClosedTab }})
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	w.ctx = ctx
	conn, _, err := websocket.Dial(ctx, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetReadLimit(1 << 24)
	w.conn = conn
	t.Cleanup(func() { conn.CloseNow(); <-w.done })
	return w
}

// shorten changes a timing until the test and its views have ended.
func shorten(t *testing.T, d *time.Duration, to time.Duration) {
	was := *d
	*d = to
	t.Cleanup(func() { *d = was })
}

func (w *watcher) send(in browsers.ViewInput) {
	w.t.Helper()
	raw, _ := json.Marshal(in)
	if err := w.conn.Write(w.ctx, websocket.MessageText, raw); err != nil {
		w.t.Fatal(err)
	}
}

// next is the next message: a frame or a JSON message.
func (w *watcher) next() (*browsers.Frame, browsers.ViewMessage) {
	w.t.Helper()
	kind, raw, err := w.conn.Read(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	if kind == websocket.MessageBinary {
		f, err := browsers.DecodeFrame(raw)
		if err != nil {
			w.t.Fatal(err)
		}
		return &f, browsers.ViewMessage{}
	}
	var m browsers.ViewMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		w.t.Fatal(err)
	}
	return nil, m
}

func (w *watcher) message(typ string) browsers.ViewMessage {
	w.t.Helper()
	for {
		if f, m := w.next(); f == nil && m.Type == typ {
			return m
		}
	}
}

func (w *watcher) wait(what string, ok func() bool) {
	w.t.Helper()
	for w.ctx.Err() == nil {
		if ok() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	w.t.Fatalf("timed out waiting for %s; calls %+v", what, w.page.Calls())
}

// calls waits for n calls of the methods and returns them.
func (w *watcher) calls(n int, methods ...string) []hubtest.Call {
	w.t.Helper()
	w.wait(strings.Join(methods, ","), func() bool { return len(w.page.Calls(methods...)) >= n })
	return w.page.Calls(methods...)
}

func picture(width, height int) []byte {
	var b bytes.Buffer
	_ = jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, width, height)), nil)
	return b.Bytes()
}

func frameEvent(no int, data []byte) map[string]any {
	return map[string]any{"data": data, "sessionId": no,
		"metadata": map[string]any{"offsetTop": 7, "pageScaleFactor": 1, "deviceWidth": 1280, "deviceHeight": 657, "scrollOffsetX": 0}}
}

func historyOf(current int, urls ...string) map[string]any {
	entries := []map[string]any{}
	for i, u := range urls {
		entries = append(entries, map[string]any{"id": 10 + i, "url": u, "title": "t" + u})
	}
	return map[string]any{"currentIndex": current, "entries": entries}
}

// TestFrames: the state comes first; a frame is acknowledged and arrives with the picture's size and
// the page's numbers; leaving stops the screencast and lets go of the page.
func TestFrames(t *testing.T) {
	w := watch(t, hubtest.NewPage(), false)
	if _, m := w.next(); m.Type != browsers.ViewState || m.URL != "about:blank" {
		t.Fatalf("first message %+v", m)
	}
	data := picture(640, 329)
	w.page.Emit("Page.screencastFrame", frameEvent(3, data))
	f, _ := w.next()
	if f == nil || f.Width != 640 || f.Height != 329 || f.DeviceWidth != 1280 || f.DeviceHeight != 657 || f.OffsetTop != 7 || f.PageScale != 1 || !bytes.Equal(f.JPEG, data) {
		t.Fatalf("frame %+v", f)
	}
	if ack := w.calls(1, "Page.screencastFrameAck"); ack[0].Params != `{"sessionId":3}` {
		t.Fatalf("ack %+v", ack)
	}
	_ = w.conn.Close(websocket.StatusNormalClosure, "")
	<-w.done
	if !w.page.Closed() || len(w.page.Calls("Page.stopScreencast")) != 1 {
		t.Fatalf("left running: %+v", w.page.Calls())
	}
}

// TestSlowUser: every frame is acknowledged at once while the user reads nothing; once they read
// they get far fewer, the newest last.
func TestSlowUser(t *testing.T) {
	w := watch(t, hubtest.NewPage(), false)
	const n = 60
	big := append(picture(64, 64), make([]byte, 512<<10)...)
	for i := range n {
		w.page.Emit("Page.screencastFrame", frameEvent(i, append(big, byte(i))))
	}
	w.calls(n, "Page.screencastFrameAck")
	got := 0
	for {
		f, _ := w.next()
		if f == nil {
			continue
		}
		got++
		if f.JPEG[len(f.JPEG)-1] == n-1 {
			break
		}
	}
	if got > n/2 {
		t.Fatalf("a slow user got %d of %d frames", got, n)
	}
}

// TestState: navigation, loading and a title the page changes itself reach the user, once each; a
// frame inside the page does not count; a node's localhost is shown as localhost.
func TestState(t *testing.T) {
	shorten(t, &stateEvery, 20*time.Millisecond)
	w := watch(t, hubtest.NewPage(), false)
	w.message(browsers.ViewState)
	w.page.Answer("Page.getNavigationHistory", historyOf(1, "https://a.test/", "http://n7f3a.localhost:5173/x", "https://b.test/"))
	want := browsers.ViewMessage{Type: "state", URL: "http://localhost:5173/x", Title: "thttp://n7f3a.localhost:5173/x", CanBack: true, CanForward: true}
	if m := w.message(browsers.ViewState); m != want { // no event: found by looking
		t.Fatalf("state %+v", m)
	}
	w.page.Emit("Page.frameStartedLoading", map[string]string{"frameId": "inner"})
	w.page.Emit("Page.frameStartedLoading", map[string]string{"frameId": "T1"})
	want.Loading = true
	if m := w.message(browsers.ViewState); m != want {
		t.Fatalf("loading %+v", m)
	}
	w.page.Emit("Page.frameStoppedLoading", map[string]string{"frameId": "T1"})
	want.Loading = false
	if m := w.message(browsers.ViewState); m != want {
		t.Fatalf("loaded %+v", m)
	}
}

// TestInput: each input becomes its CDP command, in order; the keyboard goes through Type; nothing
// the user typed is logged.
func TestInput(t *testing.T) {
	w := watch(t, hubtest.NewPage(), false)
	w.page.Answer("Page.getNavigationHistory", historyOf(1, "https://a.test/", "http://n7f3a.localhost:5173/", "https://c.test/"))
	w.wait("the address", func() bool { _, m := w.next(); return m.CanBack })
	for _, in := range []browsers.ViewInput{
		{Type: "mouse", Action: "move", X: 1, Y: 2, Button: "left"},
		{Type: "mouse", Action: "down", X: 1, Y: 2, Button: "left", Clicks: 2, Modifiers: 8},
		{Type: "mouse", Action: "up", X: 1, Y: 2, Button: "left", Clicks: 2},
		{Type: "wheel", X: 5, Y: 6, DX: 1, DY: -120},
		{Type: "key", Action: "down", Key: "a", Code: "KeyA", KeyCode: 65},
		{Type: "text", Text: "密码secret"},
		{Type: "back"}, {Type: "forward"}, {Type: "reload"},
		{Type: "size", Width: 800, Height: 500}, {Type: "size", Width: 800, Height: 500}, {Type: "size"},
	} {
		w.send(in)
	}
	w.calls(2, "Page.startScreencast")
	var got []string
	for _, c := range w.page.Calls() {
		if c.Method != "Page.getNavigationHistory" {
			got = append(got, c.Method+" "+c.Params+map[bool]string{true: " typed"}[c.Typed])
		}
	}
	cast := func(size string) string {
		return `Page.startScreencast {"format":"jpeg",` + size + `,"quality":60}`
	}
	want := []string{"Page.enable null", cast(`"maxHeight":800,"maxWidth":1280`),
		`Input.dispatchMouseEvent {"type":"mouseMoved","x":1,"y":2,"modifiers":0,"button":"left","buttons":1,"deltaX":0,"deltaY":0}`,
		`Input.dispatchMouseEvent {"type":"mousePressed","x":1,"y":2,"modifiers":8,"button":"left","buttons":1,"clickCount":2,"deltaX":0,"deltaY":0}`,
		`Input.dispatchMouseEvent {"type":"mouseReleased","x":1,"y":2,"modifiers":0,"button":"left","buttons":0,"clickCount":2,"deltaX":0,"deltaY":0}`,
		`Input.dispatchMouseEvent {"type":"mouseWheel","x":5,"y":6,"modifiers":0,"buttons":0,"deltaX":1,"deltaY":-120}`,
		`Input.dispatchKeyEvent {"type":"keyDown","modifiers":0,"key":"a","code":"KeyA","windowsVirtualKeyCode":65,"text":"a","unmodifiedText":"a"} typed`,
		`Input.insertText {"text":"密码secret"} typed`,
		`Page.navigateToHistoryEntry {"entryId":10}`, `Page.navigateToHistoryEntry {"entryId":12}`, "Page.reload null",
		"Page.stopScreencast null", cast(`"maxHeight":500,"maxWidth":800`)}
	if !slices.Equal(got, want) {
		t.Fatalf("calls\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if strings.Contains(w.logs.String(), "secret") {
		t.Fatalf("logged: %s", w.logs)
	}
}

// TestNavigate: only web addresses; localhost stays on the node the tab is on; a refused input
// leaves the view running.
func TestNavigate(t *testing.T) {
	w := watch(t, hubtest.NewPage(), false)
	w.page.Answer("Page.getNavigationHistory", historyOf(0, "http://n7f3a.localhost:5173/"))
	w.wait("the address", func() bool { _, m := w.next(); return m.URL == "http://localhost:5173/" })
	for _, u := range []string{"file:///etc/passwd", "chrome://settings", "javascript:alert(1)", "view-source:https://a.test/", "https://", "a.test"} {
		w.send(browsers.ViewInput{Type: "navigate", URL: u})
		if m := w.message(browsers.ViewError); m.Code != "bad_url" || m.Text == nil || m.Text.Key != m.Message {
			t.Fatalf("%s: %+v", u, m)
		}
	}
	if err := w.conn.Write(w.ctx, websocket.MessageText, []byte(`{"type":"nope"}`)); err != nil {
		t.Fatal(err)
	}
	if m := w.message(browsers.ViewError); m.Code != "bad_input" {
		t.Fatalf("unknown input: %+v", m)
	}
	for i, c := range []struct{ typed, want string }{{"https://a.test/x?y=1", "https://a.test/x?y=1"}, {"about:blank", "about:blank"},
		{"http://localhost:8080/z", "http://n7f3a.localhost:8080/z"}} {
		w.send(browsers.ViewInput{Type: "navigate", URL: c.typed})
		if got := w.calls(i+1, "Page.navigate")[i].Params; got != `{"url":"`+c.want+`"}` {
			t.Fatalf("navigate %s: %s", c.typed, got)
		}
	}
}

// TestDialogs: an alert or confirm in the user's own tab is answered and told; in an employee's tab
// it is left to the employee.
func TestDialogs(t *testing.T) {
	w := watch(t, hubtest.NewPage(), true)
	w.page.Emit("Page.javascriptDialogOpening", map[string]string{"type": "alert", "message": "saved"})
	if m := w.message(browsers.ViewError); m.Code != "dialog" || m.Message != "网页提示：saved" ||
		m.Text == nil || m.Text.Key != "网页提示：{text}" || m.Text.Params["text"] != "saved" {
		t.Fatalf("alert %+v", m)
	}
	w.calls(1, "Page.handleJavaScriptDialog")
	w.page.Emit("Page.javascriptDialogOpening", map[string]string{"type": "confirm", "message": "delete?"})
	if c := w.calls(2, "Page.handleJavaScriptDialog"); c[0].Params != `{"accept":true}` || c[1].Params != `{"accept":false}` {
		t.Fatalf("answers %+v", c)
	}
	theirs := watch(t, hubtest.NewPage(), false)
	theirs.page.Emit("Page.javascriptDialogOpening", map[string]string{"type": "confirm", "message": "x"})
	theirs.send(browsers.ViewInput{Type: "reload"})
	theirs.calls(1, "Page.reload")
	if c := theirs.page.Calls("Page.handleJavaScriptDialog"); len(c) != 0 {
		t.Fatalf("answered an employee's dialog: %+v", c)
	}
}

// TestGone: a closed tab ends the view with the reason as its last message.
func TestGone(t *testing.T) {
	w := watch(t, hubtest.NewPage(), false)
	w.message(browsers.ViewState)
	w.page.Gone()
	if m := w.message(browsers.ViewClosed); m.Code != browsers.ClosedTab {
		t.Fatalf("closed %+v", m)
	}
	if _, _, err := w.conn.Read(w.ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("after the goodbye: %v", err)
	}
	<-w.done
	if !w.page.Closed() {
		t.Fatal("page kept")
	}
}

// TestUsed: operating the page counts as use, watching it does not.
func TestUsed(t *testing.T) {
	shorten(t, &pingEvery, 50*time.Millisecond)
	w := watch(t, hubtest.NewPage(), false)
	go func() {
		for w.ctx.Err() == nil { // answers the pings
			if _, _, err := w.conn.Read(w.ctx); err != nil {
				return
			}
		}
	}()
	w.send(browsers.ViewInput{Type: "size", Width: 300, Height: 300})
	time.Sleep(4 * pingEvery)
	if n := w.used.Load(); n != 0 {
		t.Fatalf("watching counted as use %d times", n)
	}
	w.send(browsers.ViewInput{Type: "mouse", Action: "down", Button: "left"})
	w.wait("use", func() bool { return w.used.Load() == 1 })
}

func TestKeys(t *testing.T) {
	key := func(action, key, code string, vk, mods int) browsers.ViewInput {
		return browsers.ViewInput{Type: "key", Action: action, Key: key, Code: code, KeyCode: vk, Modifiers: mods}
	}
	for name, c := range map[string]struct {
		in   browsers.ViewInput
		want keyEvent
	}{
		"letter": {key("down", "a", "KeyA", 65, 0), keyEvent{Type: "keyDown", Key: "a", Code: "KeyA", VirtualKey: 65, Text: "a", UnmodifiedText: "a"}},
		"shifted": {key("down", "A", "KeyA", 65, 8),
			keyEvent{Type: "keyDown", Modifiers: 8, Key: "A", Code: "KeyA", VirtualKey: 65, Text: "A", UnmodifiedText: "A"}},
		"release": {key("up", "a", "KeyA", 65, 0), keyEvent{Type: "keyUp", Key: "a", Code: "KeyA", VirtualKey: 65}},
		"enter":   {key("down", "Enter", "Enter", 13, 0), keyEvent{Type: "keyDown", Key: "Enter", Code: "Enter", VirtualKey: 13, Text: "\r", UnmodifiedText: "\r"}},
		"backspace": {key("down", "Backspace", "Backspace", 8, 0),
			keyEvent{Type: "rawKeyDown", Key: "Backspace", Code: "Backspace", VirtualKey: 8}},
		"arrow": {key("down", "ArrowLeft", "ArrowLeft", 37, 8), keyEvent{Type: "rawKeyDown", Modifiers: 8, Key: "ArrowLeft", Code: "ArrowLeft", VirtualKey: 37}},
		"tab":   {key("down", "Tab", "Tab", 9, 0), keyEvent{Type: "rawKeyDown", Key: "Tab", Code: "Tab", VirtualKey: 9}},
		"ctrl+a": {key("down", "a", "KeyA", 65, 2),
			keyEvent{Type: "rawKeyDown", Modifiers: 2, Key: "a", Code: "KeyA", VirtualKey: 65}},
		"cmd+a on a Mac": {key("down", "a", "KeyA", 65, 4),
			keyEvent{Type: "rawKeyDown", Modifiers: 2, Key: "a", Code: "KeyA", VirtualKey: 65}},
		"cmd itself": {key("down", "Meta", "MetaLeft", 91, 4), keyEvent{Type: "rawKeyDown", Modifiers: 2, Key: "Control", Code: "ControlLeft", VirtualKey: 17}},
		"alt+f":      {key("down", "f", "KeyF", 70, 1), keyEvent{Type: "rawKeyDown", Modifiers: 1, Key: "f", Code: "KeyF", VirtualKey: 70}},
		"option+a on a Mac": {key("down", "å", "KeyA", 65, 1),
			keyEvent{Type: "keyDown", Key: "å", Code: "KeyA", VirtualKey: 65, Text: "å", UnmodifiedText: "å"}},
		"altgr+q": {key("down", "@", "KeyQ", 81, 3), keyEvent{Type: "keyDown", Key: "@", Code: "KeyQ", VirtualKey: 81, Text: "@", UnmodifiedText: "@"}},
		"numpad": {key("down", "1", "Numpad1", 97, 0),
			keyEvent{Type: "keyDown", Key: "1", Code: "Numpad1", VirtualKey: 97, Text: "1", UnmodifiedText: "1", Location: 3, Keypad: true}},
	} {
		if got, ok := keyOf(c.in); !ok || got != c.want {
			t.Errorf("%s: %+v %v", name, got, ok)
		}
	}
	for _, in := range []browsers.ViewInput{key("down", "Process", "KeyA", 229, 0), key("down", "Unidentified", "", 0, 0), key("down", "Dead", "Quote", 222, 0),
		key("down", strings.Repeat("x", 40), "", 0, 0)} {
		if e, ok := keyOf(in); ok {
			t.Errorf("sent %+v", e)
		}
	}
}
