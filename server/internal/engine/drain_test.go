package engine_test

import (
	"context"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// drained is a thread whose dev-1 claimed t1 while the node drained for an upgrade: the daemon
// refused the dev's session.open (busy) that carried the task brief, then refused the lead's
// next message to the dev (unknown_session), like #86's t29.
type drained struct {
	*team
	dev   string // the dev's session id
	brief protocol.MsgID
	note  protocol.MsgID // the lead's message
}

const leadNote = "顺便看一下日志"

func startDrained(t *testing.T, busyRetry time.Duration) drained {
	t.Helper()
	d, open, of := draining(t, busyRetry)
	refuse(t, d.n, of.ID, protocol.ProtocolErrorCodeBusy)
	eventually(t, "open marked failed", func() bool { return d.commandStatus(protocol.TypeSessionOpen, int(open.OpenGen)) == "failed" })

	d.lead.mustCall("send_message", map[string]any{"to": "dev-1", "text": leadNote})
	send, f := waitSend(t, d.n, leadNote)
	d.note = send.MsgID
	refuse(t, d.n, f.ID, protocol.ProtocolErrorCodeUnknownSession)
	eventually(t, "send marked failed", func() bool { return d.commandStatus(protocol.TypeSessionSend, int(open.OpenGen)) == "failed" })
	return d
}

// draining builds the thread up to the dev's session.open with the brief, which the caller answers.
func draining(t *testing.T, busyRetry time.Duration) (drained, protocol.SessionOpen, nodetest.Frame) {
	t.Helper()
	w := newWorldWith(t, nil, func(e *engine.Engine) { e.Orch.BusyRetry = busyRetry })
	tm := &team{w: w, b: w.signUp("drain@example.com")}
	var node nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	tm.token = node.Token
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	tm.projectID = project.ID
	tm.n = w.connect(node.Token, nodetest.Options{})
	tm.b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Work", "brief": "do it"}, &tm.thread)
	tm.lead, _ = expectOpen(t, w, tm.n, "lead-1")
	tm.lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "todo"}}})
	tm.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "do t1", "main": "做"})

	open, of := waitOpen(t, tm.n, `"name":"dev-1"`)
	if open.FirstMessage == nil || !strings.Contains(open.FirstMessage.Text, "do t1") {
		t.Fatalf("dev open without the brief: %+v", open.FirstMessage)
	}
	return drained{team: tm, dev: string(open.SessionID), brief: open.FirstMessage.MsgID}, open, of
}

func waitOpen(t *testing.T, n *nodetest.Node, needle string) (protocol.SessionOpen, nodetest.Frame) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	f, err := n.Wait(ctx, protocol.TypeSessionOpen, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), needle) })
	if err != nil {
		t.Fatal(err)
	}
	var open protocol.SessionOpen
	if err := f.Decode(&open); err != nil {
		t.Fatal(err)
	}
	return open, f
}

func waitSend(t *testing.T, n *nodetest.Node, needle string) (protocol.SessionSend, nodetest.Frame) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	f, err := n.Wait(ctx, protocol.TypeSessionSend, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), needle) })
	if err != nil {
		t.Fatal(err)
	}
	var s protocol.SessionSend
	_ = f.Decode(&s)
	return s, f
}

// refuse answers a command like the daemon's dispatcher does when it fails: error with ref_id.
func refuse(t *testing.T, n *nodetest.Node, ref string, code protocol.ProtocolErrorCode) {
	t.Helper()
	msg := "refused by the test daemon"
	if err := n.SendUnreliable(context.Background(), protocol.TypeError, protocol.ProtocolError{Code: code, RefID: &ref, Message: &msg}); err != nil {
		t.Fatal(err)
	}
}

func (d drained) commandStatus(typ string, gen int) string {
	var status string
	_ = store.QueryRow(d.w.ctx, d.w.e.Core.Pool, `SELECT status FROM at_node_commands WHERE session_id = $1 AND type = $2
		AND open_gen = $3 ORDER BY seq DESC LIMIT 1`, d.dev, typ, gen).Scan(&status)
	return status
}

// receives opens the dev's session again on n: the brief and the lead's message arrive in its
// first message, once; the task starts and both messages count as delivered.
func (d drained) receives(t *testing.T, n *nodetest.Node) {
	t.Helper()
	open, _ := waitOpen(t, n, `"session_id":"`+d.dev+`"`)
	if open.FirstMessage == nil || open.FirstMessage.MsgID != d.brief || !strings.Contains(open.FirstMessage.Text, "do t1") ||
		!strings.Contains(open.FirstMessage.Text, leadNote) {
		t.Fatalf("reopen does not carry the brief and the lead's message: %+v", open.FirstMessage)
	}
	d.delivers(t, n, open)
}

// delivers has the dev's session of open start on n and report the brief delivered: the task
// starts, the brief and the lead's message count as delivered, and neither is sent again.
// held are messages the node delivers after the brief (session.send it held, not folded in).
func (d drained) delivers(t *testing.T, n *nodetest.Node, open protocol.SessionOpen, held ...protocol.MsgID) {
	t.Helper()
	dev := &fakeAgent{t: t, w: d.w, node: n, session: d.dev, gen: int(open.OpenGen)}
	dev.opened(open)
	for _, id := range append([]protocol.MsgID{d.brief}, held...) {
		dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: open.SessionID, MsgID: id})
	}
	eventually(t, "t1 running", func() bool {
		var status string
		_ = store.QueryRow(d.w.ctx, d.w.e.Core.Pool, `SELECT status FROM at_tasks WHERE thread_id = $1 AND id = 't1'`, d.thread.ID).Scan(&status)
		return status == "running"
	})
	for _, id := range []protocol.MsgID{d.brief, d.note} {
		if m, err := core.MessageByMsgID(d.w.ctx, d.w.e.Core.Pool, string(id)); err != nil || m.DeliveredAt == nil {
			t.Fatalf("message %s not delivered (%v)", id, err)
		}
	}
	// Only once: no other open of the session and no session.send repeating the messages.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if f, err := n.Wait(ctx, protocol.TypeSessionOpen, dev.mine); err == nil {
		t.Fatalf("session opened again: %s", f.Body)
	}
	if f, err := n.Wait(ctx, protocol.TypeSessionSend, func(f nodetest.Frame) bool {
		return strings.Contains(string(f.Body), leadNote) || strings.Contains(string(f.Body), "do t1")
	}); err == nil {
		t.Fatalf("message sent again: %s", f.Body)
	}
}

// TestDrainReconcileDeliversInFlight: after the drained daemon restarts, reconcile reopens the
// dev's session with the brief and the refused message folded into its first message (#89 N1).
func TestDrainReconcileDeliversInFlight(t *testing.T) {
	d := startDrained(t, time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if f, err := d.n.Wait(ctx, protocol.TypeSessionOpen, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), d.dev) }); err == nil {
		t.Fatalf("unknown_session after a refused open must wait for its retry: %s", f.Body)
	}
	d.n.Close()
	n2 := d.w.connect(d.token, nodetest.Options{Epoch: "e-upgraded"})
	items := []protocol.SessionReportItem{{SessionID: protocol.SessionID(d.lead.session), OpenGen: protocol.OpenGen(d.lead.gen), State: "parked", Kind: "claude"}}
	if _, err := n2.Send(d.w.ctx, protocol.TypeSessionsReport, protocol.SessionsReport{Sessions: items}); err != nil {
		t.Fatal(err)
	}
	d.receives(t, n2)
}

// TestBusyOpenRetried: while the node stays up, the refused open is sent again after BusyRetry
// with the messages the session never got; refused again, the next retry still carries them all.
func TestBusyOpenRetried(t *testing.T) {
	d := startDrained(t, 300*time.Millisecond)
	open, f := waitOpen(t, d.n, `"session_id":"`+d.dev+`"`)
	if open.FirstMessage == nil || !strings.Contains(open.FirstMessage.Text, leadNote) {
		t.Fatalf("retry without the messages: %+v", open.FirstMessage)
	}
	refuse(t, d.n, f.ID, protocol.ProtocolErrorCodeBusy)
	d.receives(t, d.n)
}

// TestUnknownSessionReopens: a session.send to a session the node lost reopens the session at
// once with the message (resume).
func TestUnknownSessionReopens(t *testing.T) {
	tm := startTeam(t)
	tm.lead.mustCall("send_message", map[string]any{"to": "dev-1", "text": leadNote})
	s, f := waitSend(t, tm.n, leadNote)
	refuse(t, tm.n, f.ID, protocol.ProtocolErrorCodeUnknownSession)
	open, _ := waitOpen(t, tm.n, `"session_id":"`+tm.dev.session+`"`)
	if open.OpenGen != 2 || open.Resume == nil || open.FirstMessage == nil || open.FirstMessage.MsgID != s.MsgID ||
		!strings.Contains(open.FirstMessage.Text, leadNote) {
		t.Fatalf("reopen %+v first %+v", open, open.FirstMessage)
	}
	tm.dev.gen = 2
	tm.dev.opened(open)
	tm.dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: open.SessionID, MsgID: s.MsgID})
	eventually(t, "delivered", func() bool {
		m, err := core.MessageByMsgID(tm.w.ctx, tm.w.e.Core.Pool, string(s.MsgID))
		return err == nil && m.DeliveredAt != nil
	})
}

// TestReconcileCarriesAckedUndelivered: a session.send the daemon acknowledged (transport) but
// never reported delivered, like t29's brief, rides in the first message of the reopen that
// reconcile does after a daemon restart lost the session.
func TestReconcileCarriesAckedUndelivered(t *testing.T) {
	tm := startTeam(t)
	tm.lead.mustCall("send_message", map[string]any{"to": "dev-1", "text": leadNote})
	s, _ := waitSend(t, tm.n, leadNote)
	eventually(t, "send acked", func() bool {
		var status string
		_ = store.QueryRow(tm.w.ctx, tm.w.e.Core.Pool, `SELECT status FROM at_node_commands WHERE type = 'session.send'
			AND body->>'msg_id' = $1`, string(s.MsgID)).Scan(&status)
		return status == "acked"
	})
	tm.n.Close()
	n2 := tm.w.connect(tm.token, nodetest.Options{Epoch: "e-restarted"})
	items := []protocol.SessionReportItem{{SessionID: protocol.SessionID(tm.lead.session), OpenGen: protocol.OpenGen(tm.lead.gen), State: "parked", Kind: "claude"}}
	if _, err := n2.Send(tm.w.ctx, protocol.TypeSessionsReport, protocol.SessionsReport{Sessions: items}); err != nil {
		t.Fatal(err)
	}
	open, _ := waitOpen(t, n2, `"session_id":"`+tm.dev.session+`"`)
	if open.FirstMessage == nil || open.FirstMessage.MsgID != s.MsgID || !strings.Contains(open.FirstMessage.Text, leadNote) {
		t.Fatalf("reopen without the acked message: %+v", open.FirstMessage)
	}
}

// TestDeferredOpenSurvivesUpgradeRestart: an upgraded daemon defers a session.open that comes
// while it drains (session.state queued, messages held) and opens it after the update's restart.
// Its sessions.report lists that session as parked (no runtime yet, manager.ts reportItem), so the
// console reconciling that restart leaves the session of the same generation alone
// (no reopen), releases it when session.opened comes, and the brief and the held message go
// through once (#94 N1).
func TestDeferredOpenSurvivesUpgradeRestart(t *testing.T) {
	d, open, _ := draining(t, time.Hour)
	gen := protocol.OpenGen(open.OpenGen)
	queued := &fakeAgent{t: t, w: d.w, node: d.n, session: d.dev, gen: int(gen)}
	queued.send(protocol.TypeSessionState, protocol.SessionState{SessionID: open.SessionID, OpenGen: &gen, State: "queued"})
	d.lead.mustCall("send_message", map[string]any{"to": "dev-1", "text": leadNote})
	send, _ := waitSend(t, d.n, leadNote)
	d.note = send.MsgID

	d.n.Close()
	n2 := d.w.connect(d.token, nodetest.Options{Epoch: "e-upgraded"})
	items := []protocol.SessionReportItem{
		{SessionID: protocol.SessionID(d.lead.session), OpenGen: protocol.OpenGen(d.lead.gen), State: "parked", Kind: "claude"},
		{SessionID: open.SessionID, OpenGen: gen, State: "parked", Kind: "claude"},
	}
	if _, err := n2.Send(d.w.ctx, protocol.TypeSessionsReport, protocol.SessionsReport{Sessions: items}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if f, err := n2.Wait(ctx, protocol.TypeSessionOpen, queued.mine); err == nil {
		t.Fatalf("a deferred session was reopened: %s", f.Body)
	}
	d.delivers(t, n2, open, d.note)
}
