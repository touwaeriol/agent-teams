package engine_test

import (
	"context"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestReportResendsLostSend (G3): the lead's message to the dev reached a daemon that never
// acked it before restarting (new epoch: the console marks it expired). When the restarted
// daemon reports the session parked, the console queues the send again under the same msg_id,
// only once however often the session is reported, and never a message already delivered.
// A send acked long ago but still undelivered (lost in the daemon's memory) is sent again too.
func TestReportResendsLostSend(t *testing.T) {
	tm := startTeam(t)
	pool, ctx := tm.w.e.Core.Pool, tm.w.ctx
	tm.n.Close()
	n := tm.w.connect(tm.token, nodetest.Options{NoAck: true, AckedCmdSeq: tm.n.AckedCmd(), LastSeq: tm.n.LastSeq()})
	tm.dev.node, tm.lead.node, tm.n = n, n, n

	tm.lead.mustCall("send_message", map[string]any{"to": "dev-1", "text": "看一下日志"})
	lost, _ := waitSend(t, n, "看一下日志")
	status := func(msgID protocol.MsgID) string {
		t.Helper()
		var s string
		if err := store.QueryRow(ctx, pool, `SELECT status FROM at_node_commands WHERE idem_key = $1`, "session.send:"+string(msgID)).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	tm.restart(t)
	if got := status(lost.MsgID); got != "expired" {
		t.Fatalf("unacked send after the epoch change: %s", got)
	}
	resent := func() protocol.SessionSend {
		t.Helper()
		s, _ := waitSend(t, tm.n, "看一下日志")
		if s.MsgID != lost.MsgID || s.SessionID != protocol.SessionID(tm.dev.session) {
			t.Fatalf("resent %+v, want msg_id %s", s, lost.MsgID)
		}
		return s
	}
	noResend := func(why string) {
		t.Helper()
		wctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if f, err := tm.n.Wait(wctx, protocol.TypeSessionSend, tm.dev.mine); err == nil {
			t.Fatalf("send queued again (%s): %s", why, f.Body)
		}
	}

	tm.report(t)
	resent()
	tm.report(t) // the resend is acked and recent: not queued again
	noResend("second report")

	// Acked long ago, still undelivered: the daemon lost it.
	if _, err := store.Exec(ctx, pool, `UPDATE at_node_commands SET acked_at = now() - interval '2 minutes' WHERE idem_key = $1`,
		"session.send:"+string(lost.MsgID)); err != nil {
		t.Fatal(err)
	}
	tm.report(t)
	s := resent()
	tm.dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: s.SessionID, MsgID: s.MsgID})

	// Delivered: an expired command of it is left alone.
	if _, err := store.Exec(ctx, pool, `UPDATE at_node_commands SET status = 'expired' WHERE idem_key = $1`,
		"session.send:"+string(lost.MsgID)); err != nil {
		t.Fatal(err)
	}
	tm.report(t)
	noResend("delivered")
	if got := status(lost.MsgID); got != "expired" {
		t.Fatalf("delivered send's command: %s", got)
	}
}
