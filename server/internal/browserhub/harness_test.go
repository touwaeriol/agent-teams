package browserhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browsers/browserstest"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/fanout"
	"github.com/touwaeriol/agent-teams/server/internal/kv"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// world is a hub with a database, a fake browser service and two nodes: user u1 has project p1 with
// the tasks c1 (session s1 on node n1) and c2 (s2 on n2), user u2 project p2 with task d1 (x1 on m1).
type world struct {
	t    *testing.T
	ctx  context.Context
	db   *store.Store
	core *core.Store
	hub  *Hub
	svc  *browserstest.Fake
	srv  *httptest.Server
	kv   *kv.Memory
	log  *logBuffer

	mu    sync.Mutex
	ports map[string]map[int]string // node → localhost port → address
	keys  map[string]string         // session → key
	dials int
	stale map[string]bool // nodes whose token was rotated

	methods map[string]bool // what real clients sent ("page DOM.enable")
}

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *logBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

const fixtureSQL = `
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'p'), ('p2', 'u2', 'p');
INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'one', 'h1'), ('n2', 'u1', 'two', 'h2'), ('m1', 'u2', 'm', 'h3');
INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('k1', 'u1', 't', 'p1', 'coordinator'),
  ('c1', 'u1', 't', 'p1', 'thread'), ('c2', 'u1', 't', 'p1', 'thread'), ('d1', 'u2', 't', 'p2', 'thread');
INSERT INTO at_threads (id, project_id, user_id, no, title, status) VALUES
  ('c1', 'p1', 'u1', 1, 't', 'running'), ('c2', 'p1', 'u1', 2, 't', 'running'), ('d1', 'p2', 'u2', 1, 't', 'running');
INSERT INTO at_employees (id, project_id, thread_id, name, tier, role, runtime) VALUES
  ('e1', 'p1', 'c1', 'lead', 'lead', 'lead', 'claude'), ('e2', 'p1', 'c2', 'lead', 'lead', 'lead', 'claude'), ('ex', 'p2', 'd1', 'lead', 'lead', 'lead', 'claude');
INSERT INTO at_agent_sessions (id, employee_id, thread_id, node_id, runtime, cwd, state, open_gen) VALUES
  ('s1', 'e1', 'c1', 'n1', 'claude', '/w', 'active', 1), ('s2', 'e2', 'c2', 'n2', 'claude', '/w', 'active', 1), ('x1', 'ex', 'd1', 'm1', 'claude', '/w', 'active', 1);`

func newWorld(t *testing.T, tune func(*Deps)) *world {
	t.Helper()
	dbURL := testdb.Migrated(t)
	testdb.Exec(t, dbURL, fixtureSQL)
	ctx, cancel := context.WithCancel(context.Background())
	db, err := store.Open(ctx, dbURL)
	ok(t, err)
	vault, err := credvault.New("test-key")
	ok(t, err)
	logs := &logBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	fan := fanout.New(nil, log)
	w := &world{t: t, ctx: ctx, db: db, core: core.New(db.Pool, fan), svc: &browserstest.Fake{}, kv: kv.NewMemory(), log: logs,
		ports: map[string]map[int]string{}, keys: map[string]string{}, stale: map[string]bool{}}
	d := Deps{Store: db, KV: w.kv, Vault: vault, Service: w.svc, Nodes: w, Fan: fan, Log: log,
		Cfg: Config{Reconnect: 20 * time.Millisecond, ReadyWait: 5 * time.Second, DialWait: 3 * time.Second}}
	if tune != nil {
		tune(&d)
	}
	w.hub = New(d)
	stopped := make(chan struct{})
	go func() { w.hub.Run(ctx); close(stopped) }()
	w.srv = httptest.NewServer(w.routes())
	t.Cleanup(func() {
		w.srv.CloseClientConnections()
		cancel()
		<-stopped
		w.srv.Close()
		db.Close()
		if t.Failed() {
			t.Logf("log:\n%s", logs)
		}
	})
	eventually(t, "the service to be seen", func() bool { return w.hub.Available(ctx) || w.svc.Down != nil })
	return w
}

// routes are the daemon's, as orchapi mounts them.
func (w *world) routes() http.Handler {
	mux := http.NewServeMux()
	keyed := func(h func(http.ResponseWriter, *http.Request, Access)) http.HandlerFunc {
		return func(rw http.ResponseWriter, r *http.Request) {
			a, err := w.hub.Open(r.Context(), strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			if err != nil {
				Refuse(rw, err)
				return
			}
			h(rw, r, a)
		}
	}
	mux.HandleFunc("GET /cdp", keyed(w.hub.ServeCDP))
	mux.HandleFunc("GET /streams/{id}", keyed(func(rw http.ResponseWriter, r *http.Request, a Access) {
		w.hub.ServeStream(rw, r, a, r.PathValue("id"))
	}))
	return mux
}

// DialBrowser is the node: it connects the port it has under that number and opens the stream.
func (w *world) DialBrowser(_ context.Context, nodeID string, d protocol.BrowserDial) error {
	w.mu.Lock()
	w.dials++
	addr, key := w.ports[nodeID][d.Port], w.keys[string(d.SessionID)]
	w.mu.Unlock()
	go func() {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			w.hub.DialFailed(nodeID, &protocol.BrowserDialResult{StreamID: d.StreamID, SessionID: d.SessionID, Error: protocol.BrowserDialResultErrorRefused})
			return
		}
		ws, _, err := websocket.Dial(w.ctx, w.url("/streams/"+string(d.StreamID)), bearer(key))
		if err != nil {
			_ = c.Close()
			return
		}
		ws.SetReadLimit(-1)
		nc := websocket.NetConn(w.ctx, ws, websocket.MessageBinary)
		go func() { _, _ = io.Copy(nc, c); _ = nc.Close(); _ = c.Close() }()
		_, _ = io.Copy(c, nc)
		_ = c.Close()
	}()
	return nil
}

func (w *world) TokenStillValid(_ context.Context, nodeID, _ string) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.stale[nodeID], nil
}

func (w *world) url(path string) string { return "ws" + strings.TrimPrefix(w.srv.URL, "http") + path }

func bearer(key string) *websocket.DialOptions {
	return &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + key}}, CompressionMode: websocket.CompressionDisabled}
}

var nodesOf = map[string]string{"s1": "n1", "s2": "n2", "x1": "m1"}

func (w *world) key(session string) string {
	w.t.Helper()
	k, err := w.hub.IssueKey(w.ctx, nodesOf[session], "h", session, 1)
	ok(w.t, err)
	w.mu.Lock()
	w.keys[session] = k.Key
	w.mu.Unlock()
	return k.Key
}

func (w *world) access(session string) Access {
	w.t.Helper()
	a, err := w.hub.Open(w.ctx, w.key(session))
	ok(w.t, err)
	return a
}

// agent is an employee's CDP client.
type agent struct {
	t *testing.T
	*cdpClient
	ctx context.Context
	mu  sync.Mutex
	got []message
}

func (w *world) agent(session string) *agent {
	w.t.Helper()
	ws, _, err := websocket.Dial(w.ctx, w.url("/cdp"), bearer(w.key(session)))
	ok(w.t, err)
	ws.SetReadLimit(browsers.MaxMessage)
	a := &agent{t: w.t, cdpClient: newCDPClient(ws), ctx: w.ctx}
	go a.read(func(m message) { a.mu.Lock(); a.got = append(a.got, m); a.mu.Unlock() })
	w.t.Cleanup(a.close)
	return a
}

func (a *agent) try(session, method string, params, out any) error {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	return a.call(ctx, session, method, params, out)
}

func (a *agent) must(session, method string, params, out any) {
	a.t.Helper()
	if err := a.try(session, method, params, out); err != nil {
		a.t.Fatalf("%s: %v", method, err)
	}
}

func (a *agent) refused(session, method string, params any, why string) {
	a.t.Helper()
	var e *cdpError
	if err := a.try(session, method, params, nil); !errors.As(err, &e) || !strings.Contains(e.Message, why) {
		a.t.Fatalf("%s: %v, want a refusal with %q", method, err, why)
	}
}

type args = map[string]any

// open opens a tab and attaches to it.
func (a *agent) open(url string) (target, session string) {
	a.t.Helper()
	var t struct{ TargetID string }
	a.must("", "Target.createTarget", args{"url": url}, &t)
	return t.TargetID, a.attach(t.TargetID)
}

func (a *agent) attach(target string) string {
	a.t.Helper()
	var s struct{ SessionID string }
	a.must("", "Target.attachToTarget", args{"targetId": target, "flatten": true}, &s)
	return s.SessionID
}

func (a *agent) targets() []string {
	a.t.Helper()
	var out struct{ TargetInfos []targetInfo }
	a.must("", "Target.getTargets", nil, &out)
	ids := []string{}
	for _, t := range out.TargetInfos {
		ids = append(ids, t.TargetID)
	}
	return ids
}

func (a *agent) events(match func(message) bool) []message {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []message
	for _, m := range a.got {
		if match(m) {
			out = append(out, m)
		}
	}
	return out
}

func (a *agent) heard(needle string) bool {
	return len(a.events(func(m message) bool { return strings.Contains(string(asJSON(m)), needle) })) > 0
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	_, err := store.Exec(w.ctx, w.db.Pool, sql, args...)
	ok(w.t, err)
}

func (w *world) browser(id string) browsers.Browser {
	w.t.Helper()
	b, err := browsers.ByID(w.ctx, w.db.Pool, id)
	ok(w.t, err)
	return b
}

func (w *world) create(kind browsers.Kind, conversation string) browsers.Browser {
	w.t.Helper()
	b := browsers.Browser{UserID: "u1", ProjectID: "p1", Kind: kind, Name: "b"}
	if conversation != "" {
		b.ConversationID, b.ThreadID = &conversation, &conversation
	}
	b, err := browsers.Create(w.ctx, w.db.Pool, nil, b)
	ok(w.t, err)
	return b
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func is(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	ok(t, err)
	return u
}

// ---- a Chrome of map entries ----

// fakeChrome speaks as much CDP as the hub relies on: targets shared by its connections, sessions of
// each connection's own, and the event of a new target before the answer that names it.
type fakeChrome struct {
	srv *httptest.Server

	mu      sync.Mutex
	n       int
	targets map[string]*targetInfo
	conns   map[*fakeConn]bool
	seen    []message // commands, all connections
	jar     []cookie
	hold    map[string]chan struct{} // method → answers wait for it
}

type fakeConn struct {
	c        *fakeChrome
	ws       *websocket.Conn
	discover bool
	auto     bool
	sessions map[string]string
}

func newFakeChrome(t *testing.T) *fakeChrome {
	c := &fakeChrome{targets: map[string]*targetInfo{}, conns: map[*fakeConn]bool{}, hold: map[string]chan struct{}{}}
	c.targets["blank"] = &targetInfo{TargetID: "blank", Type: "page", URL: "about:blank"}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json/version" {
			_, _ = io.WriteString(w, `{"webSocketDebuggerUrl":"ws://`+r.Host+`/devtools/browser/x"}`)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		f := &fakeConn{c: c, ws: ws, sessions: map[string]string{}}
		c.mu.Lock()
		c.conns[f] = true
		c.mu.Unlock()
		f.serve()
	}))
	t.Cleanup(func() { c.crash(); c.srv.Close() })
	return c
}

func (c *fakeChrome) dial(ctx context.Context, _ string) (*websocket.Conn, error) {
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(c.srv.URL, "http"), nil)
	if err == nil {
		ws.SetReadLimit(browsers.MaxMessage)
	}
	return ws, err
}

// crash breaks every connection.
func (c *fakeChrome) crash() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for f := range c.conns {
		_ = f.ws.CloseNow()
	}
	c.conns = map[*fakeConn]bool{}
}

func (f *fakeConn) serve() {
	defer func() { f.c.mu.Lock(); delete(f.c.conns, f); f.c.mu.Unlock() }()
	for {
		_, raw, err := f.ws.Read(context.Background())
		if err != nil {
			return
		}
		var m message
		_ = json.Unmarshal(raw, &m)
		f.c.mu.Lock()
		f.c.seen = append(f.c.seen, m)
		gate := f.c.hold[m.Method]
		f.c.mu.Unlock()
		if gate != nil {
			go func() { <-gate; f.answer(m) }()
			continue
		}
		f.answer(m)
	}
}

func (f *fakeConn) answer(m message) {
	f.c.mu.Lock()
	defer f.c.mu.Unlock()
	f.emit(message{ID: m.ID, SessionID: m.SessionID, Result: asJSON(f.run(m))})
}

func (f *fakeConn) emit(m message) { _ = writeMessage(f.ws, m) }

func (f *fakeConn) run(m message) any {
	c := f.c
	var p struct {
		URL, TargetID, SessionID string
		Discover, AutoAttach     bool
		Name, Domain             string
	}
	_ = json.Unmarshal(m.Params, &p)
	switch m.Method {
	case "Target.setDiscoverTargets":
		f.discover = p.Discover
		for _, t := range c.targets {
			f.emit(event("Target.targetCreated", args{"targetInfo": t}))
		}
	case "Target.setAutoAttach":
		if m.SessionID == "" {
			f.auto = p.AutoAttach
			for id := range c.targets {
				f.attach(id, false)
			}
		}
	case "Target.getTargets":
		out := []*targetInfo{}
		for _, t := range c.targets {
			out = append(out, t)
		}
		return args{"targetInfos": out}
	case "Target.createTarget":
		return args{"targetId": c.create(p.URL, "")}
	case "Target.attachToTarget":
		return args{"sessionId": f.attach(p.TargetID, false)}
	case "Target.detachFromTarget":
		delete(f.sessions, p.SessionID)
		f.emit(event("Target.detachedFromTarget", args{"sessionId": p.SessionID}))
	case "Target.closeTarget":
		c.destroy(p.TargetID)
		return args{"success": true}
	case "Page.navigate":
		t := c.targets[f.sessions[m.SessionID]]
		t.URL, t.Title = p.URL, "at "+p.URL
		c.all(func(o *fakeConn) { o.emit(event("Target.targetInfoChanged", args{"targetInfo": t})) })
	case "Browser.getVersion":
		return args{"product": "FakeChrome/1"}
	case "Browser.getWindowForTarget":
		return args{"windowId": 7}
	case "Storage.getCookies":
		return args{"cookies": c.jar}
	case "Network.deleteCookies":
		kept := c.jar[:0:0]
		for _, k := range c.jar {
			if k.Name != p.Name || k.Domain != p.Domain {
				kept = append(kept, k)
			}
		}
		c.jar = kept
	}
	return args{}
}

func event(method string, params any) message { return message{Method: method, Params: asJSON(params)} }

func (c *fakeChrome) all(fn func(*fakeConn)) {
	for f := range c.conns {
		fn(f)
	}
}

// create makes a target; the events go out before create returns, as Chrome does.
func (c *fakeChrome) create(url, opener string) string {
	c.n++
	t := &targetInfo{TargetID: "T" + string(rune('A'+c.n)), Type: "page", URL: url, OpenerID: opener}
	c.targets[t.TargetID] = t
	c.all(func(f *fakeConn) {
		if f.discover {
			f.emit(event("Target.targetCreated", args{"targetInfo": t}))
		}
		if f.auto {
			f.attach(t.TargetID, true)
		}
	})
	return t.TargetID
}

func (c *fakeChrome) destroy(id string) {
	delete(c.targets, id)
	c.all(func(f *fakeConn) { f.emit(event("Target.targetDestroyed", args{"targetId": id})) })
}

func (f *fakeConn) attach(target string, waiting bool) string {
	f.c.n++
	s := "S" + target + string(rune('a'+f.c.n%26)) + string(rune('a'+f.c.n/26%26))
	f.sessions[s] = target
	f.emit(event("Target.attachedToTarget", args{"sessionId": s, "targetInfo": f.c.targets[target], "waitingForDebugger": waiting}))
	return s
}

func (c *fakeChrome) popup(opener, url string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.create(url, opener)
}

func (c *fakeChrome) sent(method string) []message {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []message
	for _, m := range c.seen {
		if m.Method == method {
			out = append(out, m)
		}
	}
	return out
}
