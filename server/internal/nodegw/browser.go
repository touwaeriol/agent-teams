package nodegw

import (
	"context"

	protocol "github.com/touwaeriol/agent-teams/protocol"
)

// DialBrowser sends browser.dial: the daemon connects a localhost port for a page and opens the
// stream, or answers browser.dial_result (through the handler). Unreliable: the caller times out.
func (g *Gateway) DialBrowser(ctx context.Context, nodeID string, d protocol.BrowserDial) error {
	l := g.link(nodeID)
	if l == nil || !hasFeature(l.hello.Features, FeatureBrowser) {
		return ErrOffline
	}
	return l.sendUnreliable(ctx, protocol.TypeBrowserDial, d)
}
