package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The users' WebSockets (voice input, a browser's live view). A page can't set headers on a
// WebSocket, so what proves the user rides in the subprotocol list next to the route's own protocol,
// the one the server answers with: csrf.<agent_teams_csrf cookie> beside the session cookie, or
// bearer.<session token> from the desktop and mobile clients, which have no cookie. With a cookie
// the Origin must match the host (coder/websocket's default check).

const (
	socketCSRFPrefix   = "csrf."
	socketBearerPrefix = "bearer."
)

// socketRoutes are the route patterns registered with Socket.
var socketRoutes sync.Map

// Socket registers a user's WebSocket route; its handler starts with SocketAccess. No other route
// takes a session token from the subprotocols.
func Socket(r gin.IRoutes, path string, h gin.HandlerFunc) {
	socketRoutes.Store(path, true)
	r.GET(path, h)
}

func isSocketRoute(route string) bool {
	_, ok := socketRoutes.Load(route)
	return ok
}

// socketToken is what follows prefix in the offered subprotocols (empty = not offered).
func socketToken(r *http.Request, prefix string) string {
	for _, h := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, p := range strings.Split(h, ",") {
			if tok, ok := strings.CutPrefix(strings.TrimSpace(p), prefix); ok && tok != "" {
				return tok
			}
		}
	}
	return ""
}

// SocketAccess checks the user behind a WebSocket request (signed in, and csrf.<token> among the
// subprotocols it offers unless it came with a bearer token) and returns how to accept it.
func SocketAccess(r *http.Request, protocol string) (*websocket.AcceptOptions, error) {
	p, err := requireUser(r.Context())
	if err != nil {
		return nil, err
	}
	accept := &websocket.AcceptOptions{Subprotocols: []string{protocol}}
	if p.Bearer {
		accept.OriginPatterns = []string{"*"}
		return accept, nil
	}
	if !socketCSRF(r, p.Session.CSRFSecret) {
		return nil, fail(http.StatusForbidden, "csrf", "安全校验失败，请刷新页面后重试")
	}
	return accept, nil
}

// socketCSRF finds csrf.<token> among the offered subprotocols and checks it against the session.
func socketCSRF(r *http.Request, secret string) bool {
	tok := socketToken(r, socketCSRFPrefix)
	return secret != "" && tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(secret)) == 1
}

// StillSignedIn reports whether the session a WebSocket was opened with is still good: it stays open
// long after that was checked. A database that does not answer signs nobody out.
func StillSignedIn(ctx context.Context, s *store.Store) bool {
	p := principalOf(ctx)
	if p == nil {
		return false
	}
	_, _, err := s.SessionUser(ctx, p.Session.TokenHash)
	return !errors.Is(err, store.ErrNotFound)
}
