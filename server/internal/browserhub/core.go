package browserhub

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/browserd/shim"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/fanout"
	"github.com/touwaeriol/agent-teams/server/internal/kv"
	"github.com/touwaeriol/agent-teams/server/internal/publicip"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

const (
	writeTimeout  = 30 * time.Second
	startTimeout  = 75 * time.Second // the service gives a container 60 s
	stopTimeout   = 45 * time.Second
	attachTimeout = 15 * time.Second // connecting to Chrome and setting it up
	dbTimeout     = 10 * time.Second
	healthTTL     = 3 * time.Second
	choiceTTL     = 30 * 24 * time.Hour // how long a session's choice of browser is remembered
)

// Config holds the hub's limits; zero values take the defaults.
type Config struct {
	Dir         string         // the directory shared with the browser service; "" = no localhost listener
	DownloadDir string         // where Chrome puts downloads, as it sees it (shim.DownloadDir)
	Deny        []netip.Prefix // public addresses an external browser may not have: this machine's
	IdleAfter   time.Duration  // a browser nobody uses is stopped after this (15 min)
	Stuck       time.Duration  // a command without an answer keeps its browser from idling this long (1 h)
	EnsureWait  time.Duration  // how long Ensure waits for a start before it answers "starting" (5 s)
	ReadyWait   time.Duration  // how long an employee's first command waits for its browser (25 s; agent-browser gives up at 30)
	DialWait    time.Duration  // how long a node has to connect a localhost port (10 s)
	Recheck     time.Duration  // how often open connections are checked against their session (30 s)
	Reconnect   time.Duration  // pause between tries to get a lost browser back (2 s, 15 tries)
	KeepTaken   time.Duration  // how long a download stays after a node read it: the last bytes may be lost on the way (5 min)
	Resolver    interface {    // resolves an external browser's host (net.DefaultResolver)
		LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
	}
	MaxPerUser int // containers one user may run at once; more wait in the queue (4)
	// Public replaces publicip.Is with Deny (tests: an external browser on loopback). Without Deny it
	// stays nil: this machine's own addresses could not be told apart, so nothing external is used.
	Public func(netip.Addr) bool
}

func (c Config) withDefaults() Config {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&c.IdleAfter, 15*time.Minute)
	def(&c.Stuck, time.Hour)
	def(&c.EnsureWait, 5*time.Second)
	def(&c.ReadyWait, 25*time.Second)
	def(&c.DialWait, 10*time.Second)
	def(&c.Recheck, 30*time.Second)
	def(&c.Reconnect, 2*time.Second)
	def(&c.KeepTaken, 5*time.Minute)
	if c.MaxPerUser <= 0 {
		c.MaxPerUser = 4
	}
	if c.DownloadDir == "" {
		c.DownloadDir = shim.DownloadDir
	}
	if c.Public == nil && len(c.Deny) > 0 {
		deny := c.Deny
		c.Public = func(a netip.Addr) bool { return publicip.Is(a, deny) }
	}
	return c
}

// Nodes is what the hub needs of the node gateway.
type Nodes interface {
	DialBrowser(ctx context.Context, nodeID string, d protocol.BrowserDial) error
	TokenStillValid(ctx context.Context, nodeID, tokenHash string) (bool, error)
}

// Deps are what the hub uses.
type Deps struct {
	Store   *store.Store
	KV      kv.KV
	Vault   *credvault.Vault
	Service browsers.Service
	Nodes   Nodes
	Fan     *fanout.Hub
	Log     *slog.Logger
	Cfg     Config
	// Changed tells a project's pages to fetch their browsers again: kept in the event log, or only
	// sent to the pages that are open (a tab's title changes all the time).
	Changed func(ctx context.Context, projectID string, kept bool, payload any)
	// EmployeeTab hears of every tab an employee gets, never of the user's own.
	EmployeeTab func(ctx context.Context, t browsers.Tab) error
}

// Hub is the one Browsers of a console. It holds the running browsers' connections in memory: the
// console that listens on loopback.sock must be the one the daemons and the pages talk to.
type Hub struct {
	Deps
	cfg Config

	wake chan struct{} // a slot came free or a browser was queued

	mu      sync.Mutex
	live    map[string]*live         // running and connected, by browser id
	starts  map[string]chan struct{} // being started; closed when settled
	settled chan struct{}            // closed and replaced whenever a start settles
	conns   map[*conn]struct{}       // the daemons' open connections
	dials   map[string]*dial         // browser.dial waiting for the node, by stream id
	cdps    map[string]int           // session → its CDP connections
	last    map[string]string        // session → the tab it worked in last
	seen    map[string]seenSession   // sessions looked up a moment ago (localhost requests)

	shareMu  sync.Mutex
	admitted map[string]string // browsers being started that count for their user's share: id → user

	warnOnce sync.Once
	healthMu sync.Mutex
	healthAt time.Time
	up       atomic.Bool
}

var _ Browsers = (*Hub)(nil)

// New builds the hub; Run starts it.
func New(d Deps) *Hub {
	if d.Changed == nil {
		d.Changed = func(context.Context, string, bool, any) {}
	}
	if d.EmployeeTab == nil {
		d.EmployeeTab = func(context.Context, browsers.Tab) error { return nil }
	}
	return &Hub{Deps: d, cfg: d.Cfg.withDefaults(), wake: make(chan struct{}, 1), live: map[string]*live{},
		starts: map[string]chan struct{}{}, settled: make(chan struct{}), conns: map[*conn]struct{}{},
		dials: map[string]*dial{}, cdps: map[string]int{}, admitted: map[string]string{}, last: map[string]string{}, seen: map[string]seenSession{}}
}

// Available implements Browsers.
func (h *Hub) Available(ctx context.Context) bool {
	h.healthMu.Lock()
	defer h.healthMu.Unlock()
	if time.Since(h.healthAt) < healthTTL {
		return h.up.Load()
	}
	hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), healthTTL)
	defer cancel()
	h.up.Store(h.Service.Healthy(hctx) == nil)
	h.healthAt = time.Now()
	if h.up.Load() && h.cfg.Public == nil {
		h.warnOnce.Do(func() {
			h.Log.Warn("BROWSER_DENY is empty: projects cannot use a browser of their own. Set it to this machine's public addresses")
		})
	}
	return h.up.Load()
}

// Offered is Available without asking: the last answer, for code inside a transaction.
func (h *Hub) Offered() bool { return h.up.Load() }

// Run keeps the hub going until ctx ends: it takes over the browsers that already run, serves
// localhost, starts queued browsers and cuts the connections of sessions that ended.
func (h *Hub) Run(ctx context.Context) {
	h.Available(ctx)
	go h.serveLoopback(ctx)
	go h.runQueue(ctx)
	go func() {
		if _, err := h.Sweep(ctx); err != nil && ctx.Err() == nil {
			h.Log.Warn("browsers not taken over", "err", err)
		}
	}()
	h.watch(ctx)
	h.closeAll()
}

// watch re-checks the daemons' connections on every hint that a session or a node's token ended.
func (h *Hub) watch(ctx context.Context) {
	ends, stopEnds := h.Fan.SubscribePrefix(core.SessionCutPrefix)
	defer stopEnds()
	revokes, stopRevokes := h.Fan.SubscribePrefix(core.SSHRevokeChannel) // nodegw.Disconnect says it here
	defer stopRevokes()
	t := time.NewTicker(h.cfg.Recheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-ends:
			h.recheck(ctx)
			go h.sessionCut(context.WithoutCancel(ctx), id)
		case <-revokes:
			h.recheck(ctx)
		case <-t.C:
			h.Available(ctx)
			h.recheck(ctx)
		}
	}
}

func (h *Hub) closeAll() {
	h.mu.Lock()
	all := make([]*live, 0, len(h.live))
	for _, l := range h.live {
		all = append(all, l)
	}
	h.mu.Unlock()
	for _, l := range all {
		l.shut()
	}
}

// running is the connection to a running browser, nil when there is none.
func (h *Hub) running(id string) *live {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.live[id]
}

func (h *Hub) kick() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// changed tells the project's pages about a browser; conversationID "" = everybody's.
func (h *Hub) changed(b browsers.Browser, conversationID string, kept bool) {
	ctx, cancel := background()
	defer cancel()
	if conversationID == "" && b.ConversationID != nil {
		conversationID = *b.ConversationID
	}
	payload := map[string]string{"browser_id": b.ID}
	if conversationID != "" {
		payload["conversation_id"] = conversationID
	}
	h.Changed(ctx, b.ProjectID, kept, payload)
}

// background is the context of a database write that must happen whatever became of the caller.
func background() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), dbTimeout)
}

func asJSON(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}
