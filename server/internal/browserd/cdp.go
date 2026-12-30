package browserd

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"

	"github.com/coder/websocket"
)

// maxCDPMessage bounds one CDP message; snapshots and screenshots of long pages take several MB.
const maxCDPMessage = 64 << 20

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
	if !s.live(id) {
		return errNotFound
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
		copyMessages(ctx, chrome, caller)
	}()
	copyMessages(ctx, caller, chrome)
	return nil
}

// copyMessages passes messages on until one side ends, and closes the other with the same code.
func copyMessages(ctx context.Context, dst, src *websocket.Conn) {
	src.SetReadLimit(maxCDPMessage)
	for {
		kind, data, err := src.Read(ctx)
		if err != nil {
			closeLike(dst, err)
			return
		}
		if err := dst.Write(ctx, kind, data); err != nil {
			return
		}
	}
}

func closeLike(c *websocket.Conn, err error) {
	code := websocket.CloseStatus(err)
	if code == websocket.StatusNormalClosure || code == websocket.StatusGoingAway {
		_ = c.Close(code, "")
		return
	}
	_ = c.Close(websocket.StatusInternalError, "the other side is gone")
}
