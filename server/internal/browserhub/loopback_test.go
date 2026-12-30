package browserhub

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browsers/browserstest"
)

// TestChromePublicPage: a public page may link to a local service, not frame it or send it a form;
// a local page may do both, whichever way it writes localhost.
func TestChromePublicPage(t *testing.T) {
	var mu sync.Mutex
	var got []string
	seen := func(what string) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return slices.Contains(got, what) }
	}
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, strings.TrimSpace(fmt.Sprintf("%s %s %s", r.Method, r.URL.Path, body)))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<title>local</title><iframe name=f></iframe><form id=x method=POST action="http://localhost:3000/own" target=f><input name=a value=b></form>`)
	}))
	t.Cleanup(node.Close)
	evil := `<title>evil</title><iframe name=f></iframe><form id=x method=POST action="http://localhost:3000/shutdown" target=f></form>
		<form id=top method=POST action="http://localhost:3000/shutdown"></form><iframe src="http://localhost:3000/framed"></iframe>
		<a id=a href="http://localhost:3000/linked?code=1">l</a><script>x.submit()</script>`
	w := newWorld(t, func(d *Deps) {
		chrome := browserstest.StartChrome(t, d.Service.(*browserstest.Fake), evil)
		d.Service, d.Cfg.Dir, d.Cfg.DownloadDir = chrome, chrome.Dir, chrome.Downloads()
	})
	w.mu.Lock()
	w.ports["n1"] = map[int]string{3000: strings.TrimPrefix(node.URL, "http://")}
	w.mu.Unlock()
	a := w.agent("s1")
	_, p := a.open("http://evil.test/")
	a.shows(p, title, "evil")
	a.shows(p, "frames.length", "2")
	a.eval(p, "void top.submit?.() || document.getElementById('top').submit()")
	time.Sleep(time.Second) // what must not arrive cannot be waited for
	mu.Lock()
	if len(got) > 0 {
		t.Fatalf("the public page reached the node: %q", got)
	}
	mu.Unlock()
	a.must(p, "Page.navigate", args{"url": "http://evil.test/"}, nil)
	a.shows(p, title, "evil")
	a.eval(p, "document.getElementById('a').click()")
	eventually(t, "the link to be followed", seen("GET /linked"))
	a.shows(p, title, "local")
	a.eval(p, "x.submit()")
	eventually(t, "its own form", seen("POST /own a=b"))
	a.eval(p, "x.action = 'http://localhost:3000/framed'; x.method = 'GET'; x.submit()")
	eventually(t, "its own frame", seen("GET /framed"))
}

// TestStaleSocket: a console that was killed leaves its socket; the next one listens all the same.
func TestStaleSocket(t *testing.T) {
	dir := toolHome(t)
	path := filepath.Join(dir, browsers.LoopbackSocket)
	l, err := net.Listen("unix", path)
	ok(t, err)
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	ok(t, l.Close())
	newWorld(t, func(d *Deps) { d.Cfg.Dir = dir })
	eventually(t, "the socket to be served", func() bool {
		c, err := net.Dial("unix", path)
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	})
}

// TestSocketFailure: why localhost is not served is in the log.
func TestSocketFailure(t *testing.T) {
	dir := toolHome(t)
	ok(t, os.MkdirAll(filepath.Join(dir, browsers.LoopbackSocket, "in the way"), 0o700))
	w := newWorld(t, func(d *Deps) { d.Cfg.Dir = dir })
	eventually(t, "the log", func() bool { return strings.Contains(w.log.String(), "is not served") })
}
