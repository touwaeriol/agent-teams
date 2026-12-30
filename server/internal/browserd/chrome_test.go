package browserd

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/egress"
	"github.com/touwaeriol/agent-teams/server/internal/browserd/shim"
	"github.com/touwaeriol/agent-teams/server/internal/browserd/sock"
)

// cdp is a minimal CDP client.
type cdp struct {
	t       *testing.T
	c       *websocket.Conn
	id      int
	session string
}

func (c *cdp) call(method string, params map[string]any) map[string]any {
	c.t.Helper()
	c.id++
	raw, _ := json.Marshal(map[string]any{"id": c.id, "method": method, "params": params, "sessionId": c.session})
	if c.session == "" {
		raw, _ = json.Marshal(map[string]any{"id": c.id, "method": method, "params": params})
	}
	if err := c.c.Write(c.t.Context(), websocket.MessageText, raw); err != nil {
		c.t.Fatal(err)
	}
	return c.until(func(m map[string]any) bool { return m["id"] == float64(c.id) })
}

func (c *cdp) until(ok func(map[string]any) bool) map[string]any {
	c.t.Helper()
	for {
		_, raw, err := c.c.Read(c.t.Context())
		if err != nil {
			c.t.Fatal(err)
		}
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		if ok(m) {
			return m
		}
	}
}

func (c *cdp) visit(url string) {
	c.t.Helper()
	c.call("Page.navigate", map[string]any{"url": url})
	c.until(func(m map[string]any) bool { return m["method"] == "Page.loadEventFired" })
}

func (c *cdp) eval(js string) string {
	c.t.Helper()
	m := c.call("Runtime.evaluate", map[string]any{"expression": js, "awaitPromise": true})
	result, _ := m["result"].(map[string]any)
	value, _ := result["result"].(map[string]any)
	return fmt.Sprint(value["value"])
}

// TestRealChrome joins browserd, the egress proxy, the shim and a real Chrome, without containers:
//
//	BROWSER_TEST_CHROME=/path/to/chrome go test -run TestRealChrome ./internal/browserd
func TestRealChrome(t *testing.T) {
	chrome := os.Getenv("BROWSER_TEST_CHROME")
	if chrome == "" {
		t.Skip("BROWSER_TEST_CHROME is not set")
	}
	b := newBench(t)
	if err := os.Remove(egress.ControlSocket(b.cfg.Dir)); err != nil { // the fake one's
		t.Fatal(err)
	}
	b.Service.egress = newEgressClient(b.cfg.Dir)
	ctx, stop := context.WithCancel(context.Background())
	proxy := egress.New(b.cfg.Dir, nil, net.DefaultResolver, slog.New(slog.NewTextHandler(t.Output(), nil)))
	proxyDone := make(chan error, 1)
	go func() { proxyDone <- proxy.Run(ctx) }()
	t.Cleanup(func() { stop(); <-proxyDone })
	eventually(t, "egress proxy", func() bool { return exists(egress.ControlSocket(b.cfg.Dir)) })
	loopback, err := sock.Listen(egress.LoopbackSocket(b.cfg.Dir), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	employee := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file" {
			w.Header().Set("Content-Disposition", "attachment; filename=a.txt")
		}
		fmt.Fprintf(w, "%s for %s", r.RequestURI, r.Header.Get(egress.BrowserHeader))
	})}
	go employee.Serve(loopback)
	t.Cleanup(func() { employee.Close() })

	b.docker.chrome = func(dir string) func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		data := filepath.Join(filepath.Dir(b.cfg.Dir), "chrome-data")
		o := shim.Options{Root: dir, DataDir: data, Chrome: chrome, ProxyAddr: freeAddr(t), Lang: "zh-CN", Size: "390,844", Mobile: true}
		_, o.CDPPort, _ = net.SplitHostPort(freeAddr(t))
		go func() {
			defer close(done)
			if err := shim.Run(ctx, o, t.Output()); err != nil {
				t.Error(err)
			}
		}()
		return func() { cancel(); <-done }
	}
	b.open(t, "br_1", `{}`)
	conn, _, err := websocket.Dial(t.Context(), b.api.URL+"/browsers/br_1/cdp", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(-1)
	c := &cdp{t: t, c: conn}
	target := c.call("Target.createTarget", map[string]any{"url": "about:blank"})["result"].(map[string]any)["targetId"]
	c.session = c.call("Target.attachToTarget", map[string]any{"targetId": target, "flatten": true})["result"].(map[string]any)["sessionId"].(string)
	c.call("Page.enable", nil)

	for _, url := range []string{"http://n7f3a.localhost:3000/a?b=c", "http://127.0.0.1:5173/"} {
		c.visit(url)
		if got := c.eval("document.body.innerText"); got != url+" for br_1" {
			t.Errorf("%s: %q", url, got)
		}
	}
	if got := c.eval("navigator.language + ' ' + /Android.*Mobile/.test(navigator.userAgent)"); got != "zh-CN true" {
		t.Errorf("language and mobile: %s", got)
	}
	for _, url := range []string{"http://10.0.0.1/", "http://169.254.169.254/latest/", "http://172.42.0.1/", "http://[::ffff:10.0.0.1]/", "http://0x0a000001/"} {
		c.visit(url)
		if got := c.eval("document.body.innerText"); !strings.Contains(got, "address not allowed") {
			t.Errorf("%s: %q", url, got)
		}
	}

	page := c.session
	c.session = ""
	c.call("Browser.setDownloadBehavior", map[string]any{"behavior": "allowAndName", "eventsEnabled": true,
		"downloadPath": filepath.Join(b.browserDir("br_1"), downloadDir)})
	c.session = page
	c.visit("http://localhost:3000/")
	c.eval("location.href = '/file'")
	m := c.until(func(m map[string]any) bool {
		p, _ := m["params"].(map[string]any)
		return m["method"] == "Browser.downloadProgress" && p["state"] == "completed"
	})
	guid := fmt.Sprint(m["params"].(map[string]any)["guid"])
	if code, body := b.do(t, "GET", "/browsers/br_1/files/"+guid, ""); code != 200 || body != "http://localhost:3000/file for br_1" {
		t.Errorf("download: %d %q", code, body)
	}
	if code, body := b.do(t, "DELETE", "/browsers/br_1", ""); code != 204 {
		t.Errorf("%d %s", code, body)
	}
}

func freeAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}
