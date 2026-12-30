package browserhub

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// The project's own browser at an address the user entered. This process connects to it, from
// inside the machine's networks, so every connection goes to a public address: names are resolved
// here, checked, and the checked address is what is dialled (never the name again). Errors do not
// repeat the address: it may hold a secret.

var (
	errExternalPrivate = msg.Err("只能连接公网地址")
	errExternalOff     = msg.Err("服务器没有设置 BROWSER_DENY，不能使用自己的浏览器地址，请联系管理员")
	errExternalReach   = msg.Err("连不上这个地址")
	errExternalAnswer  = msg.Err("这个地址不是浏览器的 CDP 地址")
)

const externalTimeout = 15 * time.Second

func (h *Hub) externalClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{DialContext: h.dialPublic, DisableKeepAlives: true}, // no Proxy: the check would see the proxy's address
		// A redirect is not where the user pointed us.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (h *Hub) dialPublic(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, browsers.ErrBadExternal
	}
	addrs, err := h.resolve(ctx, host)
	if err != nil {
		return nil, errExternalReach
	}
	var d net.Dialer
	err = errExternalPrivate
	for _, a := range addrs {
		if !h.cfg.Public(a) {
			continue
		}
		conn, derr := d.DialContext(ctx, network, net.JoinHostPort(a.Unmap().String(), port))
		if derr == nil {
			return conn, nil
		}
		err = errExternalReach
	}
	return nil, err
}

func (h *Hub) resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	if h.cfg.Resolver != nil {
		return h.cfg.Resolver.LookupNetIP(ctx, "ip", host)
	}
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// dialExternal connects to a browser's CDP address: a WebSocket, or the HTTP address of its
// debugging port, which names the WebSocket.
func (h *Hub) dialExternal(ctx context.Context, address string) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, externalTimeout)
	defer cancel()
	if h.cfg.Public == nil {
		return nil, errExternalOff
	}
	client := h.externalClient()
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Hostname() == "" {
		return nil, browsers.ErrBadExternal
	}
	switch u.Scheme {
	case "ws", "wss":
	case "http", "https":
		if u, err = discover(ctx, client, u); err != nil {
			return nil, err
		}
	default:
		return nil, browsers.ErrBadExternal
	}
	conn, resp, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{HTTPClient: client, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		if resp != nil {
			return nil, errExternalAnswer
		}
		return nil, reason(err)
	}
	conn.SetReadLimit(browsers.MaxMessage)
	return conn, nil
}

// reason keeps an error of ours and drops the rest of what the HTTP client says.
func reason(err error) error {
	if strings.Contains(err.Error(), errExternalPrivate.Error()) {
		return errExternalPrivate
	}
	return errExternalReach
}

// discover asks the debugging port for its WebSocket address. The answer is the other side's word:
// connecting to it goes through the same check.
func discover(ctx context.Context, client *http.Client, base *url.URL) (*url.URL, error) {
	at := base.JoinPath("json", "version")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, at.String(), nil)
	if err != nil {
		return nil, browsers.ErrBadExternal
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, reason(err)
	}
	defer resp.Body.Close()
	var v struct {
		URL string `json:"webSocketDebuggerUrl"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&v) != nil {
		return nil, errExternalAnswer
	}
	u, err := url.Parse(v.URL)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Hostname() == "" {
		return nil, errExternalAnswer
	}
	if bareLocal(u.Hostname()) { // a browser behind a forwarder names itself localhost
		u.Host = base.Host
		u.Scheme = map[string]string{"http": "ws", "https": "wss"}[base.Scheme]
	}
	return u, nil
}

// TestExternal implements Browsers.
func (h *Hub) TestExternal(ctx context.Context, address string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, externalTimeout)
	defer cancel()
	ws, err := h.dialExternal(ctx, address)
	if err != nil {
		return "", err
	}
	c := newCDPClient(ws)
	go c.read(func(message) {})
	defer c.close()
	var v struct{ Product string }
	if err := c.call(ctx, "", "Browser.getVersion", nil, &v); err != nil || v.Product == "" {
		return "", errExternalAnswer
	}
	return v.Product, nil
}
