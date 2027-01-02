package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// HandleOpened records session.opened: tool check → session.release, policy violation → close,
// resume_failed → handoff (protocol.md §4.2, architecture.md §10.2).
func (o *Orchestrator) HandleOpened(ctx context.Context, m *protocol.SessionOpened) error {
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		s, err := core.LockSession(ctx, tx, string(m.SessionID))
		if err != nil || s.State == "closed" || int(m.OpenGen) != s.OpenGen {
			return ignoreMissing(err)
		}
		e, err := core.SubjectOf(ctx, tx, s)
		if err != nil {
			return err
		}
		failed := m.ResumeFailed != nil && *m.ResumeFailed
		if err := settleMove(ctx, tx, s.ID, failed, deref(m.Error)); err != nil {
			return err
		}
		if failed {
			return o.handoff(ctx, tx, e, s, nil)
		}
		if err := o.checkOpened(ctx, tx, e, s, m); err != nil || !e.IsRun() || o.RunOpened == nil {
			return err
		}
		return o.RunOpened(ctx, tx, *e.Run)
	})
}

func (o *Orchestrator) checkOpened(ctx context.Context, tx *core.Tx, e core.Employee, s core.AgentSession, m *protocol.SessionOpened) error {
	init, _ := json.Marshal(m.Init)
	if err := core.RecordOpened(ctx, tx, s.ID, m.SDKSessionID, m.CodexThreadID, init); err != nil {
		return err
	}
	if err := recordInitControls(ctx, tx, s, m.Init); err != nil {
		return err
	}
	var tools []string
	if m.Init != nil {
		tools = m.Init.Tools
	}
	memoryFiles, err := MemoryFilesOn(ctx, tx, e, s, tools)
	if err != nil {
		return err
	}
	if ok, bad := ToolsAllowed(e, tools, memoryFiles); !ok {
		return o.policyViolation(ctx, tx, e, s, bad)
	}
	if missing, err := missingTools(e, reportedTools(tools)); err == nil && len(missing) > 0 {
		o.log.Warn("session opened without some platform tools", "session_id", s.ID, "employee", e.Name, "runtime", s.Runtime, "tools", missing)
	}
	o.touch(tx, e.ID, "session.opened")
	_, err = o.gw.Enqueue(ctx, tx, *s.NodeID, nodegw.Command{Type: protocol.TypeSessionRelease,
		Body:      protocol.SessionRelease{SessionID: protocol.SessionID(s.ID), OpenGen: protocol.OpenGen(s.OpenGen)},
		SessionID: s.ID, OpenGen: s.OpenGen})
	return err
}

// policyViolation closes a session whose tools break its role and raises an error message.
func (o *Orchestrator) policyViolation(ctx context.Context, tx *core.Tx, e core.Employee, s core.AgentSession, tool string) error {
	o.log.Warn("session tools violate the role policy", "session_id", s.ID, "employee", e.Name, "tool", tool)
	if err := o.closeSession(ctx, tx, s, "policy_violation"); err != nil {
		return err
	}
	if _, err := store.Exec(ctx, tx, `INSERT INTO at_audit_log (user_id, actor, action, target_type, target_id, detail)
		SELECT p.user_id, 'system', 'session_policy_violation', 'session', $2, jsonb_build_object('tool', $3::text, 'employee', $4::text)
		FROM at_projects p WHERE p.id = $1`, e.ProjectID, s.ID, tool, e.Name); err != nil {
		return err
	}
	return o.postError(ctx, tx, e, msg.T("{name} 的会话出现了角色不允许的工具 {tool}，平台已关闭该会话", "name", e.Name, "tool", tool))
}

// postError records an error message in the employee's conversation; meta.text is the message for
// the web (i18n), content its Chinese.
func (o *Orchestrator) postError(ctx context.Context, tx *core.Tx, e core.Employee, text msg.Text) error {
	if e.Observer() { // its check says how it ended
		o.log.Warn("observer session", "run_id", e.ID, "project_id", e.ProjectID, "text", text.String())
		return nil
	}
	conv, err := o.conversationOf(ctx, tx, e)
	if err != nil {
		return err
	}
	m, err := core.InsertMessage(ctx, tx, core.NewMessage{ConversationID: conv, Role: "error", Author: "platform", Kind: "note",
		Content: text.String(), Meta: map[string]any{"text": text}})
	if err != nil {
		return err
	}
	return tx.EmitMessage(ctx, e.ProjectID, e.WorkThreadID(), m)
}

// PostError exposes postError.
func (o *Orchestrator) PostError(ctx context.Context, tx *core.Tx, e core.Employee, text msg.Text) error {
	return o.postError(ctx, tx, e, text)
}

func ignoreMissing(err error) error {
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	return err
}

// HandleState records session.state.
func (o *Orchestrator) HandleState(ctx context.Context, m *protocol.SessionState) error {
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		s, err := core.LockSession(ctx, tx, string(m.SessionID))
		if err != nil || s.State == "closed" {
			return ignoreMissing(err)
		}
		state := string(m.State)
		if state == "closed" {
			return o.sessionEnded(ctx, tx, s.ID, "node_closed")
		}
		if state == "starting" {
			state = "opening"
		}
		if err := core.SetSessionState(ctx, tx, s.ID, state); err != nil {
			return err
		}
		if err := setBackground(ctx, tx, s.ID, state, m.BackgroundTasks); err != nil {
			return err
		}
		o.observeState(tx, s.EmployeeID, state, m.Detail)
		if state == "crashed" {
			if s.State == "crashed" || PrepareReported(deref(m.Detail)) {
				return nil // told already
			}
			return o.crashed(ctx, tx, s, m)
		}
		if cutTurn(s.State, state) && (m.OpenGen == nil || int(*m.OpenGen) == s.OpenGen) {
			return o.resumeCut(ctx, tx, s, m.Cut)
		}
		return nil
	})
}

// setBackground records the background tasks a live session reports (absent: none, or an older
// daemon); SetSessionState already cleared them for the other states.
func setBackground(ctx context.Context, tx *core.Tx, id, state string, n *int) error {
	if state != "active" && state != "turn_running" {
		return nil
	}
	count := 0
	if n != nil {
		count = max(*n, 0)
	}
	return core.SetBackgroundTasks(ctx, tx, id, count)
}

// PrepareReported reports whether a session's failure (session.event spawn_failed, session.state
// crashed) only repeats a failed git.prepare ("prepare g_… failed: …"), which its git.result tells
// (delivery.prepared), before or after. A job the daemon stopped waiting for has no failed result.
func PrepareReported(detail string) bool {
	return strings.HasPrefix(detail, "prepare g_") && strings.Contains(detail, " failed:") &&
		!strings.HasSuffix(detail, "did not finish in time")
}

func (o *Orchestrator) crashed(ctx context.Context, tx *core.Tx, s core.AgentSession, m *protocol.SessionState) error {
	e, err := core.SubjectOf(ctx, tx, s)
	if err != nil {
		return err
	}
	if m.Detail != nil && *m.Detail != "" {
		return o.postError(ctx, tx, e, msg.T("{name} 的会话崩溃了：{detail}。下一条消息到来时平台会尝试恢复。", "name", e.Name, "detail", *m.Detail))
	}
	return o.postError(ctx, tx, e, msg.T("{name} 的会话崩溃了。下一条消息到来时平台会尝试恢复。", "name", e.Name))
}

// HandleDelivered stamps the message as delivered.
func (o *Orchestrator) HandleDelivered(ctx context.Context, m *protocol.SessionDelivered) error {
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		_, _, err := core.MarkDelivered(ctx, tx, string(m.MsgID))
		return err
	})
}

// HandleClosed confirms a close.
func (o *Orchestrator) HandleClosed(ctx context.Context, m *protocol.SessionClosed) error {
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		s, err := core.SessionByID(ctx, tx, string(m.SessionID))
		if err != nil {
			return ignoreMissing(err)
		}
		reason := "node_closed"
		if m.Reason != nil {
			reason = *m.Reason
		}
		return o.sessionEnded(ctx, tx, s.ID, reason)
	})
}

// Reconcile compares sessions.report with the database (protocol.md §3):
// sessions that should be open but are missing are reopened with resume;
// sessions the database closed (or older generations) are closed on the node.
func (o *Orchestrator) Reconcile(ctx context.Context, node store.Node, r *protocol.SessionsReport) error {
	reported := map[string]protocol.SessionReportItem{}
	for _, it := range r.Sessions {
		reported[string(it.SessionID)] = it
	}
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		if err := o.closeStale(ctx, tx, node, r.Sessions); err != nil {
			return err
		}
		live, err := core.NodeLiveSessions(ctx, tx, node.ID)
		if err != nil {
			return err
		}
		for _, s := range live {
			if err := o.reconcileOne(ctx, tx, s, reported); err != nil {
				return err
			}
		}
		return o.closeEnded(ctx, tx, node.ID)
	})
}

func (o *Orchestrator) closeStale(ctx context.Context, tx *core.Tx, node store.Node, items []protocol.SessionReportItem) error {
	for _, it := range items {
		s, err := core.SessionByID(ctx, tx, string(it.SessionID))
		if err != nil {
			continue
		}
		stale := s.State == "closed" || int(it.OpenGen) < s.OpenGen
		if !stale || it.State == "closed" {
			continue
		}
		gen := it.OpenGen
		r := protocol.SessionCloseReason("employee_removed")
		if _, err := o.gw.Enqueue(ctx, tx, node.ID, nodegw.Command{Type: protocol.TypeSessionClose,
			Body: protocol.SessionClose{SessionID: it.SessionID, OpenGen: &gen, Reason: &r}, SessionID: s.ID, OpenGen: int(gen)}); err != nil {
			return err
		}
	}
	return nil
}

// closeEnded closes the node's sessions that still belong to finished or archived threads
// (left parked by a daemon restart, or from before archive closed them): they are not
// resumed, their node slots are freed and the employees stay idle until unarchived.
func (o *Orchestrator) closeEnded(ctx context.Context, tx *core.Tx, nodeID string) error {
	var stale []core.AgentSession
	err := tx.Gorm(ctx).Table("at_agent_sessions a").Select("a.*").Joins("LEFT JOIN at_employees e ON e.id = a.employee_id").
		Joins("JOIN at_threads t ON t.id = COALESCE(e.thread_id, a.thread_id)").
		Where("a.node_id = ? AND a.state <> 'closed' AND t.status IN ('done','failed','archived')", nodeID).Find(&stale).Error
	if err != nil {
		return err
	}
	return o.closeAll(ctx, tx, stale, "thread_done")
}

// reconcileOne brings one session in line with the report; a turn that the daemon's
// restart cut off is resumed. Sessions of finished threads are left to closeEnded.
func (o *Orchestrator) reconcileOne(ctx context.Context, tx *core.Tx, s core.AgentSession, reported map[string]protocol.SessionReportItem) error {
	e, err := core.SubjectOf(ctx, tx, s)
	if err != nil {
		return err
	}
	if ended, err := o.threadEnded(ctx, tx, e); err != nil || ended {
		return err
	}
	it, ok := reported[s.ID]
	if ok && int(it.OpenGen) == s.OpenGen && it.State != "closed" {
		state := string(it.State)
		if state != "turn_running" && state != "parked" && state != "active" {
			return nil
		}
		if err := core.SetSessionState(ctx, tx, s.ID, state); err != nil {
			return err
		}
		if err := o.resendLost(ctx, tx, s, state); err != nil {
			return err
		}
		if cutTurn(s.State, state) {
			return o.resumeCutTurn(ctx, tx, s)
		}
		return nil
	}
	if s.State == "opening" && hasPendingOpen(ctx, tx, s) {
		return nil // the replayed session.open is on its way
	}
	if s.State == "crashed" && e.IsRun() && core.RunFinal(e.Run.Status) {
		return nil // nothing left to do there: a message to the run reopens it (deliverRun)
	}
	if e.Observer() {
		return o.observerLost(ctx, tx, *e.Run)
	}
	if err := o.reopenInFlight(ctx, tx, e, s); err != nil {
		return err
	}
	if err := o.flushCutRun(ctx, tx, e); err != nil {
		return err
	}
	if s.State == "turn_running" {
		return o.resumeCutTurn(ctx, tx, s)
	}
	return nil
}

// resendAfter: a session.send a daemon acked this long ago without delivering it to a session
// now idle was lost with the daemon's memory (a restart).
const resendAfter = "1 minute"

// resendLost queues again, under the same msg_id, the session.send commands of s's generation
// whose message is undelivered but whose command the node lost: expired (offline past expiry,
// or the epoch changed) or acked over resendAfter ago. Only for an idle session (parked or
// active): a running turn may still hold its messages. A resend is acked again, so repeated
// reports do not queue it twice within resendAfter. A run's session takes one at a time and is
// marked in a turn, as deliverRun does: later deliveries are held until its turn ends.
func (o *Orchestrator) resendLost(ctx context.Context, tx *core.Tx, s core.AgentSession, state string) error {
	if state == "turn_running" || s.NodeID == nil {
		return nil
	}
	var seqs []int64
	err := tx.Gorm(ctx).Table("at_node_commands c").Where(`c.node_id = ? AND c.session_id = ? AND c.open_gen = ?
		AND c.type = 'session.send' AND (c.status = 'expired' OR (c.status IN ('pending','sent') AND c.expires_at <= now())
			OR (c.status = 'acked' AND c.acked_at <= now() - ?::interval))
		AND EXISTS (SELECT 1 FROM at_messages m WHERE m.meta->>'msg_id' = c.body->>'msg_id' AND m.delivered_at IS NULL)`,
		*s.NodeID, s.ID, s.OpenGen, resendAfter).Order("c.seq").Pluck("c.seq", &seqs).Error
	if err != nil {
		return err
	}
	if s.RunID != nil && len(seqs) > 1 {
		seqs = seqs[:1] // the rest go out at the next idle report
	}
	for _, seq := range seqs {
		if _, err := o.gw.Resend(ctx, tx, *s.NodeID, seq); err != nil {
			return err
		}
	}
	if s.RunID == nil || len(seqs) == 0 {
		return nil
	}
	return core.SetInTurn(ctx, tx, s.ID, true)
}

// flushCutRun: a run's turn cut by the restart never reports turn_ended, so what was held for it
// (the restart note among them) goes once the reopened session is out of a turn.
func (o *Orchestrator) flushCutRun(ctx context.Context, tx *core.Tx, e core.Employee) error {
	if !e.IsRun() {
		return nil
	}
	live, err := core.LiveSession(ctx, tx, e.Run.ID)
	if err != nil || live.InTurn {
		return ignoreMissing(err)
	}
	_, err = o.FlushRun(ctx, tx, *e.Run)
	return err
}

func hasPendingOpen(ctx context.Context, tx *core.Tx, s core.AgentSession) bool {
	var n int64
	_ = tx.Gorm(ctx).Table("at_node_commands").Where(`session_id = ? AND open_gen = ? AND type = 'session.open'
		AND status IN ('pending','sent')`, s.ID, s.OpenGen).Count(&n).Error
	return n > 0
}

// NodeChanged recomputes the status of employees whose sessions run on the node.
func (o *Orchestrator) NodeChanged(ctx context.Context, nodeID string) {
	live, err := core.NodeLiveSessions(ctx, o.core.Pool, nodeID)
	if err != nil {
		return
	}
	for _, s := range live {
		o.status.Observe(ctx, s.EmployeeID, statusTouch("node"))
	}
}
