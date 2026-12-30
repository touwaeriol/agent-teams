package browserhub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browsers/browserstest"
)

// daemon is a node's local CDP address (node/src/browser): it joins agent-browser to the hub with the
// session's key and sends the files a page is given ahead.
func (w *world) daemon(session string) (address string) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		down, err := websocket.Accept(rw, r, nil)
		if err != nil {
			return
		}
		defer down.CloseNow()
		up, _, err := websocket.Dial(w.ctx, w.url("/cdp"), bearer(w.key(session)))
		if err != nil {
			return
		}
		defer up.CloseNow()
		down.SetReadLimit(browsers.MaxMessage)
		up.SetReadLimit(browsers.MaxMessage)
		go func() {
			defer down.CloseNow()
			for {
				_, raw, err := up.Read(w.ctx)
				if err != nil || down.Write(w.ctx, websocket.MessageText, raw) != nil {
					return
				}
			}
		}()
		for {
			_, raw, err := down.Read(w.ctx)
			w.record(raw)
			if err != nil || up.Write(w.ctx, websocket.MessageText, w.sendFiles(session, raw)) != nil {
				return
			}
		}
	}))
	w.t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/secret/devtools/browser/" + session
}

// record notes which methods a real client sends: the evidence behind the rules (docs/v2/browser.md §8).
func (w *world) record(raw []byte) {
	var m message
	if json.Unmarshal(raw, &m) != nil || m.Method == "" {
		return
	}
	on := "browser"
	if m.SessionID != "" {
		on = "page"
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.methods == nil {
		w.methods = map[string]bool{}
	}
	w.methods[on+" "+m.Method] = true
}

func (w *world) sendFiles(session string, raw []byte) []byte {
	var m message
	if json.Unmarshal(raw, &m) != nil || m.Method != "DOM.setFileInputFiles" {
		return raw
	}
	var p map[string]any
	_ = json.Unmarshal(m.Params, &p)
	files, _ := p["files"].([]any)
	for i, f := range files {
		r, err := os.Open(f.(string))
		if err != nil {
			return raw
		}
		up, err := w.hub.Upload(w.ctx, w.access(session), filepath.Base(f.(string)), r)
		_ = r.Close()
		if err != nil {
			return raw
		}
		files[i] = up.Path
	}
	m.Params = asJSON(p)
	return asJSON(m)
}

// tool is the employees' tool itself (AGENT_BROWSER_BIN) in one session's shell.
type tool struct {
	w             *world
	bin, home     string
	session, addr string
}

func (w *world) tool(home, session string) tool {
	w.t.Helper()
	bin := os.Getenv("AGENT_BROWSER_BIN")
	if bin == "" {
		w.t.Skip("AGENT_BROWSER_BIN not set")
	}
	x := tool{w, bin, home, session, w.daemon(session)}
	w.t.Cleanup(func() { _, _ = x.try("close") })
	return x
}

func (x tool) try(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(x.w.ctx, 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, x.bin, args...)
	cmd.Env = append(os.Environ(), "HOME="+x.home, "AGENT_BROWSER_SOCKET_DIR="+x.home, "AGENT_BROWSER_CDP="+x.addr,
		"AGENT_BROWSER_SESSION="+x.session, "AGENT_BROWSER_NO_VERSION_CHECK=1", "NO_PROXY=127.0.0.1,localhost")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (x tool) run(want string, args ...string) {
	x.w.t.Helper()
	out, err := x.try(args...)
	if err != nil || !strings.Contains(out, want) {
		x.w.t.Errorf("%s %v: %v\n%s\nwant %q", x.session, args, err, out, want)
	}
}

func toolHome(t *testing.T) string {
	t.Helper()
	home, err := os.MkdirTemp("", "ab")
	ok(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	return home
}

// noRefusals: whatever the tool sent had to be allowed.
func noRefusals(w *world) {
	w.t.Helper()
	for _, l := range strings.Split(w.log.String(), "\n") {
		if strings.Contains(l, "command refused") {
			w.t.Errorf("agent-browser needs a command the relay refuses: %s", l)
		}
	}
}

// TestAgentBrowser runs the tool against the hub and a real Chromium.
func TestAgentBrowser(t *testing.T) {
	w, id := realWorld(t)
	home := toolHome(t)
	one, two := w.tool(home, "s1").run, w.tool(home, "s2").run
	var both sync.WaitGroup
	for name, run := range map[string]func(string, ...string){"one": one, "two": two} {
		both.Go(func() {
			run("", "open", "http://localhost:3000/")
			run(name, "get", "title")
			run("localhost:3000", "read")
			run("", "snapshot", "-i")
			run("", "screenshot", filepath.Join(home, name+".png"))
			run("api of "+name, "eval", `fetch("http://localhost:8080/api").then(r=>r.text())`)
			run(HostLabel(nodesOf[map[string]string{"one": "s1", "two": "s2"}[name]]), "tab", "list")
		})
	}
	both.Wait()
	if t.Failed() {
		return
	}
	file := filepath.Join(home, "note.txt")
	ok(t, os.WriteFile(file, []byte("from the node"), 0o600))
	one("", "upload", "#f", file)
	one("from the node", "eval", `document.getElementById("f").files[0].text()`)
	one("", "click", "#pop")
	one("popup", "tab", "list")
	two("two", "get", "title")

	// The tool closes; the tabs stay, and its next command finds them.
	one("", "close")
	one("one", "get", "title")
	pages, err := w.hub.Pages(w.ctx, id)
	if err != nil || len(pages) < 3 {
		t.Fatalf("pages %v %v", pages, err)
	}
	w.hub.running(id).cdp.close() // the console lost the browser for a moment
	eventually(t, "the console to be back", func() bool { return w.hub.running(id) != nil })
	two("two", "get", "title")
	noRefusals(w)
}

// TestAgentBrowserTabs: without a pinned tab every session still keeps to its own, and finds its way
// after its tab, its browser or the choice of one went away.
func TestAgentBrowserTabs(t *testing.T) {
	w, id := realWorld(t)
	home := toolHome(t)
	one, two := w.tool(home, "s1"), w.tool(home, "s2")
	tabsOf := func(session string) []browsers.Tab {
		t.Helper()
		tabs, err := browsers.TabsOfSession(w.ctx, w.db.Pool, session)
		ok(t, err)
		return tabs
	}
	var both sync.WaitGroup
	for _, x := range []tool{one, two} {
		both.Go(func() { x.run("", "open", "http://localhost:3000/") })
	}
	both.Wait()
	mine, err := w.hub.OpenTab(w.ctx, browsers.Tab{BrowserID: id, ConversationID: "c1"}, "http://evil.test/user")
	ok(t, err)
	for range 3 {
		for x, name := range map[tool]string{one: "one", two: "two"} {
			both.Go(func() {
				x.run("", "open", "http://localhost:3000/again")
				x.run(name, "get", "title")
			})
		}
		both.Wait()
	}
	pages, err := w.hub.Pages(w.ctx, id)
	if err != nil || len(pages) != 3 || pages[mine.TargetID].URL != "http://evil.test/user" || len(tabsOf("s1")) != 1 || len(tabsOf("s2")) != 1 {
		t.Fatalf("one tab each and the user's: %v %v", pages, err)
	}

	t.Run("the user closes its tab", func(t *testing.T) {
		ok(t, w.hub.CloseTab(w.ctx, id, tabsOf("s1")[0].TargetID))
		out, err := one.try("get", "title")
		t.Logf("get title: %v %s", err, out)
		one.run("", "open", "http://localhost:3000/")
		one.run("one", "get", "title")
		two.run("two", "get", "title")
	})
	t.Run("use_browser", func(t *testing.T) {
		other := w.create(browsers.KindIncognito, "c1")
		ok(t, w.hub.UseBrowser(w.ctx, "s1", other))
		out, err := one.try("get", "url")
		t.Logf("get url: %v %s", err, out)
		one.run("", "open", "http://localhost:3000/")
		one.run("one", "get", "title")
		if pages, err := w.hub.Pages(w.ctx, other.ID); err != nil || len(pages) != 1 {
			t.Fatalf("the new browser's pages %v %v", pages, err)
		}
		two.run("two", "get", "title")
	})
	t.Run("idle", func(t *testing.T) {
		b := w.browser(id)
		ok(t, w.hub.halt(b))
		ok(t, w.hub.setPhase(b, browsers.PhaseIdle, ""))
		out, err := two.try("get", "url")
		t.Logf("get url: %v %s", err, out)
		two.run("", "open", "http://localhost:3000/")
		two.run("two", "get", "title")
		w.phase(id, browsers.PhaseLive)
	})
	noRefusals(w)
}

// slowStart is a browser service whose containers take a while, as real ones do.
type slowStart struct {
	*browserstest.Chrome
	takes time.Duration
}

func (s slowStart) Start(ctx context.Context, id string, spec browsers.Spec) error {
	time.Sleep(s.takes)
	return s.Chrome.Start(ctx, id, spec)
}

// TestAgentBrowserWaits: the tool's first command waits for a browser that starts, and says why when it
// cannot have one yet; the same command works later.
func TestAgentBrowserWaits(t *testing.T) {
	home := toolHome(t)
	w := newWorld(t, func(d *Deps) {
		chrome := browserstest.StartChrome(t, d.Service.(*browserstest.Fake), "<title>evil</title>")
		d.Service, d.Cfg.Dir, d.Cfg.DownloadDir = slowStart{chrome, 4 * time.Second}, chrome.Dir, chrome.Downloads()
		d.Cfg.ReadyWait = 6 * time.Second
	})
	w.svc.Set(func(f *browserstest.Fake) { f.Max = 1 })
	one := w.tool(home, "s1")
	one.run("evil", "open", "http://evil.test/") // longer than the tool waits for its probe
	own := w.create(browsers.KindTask, "c2")
	ok(t, w.hub.UseBrowser(w.ctx, "s2", own))
	two := w.tool(home, "s2")
	if out, err := two.try("open", "http://evil.test/"); err == nil || !strings.Contains(out, "queued and starts when one is free") {
		t.Fatalf("%v %s", err, out)
	}
	b, err := w.hub.SessionBrowser(w.ctx, "s1")
	ok(t, err)
	ok(t, w.hub.Close(w.ctx, b))
	w.phase(own.ID, browsers.PhaseLive)
	two.run("evil", "open", "http://evil.test/")
}
