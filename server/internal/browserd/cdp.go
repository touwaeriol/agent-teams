package browserd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

func (s *Service) chrome(id string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext:       func(context.Context, string, string) (net.Conn, error) { return s.dialCDP(id) },
	}}
}

// cdpPath asks Chrome for the path of its browser-level endpoint.
func (s *Service) cdpPath(ctx context.Context, id string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1/json/version", nil)
	if err != nil {
		return "", err
	}
	resp, err := s.chrome(id).Do(req)
	if err != nil {
		return "", errNotReady
	}
	defer resp.Body.Close()
	var v struct {
		URL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&v); err != nil {
		return "", errNotReady
	}
	u, err := url.Parse(v.URL)
	if err != nil || u.Path == "" {
		return "", errNotReady
	}
	return u.EscapedPath(), nil
}

// relayCDP joins the caller's WebSocket to Chrome's browser-level endpoint, message by message:
// Chrome does not take fragmented messages.
func (s *Service) relayCDP(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	e := s.running(id)
	if e == nil {
		return errNotRunning
	}
	path, err := s.cdpPath(r.Context(), id)
	if err != nil {
		return err
	}
	chrome, _, err := websocket.Dial(r.Context(), "ws://127.0.0.1"+path, &websocket.DialOptions{HTTPClient: s.chrome(id)})
	if err != nil {
		return errNotReady
	}
	defer chrome.CloseNow()
	caller, err := websocket.Accept(w, r, nil)
	if err != nil {
		return nil // Accept has answered
	}
	defer caller.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		defer cancel()
		s.copyMessages(ctx, e, chrome, caller)
	}()
	s.copyMessages(ctx, e, caller, chrome)
	return nil
}

const (
	smallMessage = 1 << 20
	// Larger messages share this many buffers of browsers.MaxMessage, so that all browsers together
	// cannot exhaust this process. A browser gets one of them, for a limited time.
	largeMessageCount = 4
	largeMessageTime  = 30 * time.Second
)

func newLargeMessages() chan []byte {
	c := make(chan []byte, largeMessageCount)
	for range largeMessageCount {
		c <- nil // allocated when first used
	}
	return c
}

// copyMessages passes messages on until one side ends, and closes the other with the same code.
func (s *Service) copyMessages(ctx context.Context, e *entry, dst, src *websocket.Conn) {
	src.SetReadLimit(browsers.MaxMessage)
	for {
		if err := s.copyMessage(ctx, e, dst, src); err != nil {
			closeLike(dst, err)
			return
		}
	}
}

func (s *Service) copyMessage(ctx context.Context, e *entry, dst, src *websocket.Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	kind, r, err := src.Reader(ctx)
	if err != nil {
		return err
	}
	head, err := io.ReadAll(io.LimitReader(r, smallMessage+1))
	if err != nil {
		return err
	}
	if len(head) <= smallMessage {
		return dst.Write(ctx, kind, head)
	}
	defer time.AfterFunc(largeMessageTime, cancel).Stop()
	buf, done, err := s.largeBuffer(ctx, e)
	if err != nil {
		return err
	}
	defer done()
	n := copy(buf, head)
	more, err := io.ReadFull(r, buf[n:])
	if !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return err
	}
	return dst.Write(ctx, kind, buf[:n+more])
}

// largeBuffer waits for a buffer; done gives it back.
func (s *Service) largeBuffer(ctx context.Context, e *entry) (buf []byte, done func(), err error) {
	select {
	case e.largeMessage <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	select {
	case buf = <-s.largeMessages:
	case <-ctx.Done():
		<-e.largeMessage
		return nil, nil, ctx.Err()
	}
	if buf == nil {
		buf = make([]byte, browsers.MaxMessage+2) // never filled: reading on tells the end from too much
	}
	return buf, func() {
		s.largeMessages <- buf
		<-e.largeMessage
	}, nil
}

func closeLike(c *websocket.Conn, err error) {
	code := websocket.CloseStatus(err)
	if code == websocket.StatusNormalClosure || code == websocket.StatusGoingAway {
		_ = c.Close(code, "")
		return
	}
	_ = c.Close(websocket.StatusInternalError, "the other side is gone")
}
