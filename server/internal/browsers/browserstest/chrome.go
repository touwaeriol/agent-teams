package browserstest

import (
	"bufio"
	"context"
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
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// Chrome is the fake service with one real Chromium behind it, for one browser at a time. Chromium
// runs as in production except for the container: every request goes to a proxy, which hands
// localhost to loopback.sock in Dir.
type Chrome struct {
	*Fake
	Dir   string // the shared directory
	ws    string
	proxy testProxy
}

// StartChrome starts CHROME_BIN or playwright's Chromium and skips the test without one. Of the
// internet it sees http://evil.test, which serves site.
func StartChrome(t *testing.T, fake *Fake, site string) *Chrome {
	t.Helper()
	bin := chromeBinary(t)
	dir, err := os.MkdirTemp("", "hub") // short: unix socket paths are
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	c := &Chrome{Fake: fake, Dir: dir}
	c.proxy.sock, c.proxy.site = filepath.Join(dir, browsers.LoopbackSocket), site
	srv := httptest.NewServer(&c.proxy)
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	c.ws = launch(t, bin, dir, srv.URL)
	return c
}

// Downloads is where Chromium keeps the pages' downloads.
func (c *Chrome) Downloads() string { return filepath.Join(c.Dir, "down") }

// Start implements browsers.Service.
func (c *Chrome) Start(ctx context.Context, id string, s browsers.Spec) error {
	err := c.Fake.Start(ctx, id, s)
	if err == nil {
		c.proxy.id.Store(&id)
	}
	return err
}

// CDP implements browsers.Service.
func (c *Chrome) CDP(ctx context.Context, id string) (*websocket.Conn, error) {
	if _, up := c.Running(id); !up {
		return nil, browsers.ErrNotRunning
	}
	ws, _, err := websocket.Dial(ctx, c.ws, nil)
	if err == nil {
		ws.SetReadLimit(browsers.MaxMessage)
	}
	return ws, err
}

// Upload implements browsers.Service.
func (c *Chrome) Upload(_ context.Context, _, name string, r io.Reader) (string, error) {
	f, err := os.Create(filepath.Join(c.Dir, "up-"+name))
	if err != nil {
		return "", err
	}
	defer f.Close()
	_, err = io.Copy(f, r)
	return f.Name(), err
}

// Download implements browsers.Service.
func (c *Chrome) Download(_ context.Context, _, guid string) (io.ReadCloser, error) {
	return os.Open(filepath.Join(c.Downloads(), guid))
}

// DeleteDownload implements browsers.Service.
func (c *Chrome) DeleteDownload(_ context.Context, _, guid string) error {
	return os.Remove(filepath.Join(c.Downloads(), guid))
}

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

var devtools = regexp.MustCompile(`ws://\S+`)

func launch(t *testing.T, bin, dir, proxy string) (ws string) {
	t.Helper()
	cmd := exec.Command(bin, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+filepath.Join(dir, "profile"),
		"--proxy-server="+proxy, "--proxy-bypass-list=<-loopback>", "--no-first-run", "--disable-gpu", "about:blank")
	cmd.Env = append(os.Environ(), "TMPDIR="+dir)
	out, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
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
	case ws = <-found:
	case <-time.After(20 * time.Second):
		t.Fatal("Chromium did not start")
	}
	return ws
}

// testProxy is the egress proxy of the browser service, as far as the console sees it.
type testProxy struct {
	sock, site string
	id         atomic.Pointer[string]
}

const headerBrowser = "X-AT-Browser"

func (p *testProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := p.id.Load()
	host := r.URL.Hostname()
	local := host == "localhost" || host == "127.0.0.1" || strings.HasSuffix(host, ".localhost")
	switch {
	case id != nil && r.Method == http.MethodConnect:
		p.connect(w, r, *id)
	case id != nil && local:
		p.forward(w, r, *id)
	case host == "evil.test":
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, p.site)
	default:
		w.WriteHeader(http.StatusBadGateway)
	}
}

func (p *testProxy) forward(w http.ResponseWriter, r *http.Request, id string) {
	rp := httputil.ReverseProxy{
		Transport: &http.Transport{
			Proxy:             http.ProxyURL(&url.URL{Scheme: "http", Host: "console"}),
			DialContext:       func(context.Context, string, string) (net.Conn, error) { return net.Dial("unix", p.sock) },
			DisableKeepAlives: true,
		},
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.Host = r.Out.URL.Host
			r.Out.Header.Set(headerBrowser, id)
		},
	}
	rp.ServeHTTP(w, r)
}

func (p *testProxy) connect(w http.ResponseWriter, r *http.Request, id string) {
	up, err := net.Dial("unix", p.sock)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer up.Close()
	_, _ = fmt.Fprintf(up, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n%s: %s\r\n\r\n", r.Host, r.Host, headerBrowser, id)
	c, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer c.Close()
	go func() { _, _ = io.Copy(up, rw); _ = up.Close() }()
	_, _ = io.Copy(c, up)
}
