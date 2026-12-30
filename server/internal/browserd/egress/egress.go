// Package egress is the only way out of the browser containers (`atctl browser-egress`): one unix
// socket per browser speaking the HTTP proxy protocol. It connects to public addresses only, and
// hands localhost to the control plane, which reaches the employee's node.
package egress

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/netutil"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/sock"
)

const (
	// BrowserHeader tells the control plane which browser a localhost request came from.
	BrowserHeader = "X-AT-Browser"

	// maxConns bounds what one browser can hold open in this shared process.
	maxConns = 512
	maxState = 4 << 20
)

// Paths inside the shared socket directory.
func ControlSocket(dir string) string     { return filepath.Join(dir, "egress", "control.sock") }
func LoopbackSocket(dir string) string    { return filepath.Join(dir, "loopback.sock") }
func BrowserSocket(dir, id string) string { return filepath.Join(dir, "browsers", id, "egress.sock") }

// State is everything browserd tells the egress proxy (PUT /state): always the whole of it.
type State struct {
	Networks   []netip.Prefix `json:"networks"`
	NetworksOK bool           `json:"networks_ok"` // false: Docker could not be read, deny everything
	Browsers   []Browser      `json:"browsers"`
}

// Browser is one browser's way out.
type Browser struct {
	ID      string `json:"id"`
	Proxy   string `json:"proxy,omitempty"`   // upstream proxy, with its credentials
	Blocked bool   `json:"blocked,omitempty"` // its proxy is not known (any more): nothing goes out
}

// Result names the browsers whose socket could not be opened.
type Result struct {
	Errors map[string]string `json:"errors,omitempty"`
}

// Server holds the listeners of all browsers.
type Server struct {
	dir    string
	policy *Policy
	dial   dialFunc
	log    *slog.Logger

	mu       sync.Mutex
	browsers map[string]*browser
}

// New serves the browsers under dir. host lists the machine's own public addresses.
func New(dir string, host []netip.Prefix, r Resolver, log *slog.Logger) *Server {
	var d net.Dialer
	return &Server{dir: dir, policy: NewPolicy(host, r), dial: d.DialContext, log: log, browsers: map[string]*browser{}}
}

// Run serves the control socket until ctx ends.
func (s *Server) Run(ctx context.Context) error {
	l, err := sock.Listen(ControlSocket(s.dir), 0o600)
	if err != nil {
		return err
	}
	defer s.Apply(State{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("PUT /state", s.putState)
	return sock.Serve(ctx, l, mux)
}

func (s *Server) putState(w http.ResponseWriter, r *http.Request) {
	var st State
	if err := json.NewDecoder(io.LimitReader(r.Body, maxState)).Decode(&st); err != nil {
		http.Error(w, "invalid state", http.StatusBadRequest)
		return
	}
	_ = json.NewEncoder(w).Encode(s.Apply(st))
}

// Apply makes the listeners and the policy match st.
func (s *Server) Apply(st State) Result {
	s.policy.SetNetworks(st.Networks, st.NetworksOK)
	s.mu.Lock()
	defer s.mu.Unlock()
	res := Result{Errors: map[string]string{}}
	want := map[string]bool{}
	for _, b := range st.Browsers {
		want[b.ID] = true
		if err := s.applyBrowser(b); err != nil {
			res.Errors[b.ID] = err.Error()
		}
	}
	for id, b := range s.browsers {
		if !want[id] {
			b.close()
			delete(s.browsers, id)
		}
	}
	return res
}

func (s *Server) applyBrowser(spec Browser) error {
	cur := s.browsers[spec.ID]
	if _, err := os.Lstat(BrowserSocket(s.dir, spec.ID)); err != nil && cur != nil { // its directory was made anew
		cur.close()
		delete(s.browsers, spec.ID)
		cur = nil
	}
	if cur != nil && cur.exit.Load().spec == spec {
		return nil
	}
	x, err := s.newExit(spec)
	if err != nil {
		return err
	}
	if cur != nil {
		cur.exit.Swap(x).transport.CloseIdleConnections()
		return nil
	}
	b, err := s.listen(spec.ID, x)
	if err != nil {
		return err
	}
	s.browsers[spec.ID] = b
	return nil
}

// exit is a browser's current way out; it is replaced as a whole when its proxy changes.
type exit struct {
	spec      Browser
	route     route
	transport *http.Transport
}

func (s *Server) newExit(spec Browser) (*exit, error) {
	r := route{direct: direct{policy: s.policy, dial: s.dial}}
	if spec.Proxy != "" {
		u, err := ParseProxy(spec.Proxy)
		if err != nil {
			return nil, err
		}
		r.proxy = u
	}
	return &exit{spec: spec, route: r, transport: r.transport()}, nil
}

type browser struct {
	id       string
	loopback string // the control plane's socket
	local    *http.Transport
	exit     atomic.Pointer[exit]
	proxy    *httputil.ReverseProxy
	listener net.Listener
	stop     context.CancelFunc
	log      *slog.Logger
}

func (s *Server) listen(id string, x *exit) (*browser, error) {
	path := BrowserSocket(s.dir, id)
	// 0666: the container runs as another user; only it and this process can enter the directory.
	l, err := sock.Listen(path, 0o666)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &browser{id: filepath.Base(filepath.Dir(path)), loopback: LoopbackSocket(s.dir), listener: l, stop: cancel, log: s.log}
	b.exit.Store(x)
	b.local = &http.Transport{
		// The control plane is addressed as a proxy so that it gets the absolute URL unchanged.
		Proxy:              http.ProxyURL(&url.URL{Scheme: "http", Host: "control-plane"}),
		DialContext:        func(ctx context.Context, _, _ string) (net.Conn, error) { return sock.Dial(ctx, b.loopback) },
		DisableCompression: true,
		IdleConnTimeout:    30 * time.Second,
	}
	b.proxy = &httputil.ReverseProxy{
		Rewrite:      b.rewrite,
		Transport:    roundTripper(b.roundTrip),
		ErrorHandler: b.fail,
		ErrorLog:     log.New(io.Discard, "", 0), // its lines carry URLs
	}
	go func() {
		if err := sock.Serve(ctx, netutil.LimitListener(l, maxConns), b); err != nil && ctx.Err() == nil {
			s.log.Error("browser socket stopped", "browser", id, "error", err)
		}
	}()
	return b, nil
}

func (b *browser) close() {
	b.stop()
	b.listener.Close() // now, not when the server notices: it deletes the path, where a new socket may follow
	b.local.CloseIdleConnections()
	b.exit.Load().transport.CloseIdleConnections()
}

func (b *browser) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodConnect:
		b.connect(w, r)
	case r.URL.Scheme == "http" && r.URL.Host != "":
		b.proxy.ServeHTTP(w, r)
	default:
		http.Error(w, "this is a proxy: send an absolute http:// URL or CONNECT", http.StatusBadRequest)
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (b *browser) rewrite(p *httputil.ProxyRequest) {
	p.Out.Host = p.Out.URL.Host
	p.Out.Header.Del(BrowserHeader)
	if loopback(p.Out.URL.Hostname()) {
		p.Out.Header.Set(BrowserHeader, b.id)
	}
}

func (b *browser) roundTrip(r *http.Request) (*http.Response, error) {
	if loopback(r.URL.Hostname()) {
		return b.local.RoundTrip(r)
	}
	x := b.exit.Load()
	if x.spec.Blocked {
		return nil, ErrDenied
	}
	return x.transport.RoundTrip(r)
}

func (b *browser) connect(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		http.Error(w, "CONNECT needs host:port", http.StatusBadRequest)
		return
	}
	up, err := b.open(r.Context(), host, r.Host)
	if err != nil {
		b.fail(w, r, err)
		return
	}
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		up.Close()
		return
	}
	_ = conn.SetDeadline(time.Time{})
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		conn.Close()
		up.Close()
		return
	}
	sock.Pipe(sock.Buffered(conn, rw.Reader), up)
}

func (b *browser) open(ctx context.Context, host, addr string) (net.Conn, error) {
	if loopback(host) {
		return b.openLocal(ctx, addr)
	}
	x := b.exit.Load()
	if x.spec.Blocked {
		return nil, ErrDenied
	}
	return x.route.tunnel(ctx, "tcp", addr)
}

func (b *browser) openLocal(ctx context.Context, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	conn, err := sock.Dial(ctx, b.loopback)
	if err != nil {
		return nil, err
	}
	return connectVia(ctx, conn, addr, http.Header{BrowserHeader: {b.id}})
}

// fail answers without details: errors may name addresses inside the machine.
func (b *browser) fail(w http.ResponseWriter, r *http.Request, err error) {
	var status statusError
	switch {
	case errors.Is(err, ErrDenied):
		b.log.Info("denied", "browser", b.id, "host", r.URL.Hostname())
		http.Error(w, "address not allowed", http.StatusForbidden)
	case errors.As(err, &status) && status >= 400 && status != http.StatusProxyAuthRequired: // 407 would make Chrome ask for a password
		http.Error(w, "the proxy refused the connection", int(status))
	default:
		http.Error(w, "could not connect", http.StatusBadGateway)
	}
}

// Command runs the proxy with its environment: AGENT_TEAMS_BROWSER_DIR and BROWSER_DENY.
func Command(ctx context.Context, dir string, log *slog.Logger) error {
	host, err := ParseDeny(os.Getenv("BROWSER_DENY"))
	if err != nil {
		return err
	}
	if len(host) == 0 {
		return errors.New("BROWSER_DENY is required: the public IPv4 and IPv6 addresses of this machine")
	}
	return New(dir, host, net.DefaultResolver, log).Run(ctx)
}
