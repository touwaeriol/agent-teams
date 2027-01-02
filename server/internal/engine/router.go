package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/agentrun"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/events"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/status"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/timers"
)

var (
	_ nodegw.RuntimesHandler = (*router)(nil)
	_ nodegw.UsageHandler    = (*router)(nil)
)

// router dispatches daemon messages to the engines (nodegw.Handler).
type router struct{ e *Engine }

// Handle implements nodegw.Handler.
func (r *router) Handle(ctx context.Context, node store.Node, typ string, body any) error {
	e := r.e
	switch m := body.(type) {
	case *protocol.SessionOpened:
		if err := e.Orch.HandleOpened(ctx, m); err != nil {
			return err
		}
		r.rewatch(ctx, node, []string{string(m.SessionID)})
		return nil
	case *protocol.SessionState:
		return r.sessionState(ctx, node, m)
	case *protocol.SessionDelivered:
		return r.delivered(ctx, m)
	case *protocol.SessionClosed:
		if err := e.Orch.HandleClosed(ctx, m); err != nil {
			return err
		}
		e.Runs.KickUser(ctx, node.UserID)
		return nil
	case *protocol.SessionModeSet:
		return e.Orch.HandleModeSet(ctx, node.ID, m)
	case *protocol.SessionCompacted:
		return r.compacted(ctx, node.ID, m)
	case *protocol.SessionExported:
		return e.Orch.HandleExported(ctx, node, m)
	case *protocol.SessionTranscribed:
		return e.Orch.HandleTranscribed(ctx, node, m)
	case *protocol.SessionDigest:
		return core.SetSessionDigest(ctx, e.Core.Pool, string(m.SessionID), strings.ToValidUTF8(m.Digest, ""))
	case *protocol.SessionEvent:
		return r.sessionEvent(ctx, m)
	case *protocol.SessionContext:
		return r.sessionContext(ctx, m)
	case *protocol.SessionsReport:
		return r.report(ctx, node, m)
	case *protocol.ApprovalRequest:
		return e.Approvals.Request(ctx, m)
	case *protocol.ApprovalCancel:
		return e.Approvals.Cancel(ctx, m)
	case *protocol.ToolCall:
		return e.Tools.HandleCall(ctx, m)
	case *protocol.ToolCancel:
		return e.Tools.HandleCancel(ctx, m)
	case *protocol.FileChunk:
		return e.Tools.HandleChunk(ctx, m)
	case *protocol.GitResult:
		return e.Delivery.JobResult(ctx, node, m)
	case *protocol.CredRequest:
		return e.Delivery.Credential(ctx, node, m)
	case *protocol.SshCertRequest:
		return e.SSH.CertRequest(ctx, node, m)
	case *protocol.BrowserDialResult:
		e.Browsers.DialFailed(node.ID, m)
		return nil
	case *protocol.StreamDelta:
		e.Events.Delta(string(m.SessionID), m.Text)
		return nil
	case *protocol.SessionEntries:
		e.Events.Entries(string(m.SessionID), m.Snapshot, m.Entries)
		return nil
	case *nodegw.TextDelta:
		r.textDelta(ctx, m)
		return nil
	case *protocol.FsStatus:
		return e.fsStatus(ctx, node, m)
	}
	return r.other(ctx, node, typ, body)
}

func (r *router) other(ctx context.Context, node store.Node, typ string, body any) error {
	switch m := body.(type) {
	case *protocol.ApprovalAck:
		if m.Stale {
			r.e.log.Info("approval resolve was stale on the node", "approval_id", m.ApprovalID)
		}
	case *protocol.SessionInterrupted:
		r.e.log.Debug("session interrupted", "session_id", m.SessionID)
	case *protocol.SessionArchived:
		// The upload (PUT /nodes/runs/{id}/transcript) recorded the archive; a failure leaves the
		// run its pieced-together conversation.
		if !m.Ok {
			r.e.log.Warn("run archive failed on the node", "node_id", node.ID, "run_id", m.RunID, "session_id", m.SessionID, "err", val(m.Error))
		}
	case *protocol.NodeUpgradeResult:
		r.e.log.Info("node upgrade progress", "node_id", node.ID, "ok", m.Ok, "phase", m.Phase, "version", m.Version, "error", m.Error)
		r.e.Gateway.RecordUpgrade(ctx, node.ID, m)
		r.e.Events.User(ctx, node.UserID, core.EvNode, map[string]any{"node": map[string]any{"id": node.ID, "name": node.Name, "upgrade": m.Phase}})
	default:
		r.e.log.Debug("unhandled node message", "type", typ)
	}
	return nil
}

// NodeOnline implements nodegw.Handler: besides the state change, the owner's projects with
// queued work get a scheduling pass (shared-members.md §4).
func (r *router) NodeOnline(ctx context.Context, node store.Node) {
	r.nodeChanged(ctx, node, true)
	if err := r.e.SSH.NodeOnline(ctx, node); err != nil {
		r.e.log.Warn("ssh servers update after reconnect", "node_id", node.ID, "err", err)
	}
	r.e.Orch.ReleaseHolds(ctx, node.UserID)
	r.e.pushFSNode(ctx, node.ID, node.UserID)
	r.e.Runs.KickUser(ctx, node.UserID)
	r.rewatch(ctx, node, r.e.Events.Watched())
}

// rewatch asks the node again for the live output of those sessions that have viewers here.
func (r *router) rewatch(ctx context.Context, node store.Node, sessionIDs []string) {
	watched := slices.DeleteFunc(sessionIDs, func(id string) bool { return !r.e.Events.Watching(id) })
	if err := r.e.Orch.Rewatch(ctx, node.ID, watched); err != nil {
		r.e.log.Warn("session.watch again", "node_id", node.ID, "err", err)
	}
}

// RuntimesChanged implements nodegw.RuntimesHandler: the node's runtime CLIs changed (installed,
// logged in or out). The node pages refresh, held sessions are placed again (they open when a
// runtime became ready, else their reason is updated) and, when one became ready, the owner's
// projects get a scheduling pass. It runs off the link's reader so the link keeps reading.
func (r *router) RuntimesChanged(ctx context.Context, node store.Node, ready []string) {
	r.e.Events.User(ctx, node.UserID, core.EvNode, map[string]any{"node": map[string]any{"id": node.ID, "name": node.Name,
		"runtimes": true}})
	ctx = context.WithoutCancel(ctx)
	go func() {
		r.e.Orch.ReleaseHolds(ctx, node.UserID)
		if len(ready) > 0 {
			r.e.Runs.KickUser(ctx, node.UserID)
		}
	}()
}

// UsageReported implements nodegw.UsageHandler: fresh quota (a reset window, an account logged in)
// may make the node fit queued sub-agent runs again. Runs off the link's reader.
func (r *router) UsageReported(ctx context.Context, node store.Node) {
	ctx = context.WithoutCancel(ctx)
	go func() {
		r.e.Orch.ReleaseHolds(ctx, node.UserID)
		r.e.Runs.KickUser(ctx, node.UserID)
	}()
}

// NodeOffline implements nodegw.Handler.
func (r *router) NodeOffline(ctx context.Context, node store.Node) { r.nodeChanged(ctx, node, false) }

// nodeChanged recomputes employee states and emits "node" on the user stream and on the
// streams of the projects whose employees use the node.
func (r *router) nodeChanged(ctx context.Context, node store.Node, online bool) {
	r.e.Orch.NodeChanged(ctx, node.ID)
	brief := map[string]any{"node": map[string]any{"id": node.ID, "name": node.Name, "online": online}}
	r.e.Events.User(ctx, node.UserID, core.EvNode, brief)
	var projects []string
	err := r.e.Core.Pool.Gorm(ctx).Model(&core.Employee{}).Where("node_id = ?", node.ID).Distinct().
		Pluck("project_id", &projects).Error
	if err != nil {
		return
	}
	for _, id := range projects {
		r.e.Events.Project(ctx, id, core.EvNode, brief)
	}
}

// sessionState records the state; crashed/parked/closed sessions lose their pending cards (§3, §5.3)
// and free a node slot for queued sub-agent runs.
func (r *router) sessionState(ctx context.Context, node store.Node, m *protocol.SessionState) error {
	st := string(m.State)
	if st == "parked" {
		// A session parks with pending requests only when the daemon shuts down: its cards
		// are detached before the state change resumes the interrupted turn.
		if err := r.e.Core.InTx(ctx, func(tx *core.Tx) error {
			return r.e.Approvals.SessionRestarted(ctx, tx, string(m.SessionID), nil)
		}); err != nil {
			return err
		}
	}
	if err := r.e.Orch.HandleState(ctx, m); err != nil {
		return err
	}
	if st == "parked" {
		r.e.Runs.KickUser(ctx, node.UserID)
		return nil
	}
	if st != "crashed" && st != "closed" {
		return nil
	}
	err := r.e.Core.InTx(ctx, func(tx *core.Tx) error {
		if err := r.e.Approvals.SessionGone(ctx, tx, string(m.SessionID), nil); err != nil {
			return err
		}
		if st != "crashed" {
			return nil
		}
		sc, err := core.SessionContextOf(ctx, tx, string(m.SessionID))
		if err != nil {
			return ignoreMissing(err)
		}
		if !sc.Employee.IsRun() {
			return nil
		}
		return r.e.Runs.SessionLost(ctx, tx, *sc.Employee.Run, "crashed")
	})
	if err == nil {
		r.e.Runs.KickUser(ctx, node.UserID)
	}
	return err
}

func ignoreMissing(err error) error {
	if err == core.ErrNotFound {
		return nil
	}
	return err
}

// delivered stamps the message.
func (r *router) delivered(ctx context.Context, m *protocol.SessionDelivered) error {
	return r.e.Core.InTx(ctx, func(tx *core.Tx) error {
		_, _, err := core.MarkDelivered(ctx, tx, string(m.MsgID))
		return err
	})
}

// report reconciles sessions, cards and calls with sessions.report: cards the daemon no
// longer has are detached (the resumed employee re-issues them), its lost calls are
// cancelled, then sessions are reconciled and interrupted turns resumed (protocol.md §3).
func (r *router) report(ctx context.Context, node store.Node, m *protocol.SessionsReport) error {
	items := map[string]protocol.SessionReportItem{}
	for _, it := range m.Sessions {
		items[string(it.SessionID)] = it
	}
	err := r.e.Core.InTx(ctx, func(tx *core.Tx) error {
		live, err := core.NodeLiveSessions(ctx, tx, node.ID)
		if err != nil {
			return err
		}
		for _, s := range live {
			if err := r.reconcileItem(ctx, tx, s.ID, items[s.ID]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := r.e.Orch.Reconcile(ctx, node, m); err != nil {
		return err
	}
	r.e.Runs.KickUser(ctx, node.UserID)
	return nil
}

func (r *router) reconcileItem(ctx context.Context, tx *core.Tx, sessionID string, it protocol.SessionReportItem) error {
	approvals := make([]string, len(it.PendingApprovals))
	for i, a := range it.PendingApprovals {
		approvals[i] = string(a)
	}
	calls := make([]string, len(it.PendingToolCalls))
	for i, c := range it.PendingToolCalls {
		calls[i] = string(c)
	}
	if err := r.e.Approvals.SessionRestarted(ctx, tx, sessionID, approvals); err != nil {
		return err
	}
	return r.e.Tools.Reconcile(ctx, tx, sessionID, calls)
}

// sessionEvent turns a session fact into status, activity, replies, usage and nudges (§11.2).
func (r *router) sessionEvent(ctx context.Context, ev *protocol.SessionEvent) error {
	var obs []status.Observation
	var empID string
	err := r.e.Core.InTx(ctx, func(tx *core.Tx) error {
		fresh, err := core.TouchSessionEvent(ctx, tx, string(ev.SessionID), int64(ev.EventNo))
		if err != nil || !fresh {
			return err
		}
		sc, err := core.SessionContextOf(ctx, tx, string(ev.SessionID))
		if err != nil {
			return ignoreMissing(err)
		}
		empID = sc.Employee.ID
		obs, err = r.applyEvent(ctx, tx, sc, ev)
		return err
	})
	for _, o := range obs {
		r.e.Status.Observe(ctx, empID, o)
	}
	return err
}

func (r *router) applyEvent(ctx context.Context, tx *core.Tx, sc core.SessionContext, ev *protocol.SessionEvent) ([]status.Observation, error) {
	cause := string(ev.Kind)
	switch ev.Kind {
	case "turn_started":
		if err := core.SetInTurn(ctx, tx, sc.Session.ID, true); err != nil {
			return nil, err
		}
		_, err := r.checkTools(ctx, tx, sc, ev.Tools)
		return []status.Observation{{Kind: status.TurnStarted, Cause: cause}}, err
	case "tool_started":
		return r.toolStarted(ctx, tx, sc, ev)
	case "thinking":
		return []status.Observation{{Kind: status.Touch, Cause: cause}}, nil
	case "tool_ended":
		return []status.Observation{{Kind: status.ToolEnded, Cause: cause}}, nil
	case "turn_ended":
		return []status.Observation{{Kind: status.TurnEnded, Cause: cause}}, r.turnEnded(ctx, tx, sc, ev)
	case "text":
		return nil, r.text(ctx, tx, sc, ev)
	case "rate_limited":
		return nil, r.rateLimited(ctx, tx, sc, ev)
	case "error":
		return []status.Observation{{Kind: status.Touch, Cause: "error"}}, r.sessionError(ctx, tx, sc, ev)
	case "todos":
		return []status.Observation{{Kind: status.Touch, Cause: cause}}, r.e.Orch.RecordTodos(ctx, tx, sc.Employee, ev.Todos)
	case "plan":
		return []status.Observation{{Kind: status.Touch, Cause: cause}}, r.e.Orch.RecordPlan(ctx, tx, sc.Employee, val(ev.Plan))
	}
	return []status.Observation{{Kind: status.Touch, Cause: cause}}, nil
}

func val[T ~string](p *T) T {
	if p == nil {
		return ""
	}
	return *p
}

// checkTools re-checks the per-turn tool list against the role (§10.2); closed reports whether
// a violation closed the session.
func (r *router) checkTools(ctx context.Context, tx *core.Tx, sc core.SessionContext, tools []string) (bool, error) {
	if len(tools) == 0 {
		return false, nil
	}
	memoryFiles, err := orchestrator.MemoryFilesOn(ctx, tx, sc.Employee, sc.Session, tools)
	if err != nil {
		return false, err
	}
	if ok, bad := orchestrator.ToolsAllowed(sc.Employee, tools, memoryFiles); !ok {
		r.e.log.Warn("turn tools violate the role policy", "session_id", sc.Session.ID, "tool", bad)
		if err := r.e.Orch.CloseSession(ctx, tx, sc.Session, "policy_violation"); err != nil {
			return true, err
		}
		return true, r.e.Orch.PostError(ctx, tx, sc.Employee, msg.T("{name} 的会话出现了不允许的工具 {tool}，已关闭", "name", sc.Employee.Name, "tool", bad))
	}
	return false, nil
}

func (r *router) toolStarted(ctx context.Context, tx *core.Tx, sc core.SessionContext, ev *protocol.SessionEvent) ([]status.Observation, error) {
	tool := val(ev.Tool)
	cat := val(ev.Category)
	if cat == "" {
		cat = status.Category(tool)
	}
	o := status.Observation{Kind: status.ToolStarted, Cause: "tool_started:" + tool, Category: cat, Sub: val(ev.Subcategory),
		Summary: val(ev.Summary)}
	if cat == "platform" || o.Summary == "" {
		return []status.Observation{o}, nil
	}
	if err := r.e.touchMemory(ctx, tx, sc, o.Summary); err != nil {
		return nil, err
	}
	text := fmt.Sprintf("%s %s", tool, o.Summary)
	return []status.Observation{o}, activity(ctx, tx, sc.Employee, msg.Text{Key: text})
}

// activity records what e did on its thread's page (the coordinator's: the project's). The
// observer's is nobody's news: its check shows what came of it.
func activity(ctx context.Context, tx *core.Tx, e core.Employee, text msg.Text) error {
	if e.Observer() {
		return nil
	}
	return tx.EmitActivity(ctx, e.ProjectID, e.WorkThreadID(), e.Name, text)
}

// turnEnded records usage and the context; a run's turn goes to the run engine, a lead's may end
// a thread whose end waited for it.
func (r *router) turnEnded(ctx context.Context, tx *core.Tx, sc core.SessionContext, ev *protocol.SessionEvent) error {
	if err := core.SetInTurn(ctx, tx, sc.Session.ID, false); err != nil {
		return err
	}
	if err := recordUsage(ctx, tx, sc, ev); err != nil {
		return err
	}
	if sc.Employee.IsRun() {
		return r.runTurnEnded(ctx, tx, sc, ev)
	}
	if sc.Employee.Tier == "lead" && sc.Employee.WorkThreadID() != nil {
		// The final reply came in before turn_ended: a thread whose end waited for this turn ends now.
		if err := r.e.Delivery.LeadTurnEnded(ctx, tx, *sc.Employee.WorkThreadID()); err != nil {
			return err
		}
	}
	if ev.Context != nil {
		if err := contextReported(ctx, tx, sc, *ev.Context); err != nil {
			return err
		}
	}
	if err := r.e.Approvals.ExpireDetached(ctx, tx, sc.Employee); err != nil {
		return err
	}
	if !sc.Employee.SwitchPending() {
		return nil
	}
	// A switch to another runtime waited for this turn to end (#143).
	return r.e.Orch.SwitchAfterTurn(ctx, tx, sc.Employee.ID, sc.Session.ID)
}

// runTurnEnded hands a run session's ended turn to the run engine.
func (r *router) runTurnEnded(ctx context.Context, tx *core.Tx, sc core.SessionContext, ev *protocol.SessionEvent) error {
	if err := r.e.Approvals.ExpireDetached(ctx, tx, sc.Employee); err != nil {
		return err
	}
	verdict := judgeTurn(ev)
	if verdict == turnFailed && r.e.Orch.TakeInterrupted(ctx, sc.Session.ID) {
		verdict = turnCut
	}
	return r.e.Runs.TurnEnded(ctx, tx, sc, runVerdicts[verdict])
}

var runVerdicts = map[turnVerdict]string{turnDone: agentrun.TurnDone, turnCut: agentrun.TurnCut, turnFailed: agentrun.TurnFailed}

// turnVerdict is what an ended turn means for its run.
type turnVerdict int

const (
	turnDone   turnVerdict = iota // ended normally: delivered
	turnCut                       // cancelled or interrupted: nothing is counted
	turnFailed                    // the runtime ended it with an error
)

// syntheticModel is the model Claude Code reports for a reply it made up itself (an API, model or
// account error instead of a model's answer).
const syntheticModel = "<synthetic>"

// judgeTurn sorts a turn_ended: cancelled (Antigravity) or interrupted (Codex) turns are cut; an
// error flag, any other subtype than success, or a synthetic reply is a failure. An event without
// a subtype (older daemons) ended normally.
func judgeTurn(ev *protocol.SessionEvent) turnVerdict {
	sub := val(ev.ResultSubtype)
	switch {
	case sub == "cancelled" || sub == "interrupted":
		return turnCut
	case ev.IsError != nil && *ev.IsError, sub != "" && sub != "success", val(ev.Model) == syntheticModel:
		return turnFailed
	}
	return turnDone
}

// rateLimited logs the limit as activity; a usage limit (reset minutes or hours away)
// also pauses the employee's thread until then (data-model.md §2.10).
func (r *router) rateLimited(ctx context.Context, tx *core.Tx, sc core.SessionContext, ev *protocol.SessionEvent) error {
	e := sc.Employee
	if err := activity(ctx, tx, e, msg.T("限速中：{detail}", "detail", val(ev.Detail))); err != nil {
		return err
	}
	if !timers.IsUsageLimit(ev.RetryAt, time.Now()) {
		return nil
	}
	if e.IsRun() { // a run moves or fails by itself (§7), it never waits for a reset
		return r.e.Runs.SessionLost(ctx, tx, *e.Run, "quota")
	}
	// Another node with quota takes the session over (move.go); otherwise wait for the reset.
	if moved, err := r.e.Orch.MoveOnLimit(ctx, tx, sc, *ev.RetryAt); err != nil || moved {
		return err
	}
	return timers.RecordLimit(ctx, tx, r.e.Orch, e, *ev.RetryAt, val(ev.Detail))
}

func recordUsage(ctx context.Context, tx *core.Tx, sc core.SessionContext, ev *protocol.SessionEvent) error {
	turn := fmt.Sprintf("e%d", ev.EventNo)
	if ev.TurnID != nil {
		turn = string(*ev.TurnID)
	}
	var usage map[string]any
	if ev.Usage != nil {
		_ = json.Unmarshal(*ev.Usage, &usage)
	}
	_, err := store.Exec(ctx, tx, `INSERT INTO at_usage (session_id, project_id, thread_id, turn_id, cost_usd, input_tokens,
		output_tokens, cache_read_tokens, cache_write_tokens, duration_ms, model) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (session_id, turn_id) DO NOTHING`, sc.Session.ID, sc.Employee.ProjectID, sc.Employee.WorkThreadID(), turn,
		ev.CostUSD, num(usage, "input_tokens"), num(usage, "output_tokens"), num(usage, "cache_read_input_tokens"),
		num(usage, "cache_creation_input_tokens"), ev.DurationMS, val(ev.Model))
	return err
}

func num(m map[string]any, key string) *int64 {
	f, ok := m[key].(float64)
	if !ok {
		return nil
	}
	n := int64(f)
	return &n
}

// text: the coordinator's and leads' words become conversation messages, each paragraph as it is
// finished and the turn's final text as the reply; members' final texts are activity.
func (r *router) text(ctx context.Context, tx *core.Tx, sc core.SessionContext, ev *protocol.SessionEvent) error {
	if ev.Text == nil {
		return nil
	}
	final := ev.Final != nil && *ev.Final
	e := sc.Employee
	if e.Tier == "coordinator" || e.Tier == "lead" {
		if final {
			return r.e.Orch.RecordTurnReply(ctx, tx, e, *ev.Text, segmentID(ev))
		}
		return r.e.Orch.RecordSegment(ctx, tx, e, *ev.Text, segmentID(ev))
	}
	if !final {
		return nil
	}
	if e.IsRun() {
		r.e.Runs.Reply(ctx, *e.Run, *ev.Text)
	}
	return activity(ctx, tx, e, msg.Text{Key: clip(*ev.Text, 300)})
}

// segmentID is the node's id of a text event's paragraph (session.event segment_id, for streamed
// drafts); "" when the node sent none.
func segmentID(ev *protocol.SessionEvent) string { return string(val(ev.SegmentID)) }

// textDelta passes a coordinator's or lead's live text on to the project's open streams as
// message_delta (not stored): the chat draws it as a draft until the paragraph's message
// (meta.segment_id) arrives.
func (r *router) textDelta(ctx context.Context, d *nodegw.TextDelta) {
	s := d.Speaker
	r.e.Events.Live(ctx, s.ProjectID, s.ThreadNo, events.EvMessageDelta, map[string]any{
		"project_id": s.ProjectID, "thread_id": s.ThreadID, "thread_no": s.ThreadNo, "employee_id": s.EmployeeID,
		"author": s.Name, "segment_id": d.SegmentID, "seq": d.Seq, "text": d.Text, "at": d.At})
}

// sessionError posts a fatal session error; one of a session the platform closed is no news.
func (r *router) sessionError(ctx context.Context, tx *core.Tx, sc core.SessionContext, ev *protocol.SessionEvent) error {
	if ev.Fatal == nil || !*ev.Fatal || sc.Session.State == "closed" {
		return nil
	}
	code := ""
	if ev.Code != nil {
		code = string(*ev.Code)
	}
	if code == "spawn_failed" && orchestrator.PrepareReported(val(ev.Message)) {
		return nil
	}
	return r.e.Orch.PostError(ctx, tx, sc.Employee, msg.T("{name} 的会话出错（{code}）：{detail}", "name", sc.Employee.Name, "code", code, "detail", val(ev.Message)))
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

var _ nodegw.Rejecter = (*router)(nil)

// CommandRejected implements nodegw.Rejecter: refused session commands go to the orchestrator.
func (r *router) CommandRejected(ctx context.Context, node store.Node, rej nodegw.Rejection) error {
	return r.e.Orch.CommandRejected(ctx, node, rej)
}

// compacted records the context a compaction left; a report about a session the node does not
// run (any more) is ignored.
func (r *router) compacted(ctx context.Context, nodeID string, m *protocol.SessionCompacted) error {
	if m.Context == nil {
		return nil
	}
	return r.e.Core.InTx(ctx, func(tx *core.Tx) error {
		sess, err := core.SessionByID(ctx, tx, string(m.SessionID))
		if err != nil || sess.NodeID == nil || *sess.NodeID != nodeID {
			return ignoreMissing(err)
		}
		return core.RecordContext(ctx, tx, sess.ID, m.Context.UsedTokens, m.Context.MaxTokens)
	})
}

// contextReported records a turn's context use on the session; a solo session's page shows it
// (ThreadView.session).
func contextReported(ctx context.Context, tx *core.Tx, sc core.SessionContext, c protocol.ContextUsage) error {
	if err := core.RecordContext(ctx, tx, sc.Session.ID, c.UsedTokens, c.MaxTokens); err != nil {
		return err
	}
	if sc.Employee.Spec.Solo && sc.Session.ThreadID != nil {
		return tx.EmitThread(ctx, *sc.Session.ThreadID)
	}
	return nil
}
