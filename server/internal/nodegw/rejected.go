package nodegw

import (
	"context"
	"encoding/json"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Rejection is a console command the daemon refused: an error frame whose ref_id is the
// command's envelope id (the daemon answers a failed command with sendError(frame.id, …)).
type Rejection struct {
	Type      string
	SessionID string // session commands only
	OpenGen   int
	Code      string // protocol.ProtocolErrorCode: busy, unknown_session, …
	Message   string
}

// Rejecter is implemented by a Handler that acts on commands the daemon refused (a session.open
// refused while the node drains for an upgrade, a session.send to a session the node lost).
type Rejecter interface {
	CommandRejected(ctx context.Context, node store.Node, r Rejection) error
}

// commandRejected marks the command an error frame refers to failed (with the error as its
// result) and hands it to the Rejecter. Frames without a ref_id, or naming no command of this
// node (an inbound frame the console sent no command for), are only logged by the caller.
func (g *Gateway) commandRejected(ctx context.Context, node store.Node, e *protocol.ProtocolError) error {
	if e.RefID == nil || *e.RefID == "" {
		return nil
	}
	var c nodeCommand
	err := core.MapErr(commands(ctx, g.core.Pool, node.ID).Where("env_id = ?", *e.RefID).
		Select("seq, type, session_id, open_gen").Take(&c).Error)
	if err == core.ErrNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	r := Rejection{Type: c.Type, SessionID: deref(c.SessionID), OpenGen: derefInt(c.OpenGen), Code: string(e.Code), Message: deref(e.Message)}
	result, _ := json.Marshal(map[string]string{"code": r.Code, "message": r.Message})
	if err := commands(ctx, g.core.Pool, node.ID).Where("seq = ?", c.Seq).
		Updates(map[string]any{"status": "failed", "result": result}).Error; err != nil {
		return err
	}
	if h, ok := g.handler.(Rejecter); ok {
		return h.CommandRejected(ctx, node, r)
	}
	return nil
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
