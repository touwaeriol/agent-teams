package egress

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/sock"
)

type fakeDNS map[string][]string

func (f fakeDNS) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	list, ok := f[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	var out []netip.Addr
	for _, s := range list {
		out = append(out, netip.MustParseAddr(s))
	}
	return out, nil
}

// world is an egress server whose internet is a table of address → local listener.
type world struct {
	*Server
	dir  string
	logs *syncBuffer

	mu     sync.Mutex
	hosts  map[string]string
	dialed []string
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func newWorld(t *testing.T, dns fakeDNS) *world {
	t.Helper()
	dir, err := os.MkdirTemp("", "eg") // t.TempDir is too long for a socket path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	w := &world{dir: dir, logs: &syncBuffer{}, hosts: map[string]string{}}
	w.Server = New(dir, mustPrefixes("51.81.184.226/32"), dns, slog.New(slog.NewTextHandler(w.logs, nil)))
	w.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		w.mu.Lock()
		w.dialed = append(w.dialed, addr)
		to := w.hosts[addr]
		w.mu.Unlock()
		if to == "" {
			return nil, fmt.Errorf("nothing at %s", addr)
		}
		return net.Dial("tcp", to)
	}
	t.Cleanup(func() { w.Apply(State{}) })
	return w
}

func (w *world) at(addr, listener string) { w.hosts[addr] = listener }

func (w *world) apply(t *testing.T, list ...Browser) {
	t.Helper()
	for _, b := range list {
		if err := os.MkdirAll(filepath.Join(w.dir, "browsers", b.ID), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	res := w.Apply(State{Networks: mustPrefixes("172.42.0.0/16"), NetworksOK: true, Browsers: list})
	if len(res.Errors) > 0 {
		t.Fatal(res.Errors)
	}
}

// client is Chrome of browser id: everything goes through its proxy socket.
func (w *world) client(t *testing.T, id string) *http.Client {
	tr := &http.Transport{
		Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: "proxy"}),
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return sock.Dial(ctx, BrowserSocket(w.dir, id))
		},
	}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr}
}

func get(t *testing.T, c *http.Client, url string, h http.Header) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range h {
		req.Header[k] = v
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// connect opens a tunnel to addr, writes send into it and returns the status and all that came back.
func (w *world) connect(t *testing.T, id, addr, send string) (int, string) {
	t.Helper()
	conn, err := net.Dial("unix", BrowserSocket(w.dir, id))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nX-At-Browser: br_spoofed\r\n\r\n%s", addr, addr, send)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, ""
	}
	_ = conn.(*net.UnixConn).CloseWrite()
	rest, _ := io.ReadAll(br)
	return resp.StatusCode, string(rest)
}

func site(t *testing.T, name string) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s host=%s browser=%q", name, r.Host, r.Header.Get(BrowserHeader))
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

// echo answers each connection with what it received.
func echo(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); c.Close() }()
		}
	}()
	return l.Addr().String()
}

func TestPublicSites(t *testing.T) {
	w := newWorld(t, fakeDNS{"example.com": {"10.0.0.5", "93.184.216.34"}})
	w.at("93.184.216.34:80", site(t, "example"))
	w.at("93.184.216.34:443", echo(t))
	w.apply(t, Browser{ID: "br_1"})
	code, body := get(t, w.client(t, "br_1"), "http://example.com/", http.Header{"X-At-Browser": {"br_2"}})
	if code != 200 || body != `example host=example.com browser=""` {
		t.Errorf("%d %s", code, body)
	}
	if code, body := w.connect(t, "br_1", "example.com:443", "hello"); code != 200 || body != "hello" {
		t.Errorf("CONNECT: %d %q", code, body)
	}
	for _, addr := range w.dialed {
		if !strings.HasPrefix(addr, "93.184.216.34:") {
			t.Errorf("connected to %s", addr)
		}
	}
}

func TestInternalAddressesAreDenied(t *testing.T) {
	w := newWorld(t, fakeDNS{
		"rebind.example": {"127.0.0.1"}, "meta.example": {"169.254.169.254"}, "docker.example": {"172.42.0.1"},
		"self.example": {"51.81.184.226"}, "six.example": {"2002:a00:1::1", "::ffff:10.0.0.1"},
	})
	w.apply(t, Browser{ID: "br_1"})
	c := w.client(t, "br_1")
	for _, host := range []string{"rebind.example", "meta.example", "docker.example", "self.example", "six.example",
		"10.0.0.1", "172.42.0.1", "[::ffff:172.42.0.1]", "[64:ff9b::a00:1]", "0.0.0.0"} {
		if code, _ := get(t, c, "http://"+host+"/?token=secret", nil); code != http.StatusForbidden {
			t.Errorf("GET %s: %d", host, code)
		}
		if code, _ := w.connect(t, "br_1", host+":443", ""); code != http.StatusForbidden {
			t.Errorf("CONNECT %s: %d", host, code)
		}
	}
	if len(w.dialed) > 0 {
		t.Errorf("connected to %v", w.dialed)
	}
	if strings.Contains(w.logs.String(), "secret") {
		t.Error("a query got into the log")
	}
	if code, _ := get(t, c, "http://unknown.example/", nil); code != http.StatusBadGateway {
		t.Errorf("unknown name: %d", code)
	}
}

func TestNetworksUnknownDeniesEverything(t *testing.T) {
	w := newWorld(t, fakeDNS{"example.com": {"93.184.216.34"}})
	w.at("93.184.216.34:80", site(t, "example"))
	w.apply(t, Browser{ID: "br_1"})
	w.Apply(State{Browsers: []Browser{{ID: "br_1"}}})
	if code, _ := get(t, w.client(t, "br_1"), "http://example.com/", nil); code != http.StatusForbidden {
		t.Errorf("status %d", code)
	}
}

// controlPlane stands in for the platform at loopback.sock; it answers CONNECT itself.
func controlPlane(t *testing.T, w *world) {
	l, err := sock.Listen(LoopbackSocket(w.dir), 0o660)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		seen := fmt.Sprintf("%s %s %q", r.Method, r.RequestURI, r.Header.Values(BrowserHeader))
		if r.Method != http.MethodConnect {
			fmt.Fprint(rw, seen)
			return
		}
		conn, _, _ := http.NewResponseController(rw).Hijack()
		fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\n\r\n%s", seen)
		conn.Close()
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
}

func TestLocalhostGoesToTheControlPlane(t *testing.T) {
	w := newWorld(t, nil)
	controlPlane(t, w)
	// Even a browser with its own proxy, or without a way out, reaches the employee's localhost.
	w.apply(t, Browser{ID: "br_1"}, Browser{ID: "br_2", Blocked: true})
	spoof := http.Header{"X-At-Browser": {"br_9", "br_8"}, "Connection": {"X-At-Browser"}}
	for _, id := range []string{"br_1", "br_2"} {
		for _, host := range []string{"n7f3a.localhost:3000", "localhost:8080", "127.0.0.1:5173", "[::1]:5173"} {
			want := fmt.Sprintf("GET http://%s/a?b=c %q", host, []string{id})
			if _, body := get(t, w.client(t, id), "http://"+host+"/a?b=c", spoof); body != want {
				t.Errorf("got %s, want %s", body, want)
			}
			want = fmt.Sprintf("CONNECT %s %q", host, []string{id})
			if _, body := w.connect(t, id, host, ""); body != want {
				t.Errorf("got %s, want %s", body, want)
			}
		}
	}
}

// upstreamHTTP is an HTTP proxy that records what it is asked for.
func upstreamHTTP(t *testing.T) (addr string, asked *[]string) {
	asked = &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.Method+" "+r.RequestURI+" "+r.Header.Get("Proxy-Authorization"))
		if r.Method == http.MethodConnect {
			conn, _, _ := http.NewResponseController(w).Hijack()
			_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\nvia upstream")
			conn.Close()
			return
		}
		fmt.Fprint(w, "via upstream")
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String(), asked
}

func TestUpstreamHTTPProxy(t *testing.T) {
	w := newWorld(t, fakeDNS{"proxy.example": {"93.184.216.40"}})
	addr, asked := upstreamHTTP(t)
	w.at("93.184.216.40:3128", addr)
	w.apply(t, Browser{ID: "br_1", Proxy: "http://user:pa%20ss@proxy.example:3128"})
	if _, body := get(t, w.client(t, "br_1"), "http://site.example/x", nil); body != "via upstream" {
		t.Errorf("GET: %s", body)
	}
	if _, body := w.connect(t, "br_1", "site.example:443", ""); body != "via upstream" {
		t.Errorf("CONNECT: %s", body)
	}
	const auth = "Basic dXNlcjpwYSBzcw=="
	if got, want := fmt.Sprint(*asked), fmt.Sprint([]string{"GET http://site.example/x " + auth, "CONNECT site.example:443 " + auth}); got != want {
		t.Errorf("asked %s, want %s", got, want)
	}
	if code, _ := get(t, w.client(t, "br_1"), "http://10.0.0.1/", nil); code != http.StatusForbidden {
		t.Errorf("internal address through the proxy: %d", code)
	}
	if code, _ := w.connect(t, "br_1", "10.0.0.1:443", ""); code != http.StatusForbidden {
		t.Errorf("internal address through the proxy, CONNECT: %d", code)
	}
}

func TestUpstreamProxyIsChecked(t *testing.T) {
	w := newWorld(t, fakeDNS{"inside.example": {"172.42.0.1"}})
	for _, proxy := range []string{"http://127.0.0.1:3128", "https://10.0.0.1", "socks5://inside.example", "socks5h://u:hunter2@51.81.184.226:1080"} {
		w.apply(t, Browser{ID: "br_1", Proxy: proxy})
		if code, _ := get(t, w.client(t, "br_1"), "http://93.184.216.34/", nil); code != http.StatusForbidden {
			t.Errorf("%s, GET: %d", proxy, code)
		}
		if code, _ := w.connect(t, "br_1", "93.184.216.34:443", ""); code != http.StatusForbidden {
			t.Errorf("%s, CONNECT: %d", proxy, code)
		}
	}
	if len(w.dialed) > 0 {
		t.Errorf("connected to %v", w.dialed)
	}
	if strings.Contains(w.logs.String(), "hunter2") {
		t.Error("the proxy's password got into the log")
	}
}

// upstreamSOCKS accepts user:pass and answers every connection with the address it was asked for.
func upstreamSOCKS(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serveSOCKS(c)
		}
	}()
	return l.Addr().String()
}

func serveSOCKS(c net.Conn) {
	defer c.Close()
	read := func(n int) []byte { b := make([]byte, n); _, _ = io.ReadFull(c, b); return b }
	read(int(read(2)[1])) // methods
	_, _ = c.Write([]byte{5, 2})
	user := read(int(read(2)[1]))
	pass := read(int(read(1)[0]))
	_, _ = c.Write([]byte{1, 0})
	host := ""
	switch read(4)[3] {
	case 1:
		host = net.IP(read(4)).String()
	case 3:
		host = string(read(int(read(1)[0])))
	}
	port := binary.BigEndian.Uint16(read(2))
	_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	fmt.Fprintf(c, "%s:%s %s:%d", user, pass, host, port)
}

func TestUpstreamSOCKSProxy(t *testing.T) {
	w := newWorld(t, fakeDNS{"proxy.example": {"93.184.216.40"}, "site.example": {"93.184.216.34"}, "inside.example": {"10.0.0.1"}})
	w.at("93.184.216.40:1080", upstreamSOCKS(t))
	w.apply(t, Browser{ID: "br_1", Proxy: "socks5h://u:p@proxy.example"})
	if _, body := w.connect(t, "br_1", "site.example:443", ""); body != "u:p site.example:443" {
		t.Errorf("socks5h resolves at the proxy: %q", body)
	}
	w.apply(t, Browser{ID: "br_1", Proxy: "socks5://u:p@proxy.example"})
	if _, body := w.connect(t, "br_1", "site.example:443", ""); body != "u:p 93.184.216.34:443" {
		t.Errorf("socks5 resolves here: %q", body)
	}
	if code, _ := w.connect(t, "br_1", "inside.example:443", ""); code != http.StatusForbidden {
		t.Errorf("internal name: %d", code)
	}
}

func TestBlockedAndRemovedBrowsers(t *testing.T) {
	w := newWorld(t, fakeDNS{"example.com": {"93.184.216.34"}})
	w.at("93.184.216.34:80", site(t, "example"))
	w.apply(t, Browser{ID: "br_1", Blocked: true})
	if code, _ := get(t, w.client(t, "br_1"), "http://example.com/", nil); code != http.StatusForbidden {
		t.Errorf("blocked: %d", code)
	}
	if code, _ := w.connect(t, "br_1", "example.com:80", ""); code != http.StatusForbidden {
		t.Errorf("blocked, CONNECT: %d", code)
	}
	w.apply(t, Browser{ID: "br_1"})
	if code, _ := get(t, w.client(t, "br_1"), "http://example.com/", nil); code != http.StatusOK {
		t.Errorf("unblocked: %d", code)
	}
	// Its directory was made anew: the socket has to be, too.
	if err := os.RemoveAll(filepath.Join(w.dir, "browsers", "br_1")); err != nil {
		t.Fatal(err)
	}
	w.apply(t, Browser{ID: "br_1"})
	if code, _ := get(t, w.client(t, "br_1"), "http://example.com/", nil); code != http.StatusOK {
		t.Errorf("after a new directory: %d", code)
	}
	w.apply(t)
	if _, err := net.Dial("unix", BrowserSocket(w.dir, "br_1")); err == nil {
		t.Error("a removed browser still has its socket")
	}
	res := w.Apply(State{NetworksOK: true, Browsers: []Browser{{ID: "br_nodir"}}})
	if res.Errors["br_nodir"] == "" {
		t.Error("a socket that cannot be opened is not reported")
	}
}

func TestParseProxyKeepsPasswordsOut(t *testing.T) {
	for _, s := range []string{"http://u:hunter2@[bad", "ftp://u:hunter2@h", "socks5://u:hunter2@", "u:hunter2@h:1", ""} {
		if _, err := ParseProxy(s); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestMailPortsAreClosed(t *testing.T) {
	w := newWorld(t, fakeDNS{"mail.example": {"93.184.216.34"}, "proxy.example": {"93.184.216.40"}})
	addr, asked := upstreamHTTP(t)
	w.at("93.184.216.40:3128", addr)
	w.apply(t, Browser{ID: "br_1"}, Browser{ID: "br_2", Proxy: "http://proxy.example:3128"}, Browser{ID: "br_3", Proxy: "http://proxy.example:25"})
	for _, id := range []string{"br_1", "br_2"} {
		for _, port := range []string{"25", "465", "587"} {
			if code, _ := w.connect(t, id, "mail.example:"+port, ""); code != http.StatusForbidden {
				t.Errorf("%s CONNECT %s: %d", id, port, code)
			}
			if code, _ := get(t, w.client(t, id), "http://mail.example:"+port+"/", nil); code != http.StatusForbidden {
				t.Errorf("%s GET %s: %d", id, port, code)
			}
		}
	}
	if code, _ := w.connect(t, "br_3", "mail.example:443", ""); code != http.StatusForbidden {
		t.Errorf("proxy at a mail port: %d", code)
	}
	if len(w.dialed) > 0 || len(*asked) > 0 {
		t.Errorf("connected to %v, asked %v", w.dialed, *asked)
	}
}

// openTunnel returns a tunnel that echoes, after it has done so once.
func (w *world) openTunnel(t *testing.T, id, addr string) net.Conn {
	t.Helper()
	conn, err := net.Dial("unix", BrowserSocket(w.dir, id))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\nping", addr, addr)
	got := make([]byte, len("HTTP/1.1 200 Connection Established\r\n\r\nping"))
	if _, err := io.ReadFull(conn, got); err != nil || !strings.HasSuffix(string(got), "ping") {
		t.Fatalf("%q %v", got, err)
	}
	return conn
}

func TestChangedExitEndsItsTunnels(t *testing.T) {
	for name, next := range map[string][]Browser{
		"blocked": {{ID: "br_1", Blocked: true}},
		"proxied": {{ID: "br_1", Proxy: "http://proxy.example"}},
		"removed": {},
	} {
		w := newWorld(t, fakeDNS{"example.com": {"93.184.216.34"}})
		w.at("93.184.216.34:443", echo(t))
		other := Browser{ID: "br_2"}
		w.apply(t, Browser{ID: "br_1"}, other)
		gone, kept := w.openTunnel(t, "br_1", "example.com:443"), w.openTunnel(t, "br_2", "example.com:443")
		w.apply(t, Browser{ID: "br_1"}, other) // the regular update changes nothing
		if _, err := gone.Write([]byte("x")); err != nil {
			t.Fatal(name, err)
		}
		if _, err := io.ReadFull(gone, make([]byte, 1)); err != nil {
			t.Fatalf("%s: closed without a change: %v", name, err)
		}
		w.apply(t, append(next, other)...)
		var timeout net.Error
		if _, err := gone.Read(make([]byte, 1)); err == nil || errors.As(err, &timeout) && timeout.Timeout() {
			t.Errorf("%s: the old tunnel is still open", name)
		}
		if _, err := kept.Write([]byte("x")); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := io.ReadFull(kept, make([]byte, 1)); err != nil {
			t.Errorf("%s: another browser's tunnel was closed: %v", name, err)
		}
	}
}

// One browser opens all the connections it can, each with an endless request head.
func TestFloodLeavesRoomForOthers(t *testing.T) {
	w := newWorld(t, fakeDNS{"example.com": {"93.184.216.34"}})
	w.at("93.184.216.34:80", site(t, "example"))
	w.apply(t, Browser{ID: "br_1"}, Browser{ID: "br_2"})
	heap := func() int64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before := heap()
	head := []byte("GET http://example.com/ HTTP/1.1\r\nX-A: " + strings.Repeat("a", 900<<10))
	var wg sync.WaitGroup
	for range 600 {
		conn, err := net.Dial("unix", BrowserSocket(w.dir, "br_1"))
		if err != nil {
			break // the backlog is full
		}
		t.Cleanup(func() { conn.Close() })
		wg.Go(func() {
			_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			_, _ = conn.Write(head)
		})
	}
	start := time.Now()
	if code, _ := get(t, w.client(t, "br_2"), "http://example.com/", nil); code != http.StatusOK || time.Since(start) > 2*time.Second {
		t.Errorf("the other browser: %d after %v", code, time.Since(start))
	}
	wg.Wait()
	if used := heap() - before; used > 64<<20 {
		t.Errorf("one browser takes %d MB", used>>20)
	}
}

func TestHeadsAreBounded(t *testing.T) {
	w := newWorld(t, fakeDNS{"example.com": {"93.184.216.34"}})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Big", strings.Repeat("a", 1<<20))
	}))
	t.Cleanup(srv.Close)
	w.at("93.184.216.34:80", srv.Listener.Addr().String())
	w.apply(t, Browser{ID: "br_1"})
	if code, _ := get(t, w.client(t, "br_1"), "http://example.com/", nil); code != http.StatusBadGateway {
		t.Errorf("a response head of 1 MB: %d", code)
	}
	if code, _ := get(t, w.client(t, "br_1"), "http://example.com/", http.Header{"X-Big": {strings.Repeat("a", 200<<10)}}); code != http.StatusRequestHeaderFieldsTooLarge {
		t.Errorf("a request head of 200 KB: %d", code)
	}
	if n := w.browsers["br_1"].exit.Load().transport.MaxIdleConns; n < 1 || n > 64 {
		t.Errorf("%d idle connections", n)
	}
}
