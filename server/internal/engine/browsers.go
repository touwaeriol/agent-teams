package engine

import (
	"context"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/browserhub"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/kv"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
)

// wireBrowsers builds the employees' browsers and hooks them in: sessions are offered one, and what
// an ended task had is closed.
func (e *Engine) wireBrowsers(d Deps, vault *credvault.Vault) {
	service := d.BrowserService
	if service == nil {
		service = browsers.NewClient(d.Browser.Dir)
	}
	cache := d.KV
	if cache == nil {
		cache = kv.NewMemory()
	}
	e.Browsers = browserhub.New(browserhub.Deps{Store: d.Store, KV: cache, Vault: vault, Service: service, Nodes: e.Gateway,
		Fan: e.Fan, Log: d.Log, Cfg: d.Browser, Changed: e.browserChanged, EmployeeTab: e.employeeTab})
	e.Tools.Browsers = e.Browsers
	e.Orch.Browser = e.offerBrowser
	cleanup := e.Orch.ThreadEnded
	e.Orch.ThreadEnded = func(ctx context.Context, tx *core.Tx, threadID string) error {
		tx.AfterCommit(func(ctx context.Context) { go e.Browsers.ConversationEnded(ctx, threadID) })
		return cleanup(ctx, tx, threadID)
	}
}

func (e *Engine) browserChanged(ctx context.Context, projectID string, kept bool, payload any) {
	if kept {
		e.Events.Project(ctx, projectID, core.EvBrowser, payload)
		return
	}
	e.Events.Live(ctx, projectID, nil, core.EvBrowser, payload)
}

func (e *Engine) employeeTab(ctx context.Context, t browsers.Tab) error {
	return e.Core.InTx(ctx, func(tx *core.Tx) error {
		return e.Orch.RecordBrowser(ctx, tx, t.ConversationID, t.OwnerLabel, t.BrowserID, t.TargetID)
	})
}

// offerBrowser is session.open.browser: a node that knows browsers, while the console has them.
func (e *Engine) offerBrowser(ctx context.Context, q core.DB, nodeID string) (*protocol.SessionOpenBrowser, error) {
	if !e.Browsers.Offered() {
		return nil, nil
	}
	ok, err := core.NodeHasFeature(ctx, q, nodeID, nodegw.FeatureBrowser)
	if err != nil || !ok {
		return nil, err
	}
	return &protocol.SessionOpenBrowser{Enabled: true, HostLabel: browserhub.HostLabel(nodeID)}, nil
}
