package browserhub

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/sock"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// localhost of the browsers' pages. The browser service's proxy hands every request to localhost or
// *.localhost to loopback.sock, naming the browser it came from; here it is matched to a node and
// goes through a stream of that node's daemon (stream.go).

// headerBrowser names the browser; the proxy sets it, a page cannot.
const headerBrowser = "X-AT-Browser"

// place is where a request wants to go.
type place struct {
	browser string
	host    string
	port    int
}

func placeOf(browser, hostport, defaultPort string) (place, error) {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host, port = hostport, defaultPort
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return place{}, fmt.Errorf("bad port")
	}
	return place{browser: browser, host: strings.Trim(host, "[]"), port: n}, nil
}

type placeKey struct{}

// serveLoopback listens on loopback.sock until ctx ends, again whenever the socket is gone (the
// shared directory may come later than the console, or be made anew).
func (h *Hub) serveLoopback(ctx context.Context) {
	if h.cfg.Dir == "" {
		return
	}
	path := filepath.Join(h.cfg.Dir, browsers.LoopbackSocket)
	proxy := h.newLoopback()
	defer proxy.close()
	var stop func()
	said := "" // the failure in the log already
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		if _, err := os.Stat(path); err != nil || stop == nil { // a killed console leaves its socket behind
			if stop != nil {
				stop()
				stop = nil
			}
			if _, err := os.Stat(h.cfg.Dir); err == nil {
				stop, err = proxy.listen(path)
				if err != nil && err.Error() != said {
					said = err.Error()
					h.Log.Warn("localhost of the browsers' pages is not served", "err", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			if stop != nil {
				stop()
			}
			return
		case <-t.C:
		}
	}
}

type loopback struct {
	hub     *Hub
	inner   *http.Server // requests inside CONNECT tunnels
	tunnels *tunnelListener
	proxy   *httputil.ReverseProxy
	local   *http.Transport
}

func (h *Hub) newLoopback() *loopback {
	p := &loopback{hub: h, tunnels: &tunnelListener{conns: make(chan net.Conn), done: make(chan struct{})}}
	// Pooled per browser and node: the host the transport sees is "<label>.<browser id>".
	p.local = &http.Transport{DialContext: h.dialNode, DisableCompression: true, MaxIdleConnsPerHost: 16, IdleConnTimeout: time.Minute}
	p.proxy = &httputil.ReverseProxy{Rewrite: rewriteRequest, ModifyResponse: rewriteResponse, Transport: p.local, FlushInterval: -1,
		ErrorHandler: nodeError, ErrorLog: log.New(io.Discard, "", 0)} // its lines carry addresses
	p.inner = &http.Server{Handler: http.HandlerFunc(p.inside), ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, placeKey{}, c.(*tunnel).to)
		}}
	go func() { _ = p.inner.Serve(p.tunnels) }()
	return p
}

func (p *loopback) close() {
	_ = p.inner.Close()
	p.local.CloseIdleConnections()
}

func (p *loopback) listen(path string) (stop func(), err error) {
	l, err := sock.Listen(path, 0o660) // the proxy shares the directory's group
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: p, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
	go func() {
		if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
			p.hub.Log.Warn("localhost of the browsers' pages is no longer served", "err", err)
		}
	}()
	return func() { _ = srv.Close() }, nil
}

// ServeHTTP takes what the proxy sends: CONNECT (WebSockets) or an absolute http address.
func (p *loopback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get(headerBrowser)
	r.Header.Del(headerBrowser)
	target := r.URL.Host
	if r.Method == http.MethodConnect {
		target = r.Host
	}
	to, err := placeOf(id, target, "80")
	if err != nil || id == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodConnect {
		p.connect(w, to)
		return
	}
	p.forward(w, r, to)
}

func (p *loopback) inside(w http.ResponseWriter, r *http.Request) {
	p.forward(w, r, r.Context().Value(placeKey{}).(place))
}

// connect opens a tunnel and reads the HTTP in it, so that the same rules hold. TLS cannot be looked
// into, and a local certificate would not be trusted anyway.
func (p *loopback) connect(w http.ResponseWriter, to place) {
	c, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	if _, err := io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = c.Close()
		return
	}
	first, err := rw.Reader.Peek(1)
	const tlsHandshake = 0x16
	if err != nil || first[0] == tlsHandshake {
		_ = c.Close()
		return
	}
	_ = c.SetDeadline(time.Time{})
	p.tunnels.hand(&tunnel{Conn: c, r: rw.Reader, to: to})
}

// tunnel is a CONNECT's connection with what was read of it already.
type tunnel struct {
	net.Conn
	r  *bufio.Reader
	to place
}

func (t *tunnel) Read(b []byte) (int, error) { return t.r.Read(b) }

// tunnelListener hands tunnels to an http.Server.
type tunnelListener struct {
	conns chan net.Conn
	done  chan struct{}
}

func (l *tunnelListener) hand(c net.Conn) {
	select {
	case l.conns <- c:
	case <-l.done:
		_ = c.Close()
	}
}

func (l *tunnelListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *tunnelListener) Close() error   { close(l.done); return nil }
func (l *tunnelListener) Addr() net.Addr { return &net.UnixAddr{Name: "tunnel", Net: "unix"} }

// forward sends a request to the node it is for, if the page may.
func (p *loopback) forward(w http.ResponseWriter, r *http.Request, to place) {
	l := p.hub.running(to.browser)
	if l == nil {
		http.Error(w, "browser not running", http.StatusBadGateway)
		return
	}
	label := labelOf(to.host)
	if label == "" && bareLocal(to.host) {
		label = askingLabel(r.Header) // no guess: nodes would mix
		if label == "" {
			http.Error(w, "localhost is ambiguous in a shared browser: open the page from the employee's own tab", http.StatusBadGateway)
			return
		}
	}
	if _, ok := l.nodeOf(r.Context(), label); !ok {
		http.Error(w, "no employee on that machine uses this browser", http.StatusBadGateway)
		return
	}
	if crossSite(r, label) {
		http.Error(w, "blocked: a page of another site may not call a local service", http.StatusForbidden)
		return
	}
	l.touch()
	p.proxy.ServeHTTP(w, r.WithContext(contextWith(r, route{browser: to.browser, label: label, port: to.port})))
}

// askingLabel is the host label of the page that asks, by its Origin or Referer.
func askingLabel(h http.Header) string {
	for _, k := range []string{"Origin", "Referer"} {
		if label := labelOf(hostOf(h.Get(k))); label != "" {
			return label
		}
	}
	return ""
}

// crossSite reports a request a page outside the node's local pages may not make: anything but
// going there (a link, a sign-in coming back). A form or a frame would let any web page post to the
// machine's services. WebSockets carry no Sec-Fetch headers, only an Origin.
func crossSite(r *http.Request, label string) bool {
	h, origin := r.Header, r.Header.Get("Origin")
	from := labelOf(hostOf(origin))
	if h.Get("Upgrade") != "" {
		return from != label
	}
	navigates := h.Get("Sec-Fetch-Mode") == "navigate"
	if navigates && h.Get("Sec-Fetch-Dest") == "document" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		return false
	}
	redirected := navigates && origin == "null" // a form to bare localhost (rewrite.go): its Referer tells
	if origin != "" && !redirected {
		return from != label
	}
	switch h.Get("Sec-Fetch-Site") {
	case "same-origin", "same-site", "none":
		return false
	}
	return labelOf(hostOf(h.Get("Referer"))) != label
}

type routeKey struct{}

type route struct {
	browser, label string
	port           int
}

func contextWith(r *http.Request, to route) context.Context {
	return context.WithValue(r.Context(), routeKey{}, to)
}

func (r route) host() string { return fmt.Sprintf("%s.%s:%d", r.label, r.browser, r.port) }

// rewriteRequest makes the request look as if the page were on the node itself.
func rewriteRequest(p *httputil.ProxyRequest) {
	to := p.In.Context().Value(routeKey{}).(route)
	p.Out.URL = &url.URL{Scheme: "http", Host: to.host(), Path: p.In.URL.Path, RawPath: p.In.URL.RawPath, RawQuery: p.In.URL.RawQuery}
	p.Out.Header.Del(headerBrowser) // inside a tunnel the page wrote it
	p.Out.Host = "localhost:" + strconv.Itoa(to.port)
	for _, k := range []string{"Origin", "Referer"} {
		if v := p.Out.Header.Get(k); labelOf(hostOf(v)) == to.label {
			p.Out.Header.Set(k, toBare(v))
		}
	}
}

// rewriteResponse undoes it: addresses the browser follows or compares get the node's name back.
func rewriteResponse(resp *http.Response) error {
	to := resp.Request.Context().Value(routeKey{}).(route)
	h := resp.Header
	for _, k := range []string{"Location", "Access-Control-Allow-Origin"} {
		if v := h.Get(k); v != "" {
			h.Set(k, toLabelled(v, to.label))
		}
	}
	cookies := h["Set-Cookie"]
	for i, c := range cookies {
		cookies[i] = localhostOnly.ReplaceAllString(c, "$2")
	}
	return nil
}

func nodeError(w http.ResponseWriter, _ *http.Request, err error) {
	var d *dialError
	if errors.As(err, &d) {
		http.Error(w, d.Error(), http.StatusBadGateway)
		return
	}
	http.Error(w, "the connection to the employee's machine broke", http.StatusBadGateway)
}
