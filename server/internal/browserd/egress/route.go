package egress

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"golang.org/x/net/proxy"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/sock"
)

const (
	dialTimeout    = 10 * time.Second // one address
	connectTimeout = 30 * time.Second // the whole way, through an upstream proxy too
	maxConnectHead = 64 << 10
)

var proxyPorts = map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}

// mailPorts are closed: a taken-over browser would send spam from this machine's address.
var mailPorts = map[string]bool{"25": true, "465": true, "587": true}

// ParseProxy checks an upstream proxy address. Its errors never contain the address: it may hold a password.
func ParseProxy(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil {
		return nil, errors.New("the proxy is not a valid URL")
	}
	if proxyPorts[u.Scheme] == "" || u.Hostname() == "" {
		return nil, errors.New("the proxy must be http://, https://, socks5:// or socks5h:// with a host")
	}
	return u, nil
}

// dialFunc connects to an address that has already been checked.
type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// direct dials names and addresses the policy allows, connecting to the very address it checked.
type direct struct {
	policy *Policy
	dial   dialFunc
}

func (d direct) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if mailPorts[port] {
		return nil, ErrDenied
	}
	addrs, err := d.policy.Resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, a := range addrs {
		conn, err := d.dialOne(ctx, network, net.JoinHostPort(a.String(), port))
		if err == nil {
			return conn, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}

func (d direct) dialOne(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	return d.dial(ctx, network, addr)
}

// route is one browser's way out: direct, or through its upstream proxy.
type route struct {
	direct direct
	proxy  *url.URL // nil = direct
}

func (r route) proxyAddr() string {
	port := r.proxy.Port()
	if port == "" {
		port = proxyPorts[r.proxy.Scheme]
	}
	return net.JoinHostPort(r.proxy.Hostname(), port)
}

func (r route) httpProxy() bool {
	return r.proxy != nil && (r.proxy.Scheme == "http" || r.proxy.Scheme == "https")
}

// tunnel opens a connection to addr.
func (r route) tunnel(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if r.proxy == nil {
		return r.direct.DialContext(ctx, network, addr)
	}
	addr, err := r.target(ctx, addr)
	if err != nil {
		return nil, err
	}
	if r.httpProxy() {
		return r.connect(ctx, addr)
	}
	return r.socks(ctx, addr)
}

// target is what the upstream proxy is asked for: no mail ports, literal addresses must pass the policy, and
// socks5:// (unlike socks5h://) means names are resolved here.
func (r route) target(ctx context.Context, addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if mailPorts[port] {
		return "", ErrDenied
	}
	if _, err := netip.ParseAddr(host); err != nil && r.proxy.Scheme != "socks5" {
		return addr, nil
	}
	addrs, err := r.direct.policy.Resolve(ctx, host)
	if err != nil {
		return "", err
	}
	return net.JoinHostPort(addrs[0].String(), port), nil
}

func (r route) socks(ctx context.Context, addr string) (net.Conn, error) {
	var auth *proxy.Auth
	if u := r.proxy.User; u != nil {
		password, _ := u.Password()
		auth = &proxy.Auth{User: u.Username(), Password: password}
	}
	d, err := proxy.SOCKS5("tcp", r.proxyAddr(), auth, nil)
	if err != nil {
		return nil, err
	}
	conn, err := r.direct.DialContext(ctx, "tcp", r.proxyAddr())
	if err != nil {
		return nil, err
	}
	// Not DialContext: the connection it returns cannot be closed for writing only.
	if _, err := d.(socksHandshaker).DialWithConn(ctx, conn, "tcp", addr); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// socksHandshaker is what proxy.SOCKS5 returns.
type socksHandshaker interface {
	DialWithConn(ctx context.Context, c net.Conn, network, address string) (net.Addr, error)
}

func (r route) connect(ctx context.Context, addr string) (net.Conn, error) {
	conn, err := r.direct.DialContext(ctx, "tcp", r.proxyAddr())
	if err != nil {
		return nil, err
	}
	if r.proxy.Scheme == "https" {
		conn = tls.Client(conn, &tls.Config{ServerName: r.proxy.Hostname()})
	}
	h := http.Header{}
	if u := r.proxy.User; u != nil {
		password, _ := u.Password()
		h.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(u.Username()+":"+password)))
	}
	return connectVia(ctx, conn, addr, h)
}

// newTransport is a transport with little to hold: all browsers share this process's memory.
func newTransport(dial dialFunc) *http.Transport {
	return &http.Transport{DialContext: dial, DisableCompression: true, IdleConnTimeout: 30 * time.Second,
		MaxIdleConns: 32, MaxResponseHeaderBytes: 256 << 10}
}

// transport serves plain http:// requests of this route.
func (r route) transport() *http.Transport {
	t := newTransport(r.tunnel)
	if !r.httpProxy() {
		return t
	}
	t.DialContext = r.direct.DialContext
	t.Proxy = func(req *http.Request) (*url.URL, error) {
		_, err := r.target(req.Context(), net.JoinHostPort(req.URL.Hostname(), cmp.Or(req.URL.Port(), "80")))
		return r.proxy, err
	}
	return t
}

// statusError is a proxy's refusal of a CONNECT.
type statusError int

func (e statusError) Error() string { return fmt.Sprintf("CONNECT answered %d", int(e)) }

// connectVia asks the proxy behind conn for a tunnel to addr; it closes conn on failure.
func connectVia(ctx context.Context, conn net.Conn, addr string, h http.Header) (net.Conn, error) {
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	tunnel, err := handshake(conn, addr, h)
	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return tunnel, nil
}

func handshake(conn net.Conn, addr string, h http.Header) (net.Conn, error) {
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: addr}, Host: addr, Header: h}
	if err := req.Write(conn); err != nil {
		return nil, err
	}
	head := &io.LimitedReader{R: conn, N: maxConnectHead}
	br := bufio.NewReader(head)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp.StatusCode)
	}
	head.N = math.MaxInt64
	return sock.Buffered(conn, br), nil
}
