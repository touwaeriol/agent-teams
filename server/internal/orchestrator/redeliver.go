package orchestrator

import (
	"context"
	"errors"
	"strings"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// DefaultBusyRetry is how long a session.open the daemon refused with busy (it drains for an
// upgrade) waits before the session is opened again.
const DefaultBusyRetry = 45 * time.Second

// CommandRejected acts on a session command the daemon refused (nodegw.Rejecter):
//   - session.open refused with busy: the session is opened again after BusyRetry, with the
//     messages it never got, so it does not stay in opening;
//   - session.send refused with unknown_session (the node lost the session): the session is
//     opened again at once with the message. Not when the open of that generation was refused
//     with busy itself: its retry carries the message.
//
// Other refusals are only logged by the gateway.
func (o *Orchestrator) CommandRejected(ctx context.Context, _ store.Node, r nodegw.Rejection) error {
	switch {
	case r.Type == protocol.TypeSessionOpen && r.Code == string(protocol.ProtocolErrorCodeBusy):
		time.AfterFunc(o.BusyRetry, func() {
			if err := o.ReopenInFlight(context.Background(), r.SessionID, r.OpenGen); err != nil {
				o.log.Warn("reopen after busy", "session_id", r.SessionID, "open_gen", r.OpenGen, "err", err)
			}
		})
	case r.Type == protocol.TypeSessionSend && r.Code == string(protocol.ProtocolErrorCodeUnknownSession):
		if openBusy(ctx, o.core.Pool, r.SessionID, r.OpenGen) {
			return nil
		}
		return o.ReopenInFlight(ctx, r.SessionID, r.OpenGen)
	}
	return nil
}

// openBusy: the daemon refused the session.open of this generation with busy (the gateway marked
// it failed with the error as its result), so a retry is on its way.
func openBusy(ctx context.Context, q core.DB, sessionID string, gen int) bool {
	var n int64
	_ = q.Gorm(ctx).Table("at_node_commands").Where(`session_id = ? AND open_gen = ? AND type = 'session.open'
		AND status = 'failed' AND result->>'code' = ?`, sessionID, gen, string(protocol.ProtocolErrorCodeBusy)).Count(&n).Error
	return n > 0
}

// ReopenInFlight opens generation gen of a session again (resume, same node) with the messages it
// never got folded into the first message (reopenInFlight), in its own transaction. Nothing
// happens when the session moved on meanwhile (closed, or at a newer generation) or its thread
// ended. For sweeps that find a session whose messages do not arrive.
func (o *Orchestrator) ReopenInFlight(ctx context.Context, sessionID string, gen int) error {
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		s, err := core.SessionByID(ctx, tx, sessionID)
		if errors.Is(err, core.ErrNotFound) || (err == nil && s.OpenGen != gen) {
			return nil
		}
		if err != nil {
			return err
		}
		e, err := core.SubjectOf(ctx, tx, s)
		if err != nil {
			return err
		}
		if e.Observer() && s.State != "closed" {
			return o.observerLost(ctx, tx, *e.Run)
		}
		if ended, err := o.threadEnded(ctx, tx, e); err != nil || ended {
			return err
		}
		return o.reopenInFlight(ctx, tx, e, s)
	})
}

// reopenInFlight reopens s (reopen) with what was on its way to it: the first message of its
// last session.open and its undelivered session.send commands, folded into one first message.
// The session row is locked first; a session another transaction closed or reopened since s was
// read is left alone (one reopen per generation: the messages are folded only once).
func (o *Orchestrator) reopenInFlight(ctx context.Context, tx *core.Tx, e core.Employee, s core.AgentSession) error {
	cur, err := core.LockSession(ctx, tx, s.ID)
	if err != nil || cur.State == "closed" || cur.OpenGen != s.OpenGen {
		return err
	}
	return o.reopenWith(ctx, tx, e, s)
}

// reopenWith reopens s with what was on its way to it followed by more, folded into one first
// message: a session that crashed before it read its brief still gets it.
func (o *Orchestrator) reopenWith(ctx context.Context, tx *core.Tx, e core.Employee, s core.AgentSession, more ...protocol.FirstMessage) error {
	queued, err := o.inFlight(ctx, tx, s, nil)
	if err != nil {
		return err
	}
	first, err := o.fold(ctx, tx, s.ID, "", append(queued, more...))
	if err != nil {
		return err
	}
	return o.reopen(ctx, tx, e, s, first)
}

// reviveLead reopens the crashed session of a thread's lead when the thread runs again.
func (o *Orchestrator) reviveLead(ctx context.Context, tx *core.Tx, threadID string) error {
	lead, err := core.Lead(ctx, tx, threadID)
	if err != nil {
		return ignoreMissing(err)
	}
	s, err := core.LiveSession(ctx, tx, lead.ID)
	if err != nil || s.State != "crashed" {
		return ignoreMissing(err)
	}
	return o.reopenInFlight(ctx, tx, lead, s)
}

// fold merges head (a recap, "" = none) and the queued messages of session sessionID into one
// first message that takes the first queued message's msg_id (nil when there is nothing). The
// other queued messages are stamped delivered: the first message carries them (markForwarded).
func (o *Orchestrator) fold(ctx context.Context, tx *core.Tx, sessionID, head string, queued []protocol.FirstMessage) (*protocol.FirstMessage, error) {
	var texts []string
	if head != "" {
		texts = append(texts, head)
	}
	first := protocol.FirstMessage{MsgID: protocol.MsgID(core.NewID("m"))}
	for i, q := range queued {
		if i == 0 {
			first.MsgID = q.MsgID
		}
		texts = append(texts, q.Text)
		joinRefs(&first, q)
	}
	if len(texts) == 0 {
		return nil, nil
	}
	first.Text = strings.Join(texts, "\n\n---\n")
	if head == "" && len(queued) == 1 {
		first.Kind = queued[0].Kind // one message as it was sent; a merge stays a platform note
	}
	if len(queued) > 1 {
		return &first, o.markForwarded(ctx, tx, sessionID, queued[1:])
	}
	return &first, nil
}
