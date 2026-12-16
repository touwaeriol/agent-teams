package orchestrator

import (
	"context"
	"slices"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
)

// Watch turns a session's live output (stream.delta, session.entries) on or off on its node.
func (o *Orchestrator) Watch(ctx context.Context, s core.AgentSession, on bool) error {
	if s.NodeID == nil {
		return nil
	}
	return o.core.InTx(ctx, func(tx *core.Tx) error { return o.watch(ctx, tx, s, on) })
}

// Rewatch turns the live output on again for those of the given sessions that are open on the
// node: a reconnected node or a reopened session does not know it is being watched.
func (o *Orchestrator) Rewatch(ctx context.Context, nodeID string, watched []string) error {
	if len(watched) == 0 {
		return nil
	}
	live, err := core.NodeLiveSessions(ctx, o.core.Pool, nodeID)
	if err != nil {
		return err
	}
	live = slices.DeleteFunc(live, func(s core.AgentSession) bool { return !slices.Contains(watched, s.ID) })
	if len(live) == 0 {
		return nil
	}
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		for _, s := range live {
			if err := o.watch(ctx, tx, s, true); err != nil {
				return err
			}
		}
		return nil
	})
}

func (o *Orchestrator) watch(ctx context.Context, tx *core.Tx, s core.AgentSession, on bool) error {
	_, err := o.gw.Enqueue(ctx, tx, *s.NodeID, nodegw.Command{Type: protocol.TypeSessionWatch,
		Body: protocol.SessionWatch{SessionID: protocol.SessionID(s.ID), On: on}, SessionID: s.ID, OpenGen: s.OpenGen})
	return err
}
