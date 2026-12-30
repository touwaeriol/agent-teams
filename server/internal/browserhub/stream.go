package browserhub

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// A TCP connection to a port of a node: browser.dial asks the daemon for it, which connects and
// opens /nodes/browser/streams/{id} with the session's key; the two are joined here.

// dial is a browser.dial that waits for its stream.
type dial struct {
	session string
	node    string
	got     chan net.Conn
	failed  chan string
	over    chan struct{} // nobody waits any more
}

// dialError is why a port of the node could not be reached, as the page shows it.
type dialError struct {
	port int
	why  string
}

func (e *dialError) Error() string {
	return fmt.Sprintf("localhost:%d on the employee's machine: %s", e.port, e.why)
}

var dialReasons = map[protocol.BrowserDialResultError]string{
	protocol.BrowserDialResultErrorRefused: "nothing listens on this port",
	protocol.BrowserDialResultErrorTimeout: "the port does not answer",
}

// dialNode is the transport's dialer; addr is a route's host.
func (h *Hub) dialNode(ctx context.Context, _, addr string) (net.Conn, error) {
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		return nil, err
	}
	label, id, _ := strings.Cut(host, ".")
	fail := func(why string) (net.Conn, error) { return nil, &dialError{port, why} }
	l := h.running(id)
	if l == nil {
		return fail("the browser stopped")
	}
	e, ok := l.nodeOf(ctx, label)
	if !ok {
		return fail("no employee there uses this browser")
	}
	stream := core.NewID("bst")
	d := &dial{session: e.ID, node: e.NodeID, got: make(chan net.Conn), failed: make(chan string, 1), over: make(chan struct{})}
	h.mu.Lock()
	h.dials[stream] = d
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.dials, stream)
		h.mu.Unlock()
		close(d.over)
	}()
	err = h.Nodes.DialBrowser(ctx, e.NodeID, protocol.BrowserDial{StreamID: protocol.BrowserStreamID(stream),
		SessionID: protocol.SessionID(e.ID), Port: port})
	if err != nil {
		return fail("the machine is offline")
	}
	t := time.NewTimer(h.cfg.DialWait)
	defer t.Stop()
	select {
	case c := <-d.got:
		return c, nil
	case why := <-d.failed:
		return fail(why)
	case <-t.C:
		return fail("the machine did not answer in time")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// DialFailed is browser.dial_result.
func (h *Hub) DialFailed(nodeID string, m *protocol.BrowserDialResult) {
	h.mu.Lock()
	d := h.dials[string(m.StreamID)]
	h.mu.Unlock()
	if d == nil || d.node != nodeID || d.session != string(m.SessionID) {
		return
	}
	why := dialReasons[m.Error]
	if why == "" {
		why = "could not connect"
	}
	select {
	case d.failed <- why:
	default:
	}
}

// take hands the dial to the one stream that may answer it.
func (h *Hub) take(stream string, a Access) *dial {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.dials[stream]
	if d == nil || d.session != a.emp.ID || d.node != a.grant.Node {
		return nil
	}
	delete(h.dials, stream)
	return d
}

// ServeStream joins the daemon's connection to a localhost port with the browser's.
func (h *Hub) ServeStream(w http.ResponseWriter, r *http.Request, a Access, stream string) {
	d := h.take(stream, a)
	if d == nil {
		http.Error(w, "unknown stream", http.StatusNotFound)
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(browsers.MaxMessage)
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	c := &streamConn{Conn: websocket.NetConn(ctx, ws, websocket.MessageBinary), closed: make(chan struct{})}
	release := h.hold(&conn{Access: a, cut: func(string) { cancel(); _ = c.Close() }})
	defer release()
	select {
	case d.got <- c:
	case <-d.over: // too late
		return
	}
	<-c.closed // the handler must outlive the connection it was upgraded from
}

// streamConn tells the handler when the transport is done with it.
type streamConn struct {
	net.Conn
	once   sync.Once
	closed chan struct{}
}

func (c *streamConn) Close() error {
	err := net.ErrClosed
	c.once.Do(func() {
		err = c.Conn.Close()
		close(c.closed)
	})
	return err
}
