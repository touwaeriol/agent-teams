package browserstest

import (
	"bufio"
	"context"
	"errors"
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
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// Chrome is the fake service with a real Chromium behind every browser. They run as in production
// except for the container: every request goes to a proxy, which hands localhost to loopback.sock in Dir.
type Chrome struct {
	*Fake
	Dir       string // the shared directory
	bin, site string

	mu      sync.Mutex
	running map[string]*chromium
}

type chromium struct {
	ws   string
	stop func()
}

// StartChrome uses CHROME_BIN or playwright's Chromium and skips the test without one. Of the
// internet the browsers see http://evil.test, which serves site.
func StartChrome(t *testing.T, fake *Fake, site string) *Chrome {
	t.Helper()
	bin := chromeBinary(t)
	dir, err := os.MkdirTemp("", "hub") // short: unix socket paths are
	if err != nil {
		t.Fatal(err)
	}
	c := &Chrome{Fake: fake, Dir: dir, bin: bin, site: site, running: map[string]*chromium{}}
	t.Cleanup(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, r := range c.running {
			r.stop()
		}
		_ = os.RemoveAll(dir)
	})
	return c
}

// Downloads is where the browsers keep their pages' downloads.
func (c *Chrome) Downloads() string { return filepath.Join(c.Dir, "down") }

// Start implements browsers.Service.
func (c *Chrome) Start(ctx context.Context, id string, s browsers.Spec) error {
	if err := c.Fake.Start(ctx, id, s); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running[id] != nil {
		return nil
	}
	proxy := httptest.NewServer(&testProxy{id: id, sock: filepath.Join(c.Dir, browsers.LoopbackSocket), site: c.site})
	r, err := launch(c.bin, c.Dir, proxy.URL)
	if err != nil {
		proxy.Close()
		return err
	}
	kill := r.stop
	r.stop = func() { kill(); proxy.CloseClientConnections(); proxy.Close() }
	c.running[id] = r
	return nil
}

// Stop implements browsers.Service.
func (c *Chrome) Stop(ctx context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.running[id]; r != nil {
		r.stop()
		delete(c.running, id)
	}
	return c.Fake.Stop(ctx, id)
}

// CDP implements browsers.Service.
func (c *Chrome) CDP(ctx context.Context, id string) (*websocket.Conn, error) {
	c.mu.Lock()
	r := c.running[id]
	c.mu.Unlock()
	if r == nil {
		return nil, browsers.ErrNotRunning
	}
	ws, _, err := websocket.Dial(ctx, r.ws, nil)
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

func launch(bin, dir, proxy string) (*chromium, error) {
	profile, err := os.MkdirTemp(dir, "profile")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(bin, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+profile,
		"--proxy-server="+proxy, "--proxy-bypass-list=<-loopback>", "--no-first-run", "--disable-gpu", "about:blank")
	cmd.Env = append(os.Environ(), "TMPDIR="+dir)
	out, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	stop := func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }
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
		return &chromium{ws: ws, stop: stop}, nil
	case <-time.After(20 * time.Second):
		stop()
		return nil, errors.New("Chromium did not start")
	}
}

// testProxy is the egress proxy of the browser service, as far as the console sees it.
type testProxy struct{ id, sock, site string }

const headerBrowser = "X-AT-Browser"

func (p *testProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.URL.Hostname()
	local := host == "localhost" || host == "127.0.0.1" || strings.HasSuffix(host, ".localhost")
	switch {
	case r.Method == http.MethodConnect:
		p.connect(w, r)
	case local:
		p.forward(w, r)
	case host == "evil.test":
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, p.site)
	default:
		w.WriteHeader(http.StatusBadGateway)
	}
}

func (p *testProxy) forward(w http.ResponseWriter, r *http.Request) {
	rp := httputil.ReverseProxy{
		Transport: &http.Transport{
			Proxy:             http.ProxyURL(&url.URL{Scheme: "http", Host: "console"}),
			DialContext:       func(context.Context, string, string) (net.Conn, error) { return net.Dial("unix", p.sock) },
			DisableKeepAlives: true,
		},
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.Host = r.Out.URL.Host
			r.Out.Header.Set(headerBrowser, p.id)
		},
	}
	rp.ServeHTTP(w, r)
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
