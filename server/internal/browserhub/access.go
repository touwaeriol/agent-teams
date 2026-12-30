package browserhub

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/auth"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// What a daemon may do for a session: a key of ten minutes, checked against the session again on
// every use, and every open connection cut once the session is over.

// errKey: no such key, or its session is not what it was signed for any more.
var errKey = errors.New("browser session key rejected")

// grant is what a key stands for. The cache keeps it under the key's hash, so a restart of the
// console does not take the employees' browsers away.
type grant struct {
	Session string `json:"session"`
	Gen     int    `json:"gen"`
	Node    string `json:"node"`
	Token   string `json:"token"` // hash of the node token it was asked for with
}

func grantKey(key string) string { return "browser:key:" + auth.HashToken(key) }

// IssueKey signs a session key for the node that authenticated with tokenHash; ErrNotFound unless
// the session is live there in that generation.
func (h *Hub) IssueKey(ctx context.Context, nodeID, tokenHash, sessionID string, gen int) (browsers.Key, error) {
	if !h.Available(ctx) {
		return browsers.Key{}, browsers.ErrUnavailable
	}
	g := grant{Session: sessionID, Gen: gen, Node: nodeID, Token: tokenHash}
	if _, err := h.holder(ctx, g); err != nil {
		if errors.Is(err, errKey) {
			err = browsers.ErrNotFound
		}
		return browsers.Key{}, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return browsers.Key{}, err
	}
	k := browsers.Key{Key: "atb_" + base64.RawURLEncoding.EncodeToString(raw), ExpiresAt: time.Now().Add(browsers.KeyTTL).UTC()}
	return k, h.KV.Set(ctx, grantKey(k.Key), string(asJSON(g)), browsers.KeyTTL)
}

// Access is a checked session key: the employee it is for.
type Access struct {
	grant grant
	emp   employee
}

// Open checks a session key.
func (h *Hub) Open(ctx context.Context, key string) (Access, error) {
	if key == "" {
		return Access{}, errKey
	}
	raw, ok, err := h.KV.Get(ctx, grantKey(key))
	if err != nil {
		return Access{}, err
	}
	var g grant
	if !ok || json.Unmarshal([]byte(raw), &g) != nil {
		return Access{}, errKey
	}
	e, err := h.holder(ctx, g)
	return Access{grant: g, emp: e}, err
}

// holder is the grant's employee, errKey unless its session still runs on that node in that
// generation and the node's token still stands.
func (h *Hub) holder(ctx context.Context, g grant) (employee, error) {
	e, err := h.employee(ctx, g.Session)
	if errors.Is(err, browsers.ErrNotFound) {
		return e, errKey
	}
	if err != nil {
		return e, err
	}
	if e.Ended || e.NodeID != g.Node || e.Gen != g.Gen {
		return e, errKey
	}
	ok, err := h.Nodes.TokenStillValid(ctx, g.Node, g.Token)
	if err == nil && !ok {
		err = errKey
	}
	return e, err
}

// conn is an open connection of a daemon.
type conn struct {
	Access
	relay bool // CDP; else a localhost stream
	cut   func(reason string)
}

func (h *Hub) hold(c *conn) (release func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.conns[c] = struct{}{}
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.conns, c)
	}
}

func (h *Hub) cutWhere(reason string, match func(*conn) bool) {
	h.mu.Lock()
	var hit []*conn
	for c := range h.conns {
		if match(c) {
			hit = append(hit, c)
		}
	}
	h.mu.Unlock()
	for _, c := range hit {
		go c.cut(reason)
	}
}

// recheck cuts the connections whose key would not be accepted any more. A database that does not
// answer cuts nothing.
func (h *Hub) recheck(ctx context.Context) {
	h.mu.Lock()
	grants := map[grant]bool{}
	for c := range h.conns {
		grants[c.grant] = false
	}
	h.mu.Unlock()
	for g := range grants {
		_, err := h.holder(ctx, g)
		grants[g] = errors.Is(err, errKey)
	}
	h.cutWhere("the session ended", func(c *conn) bool { return grants[c.grant] })
}

// Upload copies a file of the employee's node into the session's browser and remembers its path:
// the relay lets the session use no other.
func (h *Hub) Upload(ctx context.Context, a Access, name string, r io.Reader) (browsers.UploadedFile, error) {
	l, err := h.connected(ctx, a)
	if err != nil {
		return browsers.UploadedFile{}, err
	}
	path, err := h.Service.Upload(ctx, l.b.ID, name, r)
	if err != nil {
		return browsers.UploadedFile{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.uploads[path] = a.emp.ID
	l.used = time.Now()
	return browsers.UploadedFile{Path: path}, nil
}

// Download reads a file a page of the session downloaded; closing it after the end removes it.
func (h *Hub) Download(ctx context.Context, a Access, guid string) (io.ReadCloser, error) {
	l, err := h.connected(ctx, a)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	mine := l.downloads[guid] == a.emp.ID
	l.mu.Unlock()
	if !mine {
		return nil, browsers.ErrNotFound
	}
	r, err := h.Service.Download(ctx, l.b.ID, guid)
	if err != nil {
		return nil, err
	}
	return &takenFile{ReadCloser: r, remove: func() {
		dctx, cancel := background()
		defer cancel()
		_ = h.Service.DeleteDownload(dctx, l.b.ID, guid)
	}}, nil
}

// takenFile removes its source once it was read to the end.
type takenFile struct {
	io.ReadCloser
	remove func()
	ended  bool
}

func (f *takenFile) Read(p []byte) (int, error) {
	n, err := f.ReadCloser.Read(p)
	f.ended = f.ended || errors.Is(err, io.EOF)
	return n, err
}

func (f *takenFile) Close() error {
	err := f.ReadCloser.Close()
	if f.ended {
		f.remove()
	}
	return err
}

// connected is the running browser the session works in; files make no sense in another.
func (h *Hub) connected(ctx context.Context, a Access) (*live, error) {
	b, err := h.SessionBrowser(ctx, a.emp.ID)
	if err != nil {
		return nil, err
	}
	l := h.running(b.ID)
	if l == nil || b.External {
		return nil, browsers.ErrNotRunning
	}
	return l, nil
}
