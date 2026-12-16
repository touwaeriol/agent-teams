package nodegw

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"gorm.io/gorm/clause"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/platform"
)

// Update timeouts (architecture.md §14.3): a node that never answers the request, or a new
// release that never comes back, ends the update as failed in the view.
const (
	upgradeNoAnswer = 2 * time.Minute
	upgradeStaging  = 20 * time.Minute
	upgradeRestart  = 10 * time.Minute
)

// releaseOf is the release id a hello reports: <version>+<build>, or the bare version.
func releaseOf(d protocol.DaemonInfo) string {
	if d.Build != nil && *d.Build != "" {
		return d.Version + "+" + *d.Build
	}
	return d.Version
}

// Upgrade implements platform.NodeRegistry: node.upgrade to a daemon that runs under the launcher.
func (g *Gateway) Upgrade(ctx context.Context, nodeID string, r platform.NodeRelease, o platform.UpgradeOptions) error {
	l := g.link(nodeID)
	if l == nil {
		return platform.ErrNodeOffline
	}
	if !slices.Contains(l.hello.Features, "self_update") {
		return platform.ErrUpgradeUnsupported
	}
	mode := o.Mode
	if mode == "" {
		mode = string(protocol.NodeUpgradeModeWaitIdle)
	}
	body := protocol.NodeUpgrade{Version: r.Version, SHA256: r.SHA256, Mode: ptr(protocol.NodeUpgradeMode(mode))}
	if r.Signature != "" {
		body.Signature = ptr(r.Signature)
	}
	if o.DeadlineS > 0 {
		body.DeadlineS = ptr(o.DeadlineS)
	}
	if o.OnDeadline != "" {
		body.OnDeadline = ptr(protocol.NodeUpgradeOnDeadline(o.OnDeadline))
	}
	if err := g.send(ctx, nodeID, Command{Type: protocol.TypeNodeUpgrade, Body: body}); err != nil {
		return err
	}
	if mode == string(protocol.NodeUpgradeModeCancel) {
		return nil
	}
	now := g.now()
	g.changeUpgrade(ctx, nodeID, func(prev *platform.NodeUpgradeState) *platform.NodeUpgradeState {
		if prev != nil && prev.Target == r.Version && !upgradeOver(prev.Phase) {
			prev.Mode, prev.UpdatedAt = mode, now
			return prev
		}
		return &platform.NodeUpgradeState{Target: r.Version, Phase: "requested", Mode: mode, StartedAt: now, UpdatedAt: now}
	})
	return nil
}

func upgradeOver(phase string) bool {
	return phase == "done" || phase == "failed" || phase == "rolled_back" || phase == "cancelled"
}

// RecordUpgrade keeps a node.upgrade_result as the node's update state.
func (g *Gateway) RecordUpgrade(ctx context.Context, nodeID string, m *protocol.NodeUpgradeResult) {
	now := g.now()
	phase := "failed"
	if m.Phase != nil {
		phase = string(*m.Phase)
	} else if m.Ok {
		phase = "done"
	}
	target := ""
	if m.Version != nil {
		target = *m.Version
	}
	g.changeUpgrade(ctx, nodeID, func(st *platform.NodeUpgradeState) *platform.NodeUpgradeState {
		if st == nil || (target != "" && st.Target != target) {
			st = &platform.NodeUpgradeState{Target: target, Mode: "wait_idle", StartedAt: now}
		}
		st.Phase, st.UpdatedAt, st.Error, st.ActiveTurns = phase, now, "", 0
		if m.Error != nil {
			st.Error = truncateUTF8(*m.Error, 1000)
		}
		if m.ActiveTurns != nil {
			st.ActiveTurns = *m.ActiveTurns
		}
		return st
	})
}

// changeUpgrade rewrites at_nodes.upgrade under the row lock (#118 G6: the state outlives a
// control-plane restart). A failure only costs the view, so it is logged.
func (g *Gateway) changeUpgrade(ctx context.Context, nodeID string, next func(*platform.NodeUpgradeState) *platform.NodeUpgradeState) {
	err := g.core.InTx(ctx, func(tx *core.Tx) error {
		prev, err := lockUpgrade(ctx, tx, nodeID)
		if err != nil {
			return err
		}
		st := next(prev)
		raw, err := json.Marshal(st)
		if err != nil {
			return err
		}
		if err := nodeRow(ctx, tx, nodeID).Update("upgrade", raw).Error; err != nil {
			return err
		}
		tx.AfterCommit(func(context.Context) { g.cacheUpgrade(nodeID, st) })
		return nil
	})
	if err != nil {
		g.log.Warn("save node upgrade state", "node_id", nodeID, "err", err)
	}
}

func (g *Gateway) cacheUpgrade(nodeID string, st *platform.NodeUpgradeState) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.upgrades[nodeID] = st
}

// cachedUpgrade is the node's update state from memory; the first call reads every node's
// at_nodes.upgrade at once (a console restart), so Status costs no query per node.
func (g *Gateway) cachedUpgrade(nodeID string) *platform.NodeUpgradeState {
	g.mu.Lock()
	loaded := g.upgradesLoaded
	g.mu.Unlock()
	if !loaded {
		g.loadUpgrades()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if st := g.upgrades[nodeID]; st != nil {
		cp := *st
		return &cp
	}
	return nil
}

// loadUpgrades fills the cache from at_nodes; a state saved meanwhile in memory wins. A failure
// is retried on the next call.
func (g *Gateway) loadUpgrades() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var rows []struct {
		ID      string
		Upgrade json.RawMessage
	}
	if err := g.core.Pool.Gorm(ctx).Table("at_nodes").Select("id, upgrade").Where("upgrade IS NOT NULL").Find(&rows).Error; err != nil {
		g.log.Warn("load node upgrade states", "err", err)
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, r := range rows {
		var st platform.NodeUpgradeState
		if _, ok := g.upgrades[r.ID]; !ok && json.Unmarshal(r.Upgrade, &st) == nil {
			g.upgrades[r.ID] = &st
		}
	}
	g.upgradesLoaded = true
}

// lockUpgrade reads at_nodes.upgrade FOR UPDATE; nil when the node has none (or is gone).
func lockUpgrade(ctx context.Context, q core.DB, nodeID string) (*platform.NodeUpgradeState, error) {
	var row struct{ Upgrade json.RawMessage }
	err := core.MapErr(nodeRow(ctx, q, nodeID).Select("upgrade").Clauses(clause.Locking{Strength: "UPDATE"}).Take(&row).Error)
	if err != nil && err != core.ErrNotFound {
		return nil, err
	}
	if len(row.Upgrade) == 0 || string(row.Upgrade) == "null" {
		return nil, nil
	}
	var st platform.NodeUpgradeState
	return &st, json.Unmarshal(row.Upgrade, &st)
}

// upgradeView is the node's update state (cached at_nodes.upgrade) with the timeouts applied; nil when none.
func (g *Gateway) upgradeView(nodeID, running string) *platform.NodeUpgradeState {
	st := g.cachedUpgrade(nodeID)
	if st == nil {
		return nil
	}
	cp := *st
	if cp.Phase == "restarting" && running == cp.Target && running != "" {
		cp.Phase = "confirming" // up again on the new release, confirming itself
	}
	since := g.now().Sub(cp.UpdatedAt)
	switch {
	case cp.Phase == "requested" && since > upgradeNoAnswer:
		cp.Phase, cp.Error = "failed", "节点没有响应更新请求"
	case cp.Phase == "staging" && since > upgradeStaging:
		cp.Phase, cp.Error = "failed", "下载或安装新版本超时"
	case (cp.Phase == "restarting" || cp.Phase == "confirming") && since > upgradeRestart:
		cp.Phase, cp.Error = "failed", "新版本没有在 10 分钟内确认正常"
	}
	return &cp
}
