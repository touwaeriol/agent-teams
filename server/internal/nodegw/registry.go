package nodegw

import (
	"context"
	"encoding/json"
	"time"

	"github.com/coder/websocket"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/platform"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

var _ platform.NodeRegistry = (*Gateway)(nil)

// Online reports whether the node has a live link.
func (g *Gateway) Online(nodeID string) bool { return g.link(nodeID) != nil }

// Status implements platform.NodeRegistry.
func (g *Gateway) Status(nodeID string) platform.NodeLive {
	l := g.link(nodeID)
	if l == nil {
		return platform.NodeLive{Usage: g.Usage(nodeID), Upgrade: g.upgradeView(nodeID, "")}
	}
	l.mu.Lock()
	stats := l.stats
	l.mu.Unlock()
	since := l.since
	live := platform.NodeLive{Online: true, Since: &since, Version: releaseOf(l.hello.Daemon), Protocol: 2,
		Runtimes: toMap(l.hello.Runtimes), Capacity: toMap(l.hello.Capacity), ActiveSessions: stats.ActiveSessions,
		ParkedSessions: stats.ParkedSessions, Queued: stats.Queued, Features: l.hello.Features, Usage: g.Usage(nodeID),
		Upgrade: g.upgradeView(nodeID, releaseOf(l.hello.Daemon))}
	if l.hello.Isolation != nil {
		live.Isolation = string(*l.hello.Isolation)
	}
	return live
}

// RuntimeReady reports whether the node's hello lets it run the runtime: always for runtimes
// whose login node.usage tells (runtimes.NeedsHelloReady false); otherwise the hello must report
// the runtime installed and logged in (auth other than none). False when the node is offline.
// Only for daemons without runtime_status (orchestrator nodeStates' old path): a daemon that
// reports node.runtimes is judged by at_node_runtimes instead, Antigravity included.
func (g *Gateway) RuntimeReady(nodeID, runtime string) bool {
	if !runtimes.Of(runtime).NeedsHelloReady {
		return true
	}
	l := g.link(nodeID)
	if l == nil {
		return false
	}
	return helloReady(toMap(l.hello.Runtimes), runtimes.Of(runtime).ID)
}

// helloReady: the hello's entry for the runtime exists, is not installed:false and has an auth
// other than "" or none.
func helloReady(rts map[string]any, id string) bool {
	entry, ok := rts[id].(map[string]any)
	if !ok {
		return false
	}
	if installed, ok := entry["installed"].(bool); ok && !installed {
		return false
	}
	auth, _ := entry["auth"].(string)
	return auth != "" && auth != "none"
}

// Capacity is the node's max_active_sessions (setting, else hello); 0 means no limit.
func (g *Gateway) Capacity(node store.Node) int {
	if node.MaxActiveSessions != nil {
		return *node.MaxActiveSessions
	}
	if l := g.link(node.ID); l != nil && l.hello.Capacity != nil && l.hello.Capacity.MaxActiveSessions != nil {
		return *l.hello.Capacity.MaxActiveSessions
	}
	return 0
}

func toMap(v any) map[string]any {
	raw, _ := json.Marshal(v)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return out
}

// Disconnect implements platform.NodeRegistry (token rotated, node or owner removed).
// The node's takeover history is dropped too: the token it was about is no longer valid, and a
// deleted node must not leave its entry behind.
//
// Every caller revokes the node's access (token rotated, node deleted, owner cut off), so it also
// tells every replica's SSH gateway to re-check its connections now (#55 L13): they re-read the
// node token they were opened with instead of waiting for the periodic check.
func (g *Gateway) Disconnect(ctx context.Context, nodeID, reason string) {
	g.forgetTakeovers(nodeID)
	if l := g.link(nodeID); l != nil {
		l.close(CloseUnauthorized, truncateUTF8(reason, 100))
	}
	if g.hub != nil {
		g.hub.Publish(ctx, core.SSHRevokeChannel, `{"node_id":"`+nodeID+`"}`)
	}
}

// Configure implements platform.NodeRegistry: node.config with the new settings.
func (g *Gateway) Configure(ctx context.Context, node store.Node) {
	body := protocol.NodeConfig{MaxActiveSessions: node.MaxActiveSessions, ParkAfterS: node.ParkAfterS, Isolated: &node.Isolated}
	if err := g.send(ctx, node.ID, Command{Type: protocol.TypeNodeConfig, Body: body}); err != nil {
		g.log.Warn("node.config", "node_id", node.ID, "err", err)
	}
}

// Drain implements platform.NodeRegistry.
func (g *Gateway) Drain(ctx context.Context, nodeID string, deadline time.Duration) error {
	if !g.Online(nodeID) {
		return platform.ErrNodeOffline
	}
	return g.send(ctx, nodeID, Command{Type: protocol.TypeNodeDrain, Body: protocol.NodeDrain{DeadlineS: int(deadline.Seconds())}})
}

// send enqueues one command in its own transaction.
func (g *Gateway) send(ctx context.Context, nodeID string, cmd Command) error {
	return g.core.InTx(ctx, func(tx *core.Tx) error {
		_, err := g.Enqueue(ctx, tx, nodeID, cmd)
		return err
	})
}

// CloseAll closes every link (shutdown).
func (g *Gateway) CloseAll() {
	g.mu.Lock()
	links := make([]*link, 0, len(g.links))
	for _, l := range g.links {
		links = append(links, l)
	}
	g.mu.Unlock()
	for _, l := range links {
		l.close(websocket.StatusNormalClosure, "console stopping")
	}
}
