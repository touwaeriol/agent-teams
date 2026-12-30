package browserhub

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browsers/browserstest"
)

// The hub in front of a real Chromium (CHROME_BIN, or playwright's headless shell): what the fake
// cannot vouch for. Chromium runs as in production except for the container: every request goes to a
// proxy, which hands localhost to loopback.sock.

func chromeBinary(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("CHROME_BIN"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, pattern := range []string{"chromium-*/chrome-linux*/chrome", "chromium_headless_shell-*/chrome-*/chrome-headless-shell", "chromium_headless_shell-*/chrome-linux/headless_shell"} {
		if found, _ := filepath.Glob(filepath.Join(home, ".cache/ms-playwright", pattern)); len(found) > 0 {
			return found[len(found)-1]
		}
	}
	t.Skip("no Chromium: set CHROME_BIN or install playwright's")
	return ""
}

// realService is the fake service with one real Chromium behind every browser.
type realService struct {
	*browserstest.Fake
	dir, ws string
}

func (s *realService) CDP(ctx context.Context, id string) (*websocket.Conn, error) {
	if _, up := s.Running(id); !up {
		return nil, browsers.ErrNotRunning
	}
	ws, _, err := websocket.Dial(ctx, s.ws, nil)
	if err == nil {
		ws.SetReadLimit(browsers.MaxMessage)
	}
	return ws, err
}

func (s *realService) Upload(_ context.Context, _, name string, r io.Reader) (string, error) {
	f, err := os.Create(filepath.Join(s.dir, "up-"+name))
	if err != nil {
		return "", err
	}
	defer f.Close()
	_, err = io.Copy(f, r)
	return f.Name(), err
}

func (s *realService) Download(_ context.Context, _, guid string) (io.ReadCloser, error) {
	return os.Open(filepath.Join(s.dir, "down", guid))
}

func (s *realService) DeleteDownload(_ context.Context, _, guid string) error {
	return os.Remove(filepath.Join(s.dir, "down", guid))
}

var devtools = regexp.MustCompile(`ws://\S+`)

func startChrome(t *testing.T, bin, dir string, proxy *testProxy) string {
	t.Helper()
	cmd := exec.Command(bin, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+filepath.Join(dir, "profile"),
		"--proxy-server="+proxy.url, "--proxy-bypass-list=<-loopback>", "--no-first-run", "--disable-gpu", "about:blank")
	cmd.Env = append(os.Environ(), "TMPDIR="+dir)
	out, err := cmd.StderrPipe()
	ok(t, err)
	ok(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	found := make(chan string, 1)
	go func() {
		for sc := bufio.NewScanner(out); sc.Scan(); {
			if m := devtools.FindString(sc.Text()); m != "" {
				found <- m
			}
		}
	}()
	select {
	case ws := <-found:
		return ws
	case <-time.After(20 * time.Second):
		t.Fatal("Chromium did not start")
		return ""
	}
}

// testProxy is the egress proxy of the browser service, as far as the hub sees it: localhost goes to
// loopback.sock with the browser's id, evil.test to a site on this machine.
type testProxy struct {
	url    string
	id     string
	sock   string
	public string
}

func newTestProxy(t *testing.T, sock, public string) *testProxy {
	p := &testProxy{sock: sock, public: public}
	local := &http.Transport{
		Proxy:       http.ProxyURL(&url.URL{Scheme: "http", Host: "console"}),
		DialContext: func(context.Context, string, string) (net.Conn, error) { return net.Dial("unix", sock) },
	}
	rp := &httputil.ReverseProxy{Transport: local, Rewrite: func(r *httputil.ProxyRequest) {
		r.Out.Host = r.Out.URL.Host
		r.Out.Header.Set(headerBrowser, p.id)
	}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.URL.Hostname()
		switch {
		case r.Method == http.MethodConnect:
			p.connect(w, r)
		case bareLocal(host) || labelOf(host) != "":
			rp.ServeHTTP(w, r)
		case host == "evil.test":
			out, _ := http.NewRequest(r.Method, public+r.URL.RequestURI(), nil)
			resp, err := http.DefaultTransport.RoundTrip(out)
			if err != nil {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
			_, _ = io.Copy(w, resp.Body)
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	p.url = srv.URL
	return p
}

func (p *testProxy) connect(w http.ResponseWriter, r *http.Request) {
	up, err := net.Dial("unix", p.sock)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer up.Close()
	_, _ = fmt.Fprintf(up, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n%s: %s\r\n\r\n", r.Host, r.Host, headerBrowser, p.id)
	c, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer c.Close()
	go func() { _, _ = io.Copy(up, rw); _ = up.Close() }()
	_, _ = io.Copy(c, up)
}

// nodeApp is a web app on a node's localhost: a page, an API on another port and a WebSocket.
func nodeApp(t *testing.T, name string) string {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "who", Value: name, Domain: "localhost"})
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(w, `<title>%s</title><p id=host>%s</p><p id=cookie>%s</p><input type=file id=f>
			<a id=pop target=_blank rel=noopener href=/popup>p</a><a id=dl href=/file>d</a>`, name, r.Host, r.Header.Get("Cookie"))
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && o != "http://localhost:3000" {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", "http://localhost:3000")
		w.Header().Set("Access-Control-Allow-Headers", "x-test")
		_, _ = io.WriteString(w, "api of "+name)
	})
	mux.HandleFunc("/back", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://localhost:3000/landed", http.StatusFound)
	})
	mux.HandleFunc("/file", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", "attachment; filename=report.txt")
		_, _ = io.WriteString(w, strings.Repeat("0123456789", 100_000))
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "http://localhost:3000" {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		_ = ws.Write(r.Context(), websocket.MessageText, []byte("ws of "+name))
		_, _, _ = ws.Read(r.Context())
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	return strings.TrimPrefix(srv.URL, "http://")
}

func (a *agent) eval(session, js string) string {
	a.t.Helper()
	var out struct {
		Result struct{ Value any }
	}
	a.must(session, "Runtime.evaluate", args{"expression": js, "awaitPromise": true, "returnByValue": true, "userGesture": true}, &out)
	return fmt.Sprint(out.Result.Value)
}

// show waits until the page's script gives want.
func (a *agent) shows(session, js, want string) {
	a.t.Helper()
	got := ""
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got = a.eval(session, js); got == want {
			return
		}
	}
	a.t.Fatalf("%s = %q, want %q", js, got, want)
}

func realWorld(t *testing.T) (*world, *testProxy, string) {
	t.Helper()
	bin := chromeBinary(t)
	dir, err := os.MkdirTemp("", "hub") // short: unix socket paths are
	ok(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<title>evil</title>")
	}))
	t.Cleanup(public.Close)
	proxy := newTestProxy(t, filepath.Join(dir, browsers.LoopbackSocket), public.URL)
	svc := &realService{dir: dir, ws: startChrome(t, bin, dir, proxy)}
	w := newWorld(t, func(d *Deps) {
		svc.Fake = d.Service.(*browserstest.Fake)
		d.Service, d.Cfg.Dir, d.Cfg.DownloadDir = svc, dir, filepath.Join(dir, "down")
	})
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	proxy.id = b.ID
	one, two := nodeApp(t, "one"), nodeApp(t, "two")
	w.mu.Lock()
	w.ports["n1"] = map[int]string{3000: one, 8080: one, 80: one}
	w.ports["n2"] = map[int]string{3000: two, 8080: two, 80: two}
	w.mu.Unlock()
	return w, proxy, b.ID
}

const title = "document.title"

// TestChromeLocalhost: two employees on two machines open localhost:3000 side by side; each gets its
// own, with its own cookies, API, WebSocket and redirects, and no other site can reach either.
func TestChromeLocalhost(t *testing.T) {
	w, _, id := realWorld(t)
	a1, a2 := w.agent("s1"), w.agent("s2")
	_, p1 := a1.open("http://localhost:3000/")
	_, p2 := a2.open("http://localhost:3000/")
	a1.shows(p1, title, "one")
	a2.shows(p2, title, "two")
	a1.shows(p1, "document.getElementById('host').textContent", "localhost:3000")
	for a, p := range map[*agent]string{a1: p1, a2: p2} {
		a.must(p, "Page.enable", nil, nil)
		a.must(p, "Page.reload", nil, nil)
	}
	a1.shows(p1, "document.getElementById('cookie')?.textContent", "who=one")
	a2.shows(p2, "document.getElementById('cookie')?.textContent", "who=two")

	api := `fetch("http://localhost:8080/api",{headers:{"x-test":"1"}}).then(r=>r.text(),e=>"failed: "+e)`
	a1.shows(p1, api, "api of one")
	a2.shows(p2, api, "api of two")
	ws := `new Promise(ok=>{const s=new WebSocket("ws://localhost:8080/ws");s.onmessage=e=>ok(e.data);s.onerror=()=>ok("failed")})`
	a1.shows(p1, ws, "ws of one")
	a2.shows(p2, ws, "ws of two")
	a1.eval(p1, `location.href="http://localhost:3000/back"`)
	a1.shows(p1, "location.pathname+' '+location.hostname", "/landed "+HostLabel("n1")+localSuffix)

	w.mu.Lock()
	before := w.dials
	w.mu.Unlock()
	for range 20 {
		a1.eval(p1, `fetch("/api").then(r=>r.text())`)
	}
	w.mu.Lock()
	after := w.dials
	w.mu.Unlock()
	if after-before > 5 {
		t.Errorf("%d connections for 20 requests one after the other", after-before)
	}

	_, evil := a1.open("http://evil.test/")
	a1.shows(evil, title, "evil")
	for _, host := range []string{"localhost", HostLabel("n1") + localSuffix, HostLabel("n2") + localSuffix} {
		a1.shows(evil, `fetch("http://`+host+`:8080/api",{mode:"no-cors"}).then(async r=>r.type+(await r.text()),()=>"blocked").then(x=>x=="opaque"?"opaque":x)`, blockedOrOpaque(a1, evil, host))
		a1.shows(evil, `new Promise(ok=>{const s=new WebSocket("ws://`+host+`:8080/ws");s.onopen=()=>ok("open");s.onerror=()=>ok("failed")})`, "failed")
	}
	// Another's machine by name: s1's page may not, and a machine nobody uses does not exist.
	_, there := a1.open("http://" + HostLabel("m1") + localSuffix + ":3000/")
	a1.shows(there, "document.body.innerText.includes('no employee on that machine')", "true")

	// A link from outside is let in (a sign-in coming back).
	a1.eval(evil, `location.href="http://localhost:3000/landed?code=1"`)
	a1.shows(evil, title, "one")
	_ = id
}

// blockedOrOpaque: a no-cors request that the console refuses still ends in an opaque answer; what
// counts is that it never reached the node.
func blockedOrOpaque(a *agent, session, host string) string {
	return a.eval(session, `fetch("http://`+host+`:8080/api",{mode:"no-cors"}).then(r=>r.type,()=>"blocked")`)
}

// TestChromeTabs: popups, isolation, files both ways and a broken connection, with a real Chromium.
func TestChromeTabs(t *testing.T) {
	w, _, id := realWorld(t)
	a1, a2 := w.agent("s1"), w.agent("s2")
	auto := args{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}
	a2.must("", "Target.setAutoAttach", auto, nil)
	a2.must("", "Target.setDiscoverTargets", args{"discover": true}, nil)
	mine, p1 := a1.open("http://localhost:3000/")
	a1.shows(p1, title, "one") // s2's debugger did not hold it up
	var created struct{ TargetID string }
	a2.must("", "Target.createTarget", args{"url": "http://localhost:3000/"}, &created)
	theirs, p2 := created.TargetID, ""
	for _, m := range a2.events(func(m message) bool { return m.Method == "Target.attachedToTarget" }) {
		var p targetEvent
		ok(t, json.Unmarshal(m.Params, &p))
		if p2 = p.SessionID; p.TargetInfo.TargetID != theirs || !p.WaitingForDebugger {
			t.Fatalf("attached to %+v", p)
		}
	}
	a2.must(p2, "Runtime.runIfWaitingForDebugger", nil, nil)
	a2.shows(p2, title, "two")

	a1.eval(p1, "document.getElementById('pop').click()")
	popup := ""
	eventually(t, "the popup", func() bool {
		for _, x := range a1.targets() {
			if x != mine {
				popup = x
			}
		}
		return popup != ""
	})
	a1.shows(a1.attach(popup), title, "one")
	if got := a2.targets(); len(got) != 1 || got[0] != theirs || a2.heard(mine) || a2.heard(popup) {
		t.Fatalf("s2 sees %v", got)
	}
	a2.refused("", "Target.closeTarget", args{"targetId": popup}, noTarget)
	a2.refused(p2, "Target.closeTarget", args{"targetId": mine}, noTarget)
	for _, x := range func() []string {
		var o struct{ TargetInfos []targetInfo }
		a2.must(p2, "Target.getTargets", nil, &o)
		ids := []string{}
		for _, i := range o.TargetInfos {
			ids = append(ids, i.TargetID)
		}
		return ids
	}() {
		if x != theirs {
			t.Fatalf("a page's session shows %s", x)
		}
	}

	file, err := w.hub.Upload(w.ctx, w.access("s1"), "a.txt", strings.NewReader("from the node"))
	ok(t, err)
	var doc struct{ Root struct{ NodeID int } }
	a1.must(p1, "DOM.getDocument", nil, &doc)
	var node struct{ NodeID int }
	a1.must(p1, "DOM.querySelector", args{"nodeId": doc.Root.NodeID, "selector": "#f"}, &node)
	a1.refused(p1, "DOM.setFileInputFiles", args{"nodeId": node.NodeID, "files": []string{"/etc/hostname"}}, noUpload)
	a1.must(p1, "DOM.setFileInputFiles", args{"nodeId": node.NodeID, "files": []string{file.Path}}, nil)
	a1.shows(p1, "document.getElementById('f').files[0].text()", "from the node")

	a1.must("", "Browser.setDownloadBehavior", args{"behavior": "allow", "downloadPath": "/home/me", "eventsEnabled": true}, nil)
	a2.close() // a connection that goes must not reset the download setting
	a1.eval(p1, "document.getElementById('dl').click()")
	guid := ""
	eventually(t, "the download", func() bool {
		for _, m := range a1.events(func(m message) bool { return m.Method == "Browser.downloadProgress" }) {
			var p struct{ GUID, State string }
			_ = json.Unmarshal(m.Params, &p)
			if p.State == "completed" {
				guid = p.GUID
			}
		}
		return guid != ""
	})
	r, err := w.hub.Download(w.ctx, w.access("s1"), guid)
	ok(t, err)
	data, err := io.ReadAll(r)
	ok(t, err)
	ok(t, r.Close())
	if len(data) != 1_000_000 {
		t.Fatalf("downloaded %d bytes", len(data))
	}

	page, err := w.hub.Attach(w.ctx, id, mine) // behind the popup, and still painting
	ok(t, err)
	ok(t, page.Call(w.ctx, "Page.startScreencast", args{"format": "jpeg", "everyNthFrame": 1}, nil))
	a1.eval(p1, "void setInterval(()=>{document.body.style.background='#'+Math.random().toString(16).slice(2,8)},50)")
	for frames := 0; frames < 5; {
		select {
		case e := <-page.Events():
			if e.Method == "Page.screencastFrame" {
				var f struct{ SessionID int }
				_ = json.Unmarshal(e.Params, &f)
				ok(t, page.Call(w.ctx, "Page.screencastFrameAck", args{"sessionId": f.SessionID}, nil))
				frames++
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("a tab in the background stopped after %d frames", frames)
		}
	}
	page.Close()

	a1.close()
	a1 = w.agent("s1") // the daemon connects again
	if got := a1.targets(); len(got) != 2 {
		t.Fatalf("tabs after a reconnection: %v", got)
	}
	a1.shows(a1.attach(mine), title, "one")
	w.hub.running(id).cdp.close() // the console's own connection breaks
	eventually(t, "the console to be back", func() bool { l := w.hub.running(id); return l != nil && l.owns("s1", mine) })
	a1 = w.agent("s1")
	p1 = a1.attach(mine)
	a1.eval(p1, `location.href="http://localhost:3000/again"`)
	a1.shows(p1, "location.pathname", "/again")
}
