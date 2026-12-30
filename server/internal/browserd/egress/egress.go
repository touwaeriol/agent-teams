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
	"github.com/touwaeriol/agent-teams/server/internal/publicip"
)

const (
	// BrowserHeader tells the control plane which browser a localhost request came from.
	BrowserHeader = "X-AT-Browser"

	// maxConns bounds what one browser can hold open in this shared process. Chrome opens at most 32
	// to a proxy, plus WebSockets. One connection costs up to 130 KB of heap (a request head of
	// sock.maxHeader) and 210 KB of socket buffer: 8 browsers stay below 350 of the container's 512 MB.
	maxConns = 128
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
	if cur != nil && cur.spec == spec {
		return nil
	}
	exit, err := s.newExit(spec)
	if err != nil {
		return err
	}
	if cur != nil {
		cur.spec = spec
		cur.exit.Swap(exit).close()
		return nil
	}
	b, err := s.listen(spec, exit)
	if err != nil {
		exit.close()
		return err
	}
	s.browsers[spec.ID] = b
	return nil
}

// lane is one way requests go. Closing it ends everything on it, tunnels too.
type lane struct {
	ctx       context.Context
	cancel    context.CancelFunc
	open      dialFunc // for CONNECT
	transport *http.Transport
	proxy     *httputil.ReverseProxy
	fail      func(http.ResponseWriter, *http.Request, error)
}

func (s *Server) newLane(id string, open dialFunc, t *http.Transport, rewrite func(*httputil.ProxyRequest)) *lane {
	ctx, cancel := context.WithCancel(context.Background())
	fail := func(w http.ResponseWriter, r *http.Request, err error) { s.fail(id, w, r, err) }
	return &lane{ctx: ctx, cancel: cancel, open: open, transport: t, fail: fail, proxy: &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.Host = p.Out.URL.Host
			p.Out.Header.Del(BrowserHeader)
			rewrite(p)
		},
		Transport:    t,
		ErrorHandler: fail,
		ErrorLog:     log.New(io.Discard, "", 0), // its lines carry URLs
	}}
}

func (l *lane) close() {
	l.cancel()
	l.transport.CloseIdleConnections()
}

// newExit is the way to the internet: direct, through an upstream proxy, or none.
func (s *Server) newExit(spec Browser) (*lane, error) {
	r := route{direct: direct{policy: s.policy, dial: s.dial}}
	if spec.Proxy != "" {
		u, err := ParseProxy(spec.Proxy)
		if err != nil {
			return nil, err
		}
		r.proxy = u
	}
	open, t := r.tunnel, r.transport()
	if spec.Blocked {
		open = func(context.Context, string, string) (net.Conn, error) { return nil, ErrDenied }
		t = newTransport(open)
	}
	return s.newLane(spec.ID, open, t, func(*httputil.ProxyRequest) {}), nil
}

// newLocal is the way to the employee's localhost, through the control plane.
func (s *Server) newLocal(id string) *lane {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) { return sock.Dial(ctx, LoopbackSocket(s.dir)) }
	t := newTransport(dial)
	// The control plane is addressed as a proxy so that it gets the absolute URL unchanged.
	t.Proxy = http.ProxyURL(&url.URL{Scheme: "http", Host: "control-plane"})
	open := func(ctx context.Context, network, addr string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, connectTimeout)
		defer cancel()
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return connectVia(ctx, conn, addr, http.Header{BrowserHeader: {id}})
	}
	return s.newLane(id, open, t, func(p *httputil.ProxyRequest) { p.Out.Header.Set(BrowserHeader, id) })
}

type browser struct {
	spec     Browser // guarded by Server.mu
	local    *lane
	exit     atomic.Pointer[lane] // replaced as a whole when the spec changes
	listener net.Listener
	stop     context.CancelFunc
}

func (s *Server) listen(spec Browser, exit *lane) (*browser, error) {
	// 0666: the container runs as another user; only it and this process can enter the directory.
	l, err := sock.Listen(BrowserSocket(s.dir, spec.ID), 0o666)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &browser{spec: spec, local: s.newLocal(spec.ID), listener: l, stop: cancel}
	b.exit.Store(exit)
	go func() {
		if err := sock.Serve(ctx, netutil.LimitListener(l, maxConns), b); err != nil && ctx.Err() == nil {
			s.log.Error("browser socket stopped", "browser", spec.ID, "error", err)
		}
	}()
	return b, nil
}

func (b *browser) close() {
	b.stop()
	b.listener.Close() // now, not when the server notices: it deletes the path, where a new socket may follow
	b.local.close()
	b.exit.Load().close()
}

func (b *browser) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l := b.exit.Load()
	if loopback(r.URL.Hostname()) {
		l = b.local
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(l.ctx, cancel)()
	r = r.WithContext(ctx)
	switch {
	case r.Method == http.MethodConnect:
		b.connect(l, w, r)
	case r.URL.Scheme == "http" && r.URL.Host != "":
		l.proxy.ServeHTTP(w, r)
	default:
		http.Error(w, "this is a proxy: send an absolute http:// URL or CONNECT", http.StatusBadRequest)
	}
}

func (b *browser) connect(l *lane, w http.ResponseWriter, r *http.Request) {
	if _, _, err := net.SplitHostPort(r.Host); err != nil {
		http.Error(w, "CONNECT needs host:port", http.StatusBadRequest)
		return
	}
	up, err := l.open(r.Context(), "tcp", r.Host)
	if err != nil {
		l.fail(w, r, err)
		return
	}
	defer up.Close()
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	defer context.AfterFunc(l.ctx, func() {
		conn.Close()
		up.Close()
	})()
	_ = conn.SetDeadline(time.Time{})
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	sock.Pipe(sock.Buffered(conn, rw.Reader), up)
}

// fail answers without details: errors may name addresses inside the machine.
func (s *Server) fail(id string, w http.ResponseWriter, r *http.Request, err error) {
	var status statusError
	switch {
	case errors.Is(err, ErrDenied):
		s.log.Info("denied", "browser", id, "host", r.URL.Hostname())
		http.Error(w, "address not allowed", http.StatusForbidden)
	case errors.As(err, &status) && status >= 400 && status != http.StatusProxyAuthRequired: // 407 would make Chrome ask for a password
		http.Error(w, "the proxy refused the connection", int(status))
	default:
		http.Error(w, "could not connect", http.StatusBadGateway)
	}
}

// Command runs the proxy with its environment: AGENT_TEAMS_BROWSER_DIR and BROWSER_DENY.
func Command(ctx context.Context, dir string, log *slog.Logger) error {
	host, err := publicip.ParseDeny(os.Getenv("BROWSER_DENY"))
	if err != nil {
		return err
	}
	if len(host) == 0 {
		return errors.New("BROWSER_DENY is required: the public IPv4 and IPv6 addresses of this machine")
	}
	return New(dir, host, net.DefaultResolver, log).Run(ctx)
}
