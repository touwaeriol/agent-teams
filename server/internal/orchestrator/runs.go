package orchestrator

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Sub-agent runs' sessions (docs/v2/subagents.md §3). A run's session runs as run.Subject(), an
// in-memory core.Employee whose ID is the run id: LiveSession, PathsOf, pickNode and the
// session.open builders take it like an employee; what touches employee rows checks IsRun.

// FeatureAgentRuns is the hello feature of daemons that push a run's branch thread/<no>/agent/a<n>;
// only they are picked for a run that writes.
const FeatureAgentRuns = "agent_runs"

// NoNodeError: no node can run the run now; the caller keeps it queued with Reason.
type NoNodeError struct{ Reason string }

func (e *NoNodeError) Error() string { return "no node for the run: " + e.Reason }

// noRunNode is the reason when no online node fits the run (offline, quota, not logged in, old daemon).
const noRunNode = "没有可用的节点（离线、额度已满、未登录或守护进程版本过旧）"

// OpenRunSession picks a node for the run's spec and opens its session with first as the first
// message (the brief, recorded in the thread addressed to the handle), preparing its worktree
// (RunBranch from each repository's base). *NoNodeError when no node fits.
func (o *Orchestrator) OpenRunSession(ctx context.Context, tx *core.Tx, run core.AgentRun, first Delivery) (core.AgentSession, error) {
	env, err := o.loadRunEnv(ctx, tx, run)
	if err != nil {
		return core.AgentSession{}, err
	}
	msgID := core.NewID("m")
	if _, err := o.recordDelivery(ctx, tx, env.emp, first, run.ThreadID, msgID); err != nil {
		return core.AgentSession{}, err
	}
	return o.openRun(ctx, tx, env, firstMessage(msgID, first.Text, first), nil)
}

// DeliverToRun records d in the thread (meta.to = the handle, meta.run_id) and sends it to the
// run's session; see deliverRun. The caller is the run engine: a session that must be reopened
// with no node for it is *NoNodeError (the engine queues the run), RunLost is not called.
func (o *Orchestrator) DeliverToRun(ctx context.Context, tx *core.Tx, run core.AgentRun, d Delivery) (core.Message, error) {
	return o.Deliver(context.WithValue(ctx, runEngineCall{}, true), tx, run.Subject(), d)
}

// runEngineCall marks a context of DeliverToRun: runLost passes *NoNodeError back to the engine.
type runEngineCall struct{}

// runStop is how a run's session stops for the run engine's reason: the session.interrupt and
// session.close reasons the protocol has for it, and whether the run ends with it (its entries
// are archived between the interrupt and the close).
type runStop struct {
	interrupt protocol.SessionInterruptReason
	close     protocol.SessionCloseReason
	final     bool
}

var runStops = map[string]runStop{
	string(protocol.AgentErrorKindCancelledByLead): {protocol.SessionInterruptReasonUserStop, protocol.SessionCloseReasonEmployeeRemoved, true},
	string(protocol.AgentErrorKindCancelledByUser): {protocol.SessionInterruptReasonUserStop, protocol.SessionCloseReasonEmployeeRemoved, true},
	string(protocol.AgentErrorKindThreadEnded):     {protocol.SessionInterruptReasonSuperseded, protocol.SessionCloseReasonThreadDone, true},
	string(protocol.AgentErrorKindTimeout):         {protocol.SessionInterruptReasonSuperseded, protocol.SessionCloseReasonEmployeeRemoved, true},
	string(protocol.AgentErrorKindAgentFailed):     {protocol.SessionInterruptReasonSuperseded, protocol.SessionCloseReasonEmployeeRemoved, true},
}

// stopOf maps a run engine reason (an error kind: cancelled_by_*, thread_ended, timeout…).
func stopOf(reason string) runStop {
	if st, ok := runStops[reason]; ok {
		return st
	}
	return runStop{protocol.SessionInterruptReasonSuperseded, protocol.SessionCloseReasonEmployeeRemoved, false}
}

// CloseRunSession interrupts the run's turn, then closes its session (cancel, timeout, thread
// end, no worktree; reason is the run's error kind, mapped by stopOf): the daemon stops the runtime gracefully
// before it kills anything (§4.1).
func (o *Orchestrator) CloseRunSession(ctx context.Context, tx *core.Tx, run core.AgentRun, reason string) error {
	s, err := core.LiveSession(ctx, tx, run.ID)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	st := stopOf(reason)
	if err := o.Interrupt(ctx, tx, run.Subject(), string(st.interrupt)); err != nil {
		return err
	}
	if st.final {
		if err := o.archiveRun(ctx, tx, run, s); err != nil {
			return err
		}
	}
	return o.closeAll(ctx, tx, []core.AgentSession{s}, string(st.close))
}

// ArchiveRun asks the node of the run's live session to archive its entries (the run has ended
// with its session still open: completed, failed); nothing without one.
func (o *Orchestrator) ArchiveRun(ctx context.Context, tx *core.Tx, run core.AgentRun) error {
	s, err := core.LiveSession(ctx, tx, run.ID)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return o.archiveRun(ctx, tx, run, s)
}

// archiveRun queues session.archive for the run's session s, before anything closes it (the node
// drops the entries with the session): only with an object store and a daemon with run_entries,
// else the run keeps its pieced-together conversation. Not tied to the session (no SessionID), so
// its close does not supersede it; keyed by envelope id, so a reworked run's next end archives again.
func (o *Orchestrator) archiveRun(ctx context.Context, tx *core.Tx, run core.AgentRun, s core.AgentSession) error {
	if s.NodeID == nil || !o.core.Blobs.Configured() {
		return nil
	}
	ok, err := core.NodeHasFeature(ctx, tx, *s.NodeID, nodegw.FeatureRunEntries)
	if err != nil || !ok {
		return err
	}
	expires := time.Now().Add(core.RunTranscriptTTL).UTC()
	body := protocol.SessionArchive{RunID: protocol.RunID(run.ID), SessionID: protocol.SessionID(s.ID), ExpiresAt: &expires}
	_, err = o.gw.Enqueue(ctx, tx, *s.NodeID, nodegw.Command{Type: protocol.TypeSessionArchive, Body: body,
		Meta: map[string]any{"run_id": run.ID}})
	return err
}

// FlushRun sends the oldest message held for the run while its turn ran (deliverRun): the
// run engine calls it at turn end and hands nothing in when it sent one (sent = true).
func (o *Orchestrator) FlushRun(ctx context.Context, tx *core.Tx, run core.AgentRun) (bool, error) {
	s, err := core.LiveSession(ctx, tx, run.ID)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	m, err := core.NextHeldRunMessage(ctx, tx, run.ThreadID, run.ID)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	d := Delivery{Text: m.Held.Text, Kind: m.Held.Kind, Attachments: m.Held.Attachments}
	if err := core.ReleaseHeldRunMessage(ctx, tx, m.ID); err != nil {
		return false, err
	}
	return true, o.sendTurn(ctx, tx, s, run.ProjectID, m.MsgID, d)
}

// sendTurn sends d to a run's session and marks it in a turn at once (turnStarts): deliveries
// that come before the node reports turn_started are held too.
func (o *Orchestrator) sendTurn(ctx context.Context, tx *core.Tx, s core.AgentSession, projectID, msgID string, d Delivery) error {
	if err := o.send(ctx, tx, s, projectID, msgID, d); err != nil {
		return err
	}
	return core.SetInTurn(ctx, tx, s.ID, true)
}

// turnStarts marks a run's session in a turn when it opens with a first message: in_turn is set
// with the open or send rather than at turn_started, so nothing slips in between (agy, §4.1);
// turn_ended, a crash, park or close clear it (core.SetSessionState keeps it while opening).
func turnStarts(ctx context.Context, tx *core.Tx, e core.Employee, sessionID string, first *protocol.FirstMessage) error {
	if !e.IsRun() || first == nil {
		return nil
	}
	return core.SetInTurn(ctx, tx, sessionID, true)
}

// deliverRun is Deliver for a run: recorded in the thread (or the record's conversation) and sent
// to the run's session. Deliveries are serial (agy ends a turn early on a second prompt, §4.1):
// from the open or send that starts a turn until turn_ended (in_turn, set by turnStarts and
// sendTurn), the message is only kept (held) until FlushRun. No session: reopened
// (resume of its last session), a crashed one reopened in place.
func (o *Orchestrator) deliverRun(ctx context.Context, tx *core.Tx, e core.Employee, d Delivery) (core.Message, error) {
	if err := core.LockProject(ctx, tx, e.ProjectID); err != nil {
		return core.Message{}, err
	}
	if e.Observer() {
		return core.Message{}, o.deliverObserver(ctx, tx, e, d)
	}
	conv := e.Run.ThreadID
	if d.Record != nil {
		conv = d.Record.ConversationID
	}
	msgID := core.NewID("m")
	sess, err := core.LiveSession(ctx, tx, e.ID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return core.Message{}, err
	}
	live := err == nil
	hold, err := runHolds(ctx, tx, e, live && sess.InTurn)
	if err != nil {
		return core.Message{}, err
	}
	if hold {
		d.Record = heldRecord(conv, d, e)
	}
	m, err := o.recordDelivery(ctx, tx, e, d, conv, msgID)
	switch {
	case err != nil || hold:
		return m, err
	case !live:
		return m, o.reopenRun(ctx, tx, e, firstMessage(msgID, d.Text, d))
	case sess.State == "crashed":
		return m, o.reopenWith(ctx, tx, e, sess, *firstMessage(msgID, d.Text, d))
	}
	return m, o.sendTurn(ctx, tx, sess, e.ProjectID, msgID, d)
}

// runHolds: a delivery to a run waits for FlushRun while its turn runs (inTurn) or its thread is
// halted (paused: Resume sends the run on, and its turn's end flushes).
func runHolds(ctx context.Context, tx *core.Tx, e core.Employee, inTurn bool) (bool, error) {
	if inTurn {
		return true, nil
	}
	t, err := core.ThreadByID(ctx, tx, e.Run.ThreadID)
	return err == nil && core.RunsHalted(t.Status), err
}

// heldRecord is the row of a delivery kept while the run's turn runs: the delivery's own record
// (or the usual event / note) with meta.run_held carrying what FlushRun sends later.
func heldRecord(conv string, d Delivery, e core.Employee) *core.NewMessage {
	rec := d.Record
	if rec == nil {
		meta := map[string]any{"to": e.Name}
		if len(d.Attachments) > 0 {
			meta["attachments"] = d.Attachments
		}
		rec = deliveryRecord(conv, d, meta)
	}
	if rec.Meta == nil {
		rec.Meta = map[string]any{}
	}
	rec.Meta[core.RunHeldMeta] = core.RunHeld{Text: d.Text, Kind: d.Kind, Attachments: d.Attachments}
	return rec
}

// reopenRun opens a new session for a run whose last one closed: resume of that conversation
// when the runtime has it, else fresh with the first message alone.
func (o *Orchestrator) reopenRun(ctx context.Context, tx *core.Tx, e core.Employee, first *protocol.FirstMessage) error {
	env, err := o.loadRunEnv(ctx, tx, *e.Run)
	if err != nil {
		return err
	}
	var resume *protocol.ResumeRef
	if last, err := core.LatestSession(ctx, tx, e.ID); err == nil {
		resume, env.emp.Runtime, env.emp.NodeID = resumeRef(last), last.Runtime, last.NodeID // where it ran (moveResume)
	} else if !errors.Is(err, core.ErrNotFound) {
		return err
	}
	_, err = o.openRun(ctx, tx, env, first, resume)
	return o.runLost(ctx, tx, *e.Run, err)
}

// openRun picks a node for the run and opens its session there; *NoNodeError when no usable node
// fits (a run never waits on an offline node as an employee does). A resume on another node or
// runtime is dropped for runRecap at once (moveResume) rather than after resume_failed.
func (o *Orchestrator) openRun(ctx context.Context, tx *core.Tx, env sessionEnv, first *protocol.FirstMessage,
	resume *protocol.ResumeRef) (core.AgentSession, error) {
	pick, err := o.pickNode(ctx, tx, env.emp, env.project, resume != nil, pickOpen)
	if errors.Is(err, ErrNoNode) {
		return core.AgentSession{}, &NoNodeError{Reason: noRunNode}
	}
	if err != nil {
		return core.AgentSession{}, err
	}
	if pick.hold != "" || !pick.usable {
		return core.AgentSession{}, &NoNodeError{Reason: orDefault(pick.hold, noRunNode)}
	}
	if first, resume, err = o.moveResume(ctx, tx, env.emp, pick.node.ID, pick.rt, first, resume); err != nil {
		return core.AgentSession{}, err
	}
	env.emp.Runtime = pick.rt
	if pick.agent != "" {
		env.emp.AgentID = pick.agent
	}
	return o.openOn(ctx, tx, env, pick.node, first, resume, nil)
}

// runLost hands a run whose session could not be (re)opened on any node to the run engine
// (RunLost), which queues it again; other errors, and every error of a DeliverToRun call, pass through.
func (o *Orchestrator) runLost(ctx context.Context, tx *core.Tx, run core.AgentRun, err error) error {
	var none *NoNodeError
	if !errors.As(err, &none) || o.RunLost == nil || ctx.Value(runEngineCall{}) != nil {
		return err
	}
	return o.RunLost(ctx, tx, run, RunLostNoNode)
}

// RunLostNoNode is the kind RunLost is called with: no node can (re)open the run's session.
const RunLostNoNode = "node_lost"

// loadRunEnv is loadEnv for a run: its thread, and the repositories it checks out (all of the
// project's unless the spawn named some).
func (o *Orchestrator) loadRunEnv(ctx context.Context, tx *core.Tx, run core.AgentRun) (sessionEnv, error) {
	env := sessionEnv{emp: run.Subject()}
	var err error
	if env.project, err = o.project(ctx, tx, run.ProjectID); err != nil || run.Observer() {
		return env, err // the observer works in no thread and checks nothing out
	}
	t, err := core.ThreadByID(ctx, tx, run.ThreadID)
	if err != nil {
		return env, err
	}
	env.thread = &t
	env.repos = o.ReposIn(ctx, tx, env.project)
	if len(run.Repos) > 0 {
		env.repos = slices.DeleteFunc(env.repos, func(r ghops.Repo) bool {
			return !slices.ContainsFunc(run.Repos, func(rr core.RunRepo) bool { return strings.EqualFold(rr.Repo, r.Slug) })
		})
	}
	return env, nil
}

// runBase is where a run's branch starts in a repository: the spawn's base there, else the
// thread's usual start point (startPoint).
func runBase(run core.AgentRun, slug string) string {
	i := slices.IndexFunc(run.Repos, func(r core.RunRepo) bool { return strings.EqualFold(r.Repo, slug) })
	if i < 0 {
		return ""
	}
	return run.Repos[i].Base
}

// runRecap is a run's hand-off first message: its original instruction, told to check the branch
// and worktree first (the transcript is gone, §4.1).
func runRecap(run core.AgentRun) string {
	return "（平台）你的会话记录无法恢复（节点重启或换了节点），平台按原指令重开了会话。上次做到一半：先检查分支 " +
		orDefault(run.Branch, "（只读，不推送）") + " 和工作区的现状（git status / git log），已经完成的步骤不要重做，然后接着完成下面的原指令。" +
		"如果某条消息你已经处理过，请忽略。\n\n---\n" + run.Instruction
}

// runCapable keeps the nodes a run may open on: a run that writes needs a daemon that pushes its
// branch (FeatureAgentRuns), and never the node it must leave (AvoidNode, out of quota); every
// node takes an employee or a read-only run.
func runCapable(e core.Employee, nodes []store.Node) []store.Node {
	if !e.IsRun() {
		return nodes
	}
	return slices.DeleteFunc(slices.Clone(nodes), func(n store.Node) bool {
		return n.ID == e.Run.AvoidNode || (!e.Run.ReadOnly && !n.HasFeature(FeatureAgentRuns))
	})
}

// runBaseOf is a run's spawn base in a repository ("" for an employee, no base given, or the
// thread branch: that one is created lazily, so startPoint picks the thread's base until it exists).
func runBaseOf(e core.Employee, t core.Thread, slug string) string {
	if !e.IsRun() {
		return ""
	}
	if b := runBase(*e.Run, slug); b != t.Branch {
		return b
	}
	return ""
}

// SubjectKey names the subject in job meta: run_id for a run, employee_id for an employee.
func SubjectKey(e core.Employee) string {
	if e.IsRun() {
		return "run_id"
	}
	return "employee_id"
}

// setSubjectNode records the node an employee's session runs on; a run keeps its node on the run
// row (the run engine writes it), never on an employee.
func setSubjectNode(ctx context.Context, tx *core.Tx, e core.Employee, nodeID *string) error {
	if e.IsRun() {
		return nil
	}
	return core.SetEmployeeNode(ctx, tx, e.ID, nodeID)
}

// recapOf is a hand-off's first message: the platform's recap of an employee's work, or a run's
// original instruction (runRecap).
func (o *Orchestrator) recapOf(ctx context.Context, tx *core.Tx, e core.Employee) (string, error) {
	if e.IsRun() {
		return runRecap(*e.Run), nil
	}
	return o.handoffSummary(ctx, tx, e)
}

// PushOwner is git.push's employee: the name, or agent/a<n> for a run (its branch
// thread/<no>/agent/a<n>, which daemons with FeatureAgentRuns accept).
func PushOwner(e core.Employee) string {
	if e.IsRun() {
		return "agent/" + e.Name
	}
	return e.Name
}

// RunPrepareFailed hands a run whose worktree could not be prepared on a node to the run engine
// (RunUnprepared); text says why, given the run's name.
func (o *Orchestrator) RunPrepareFailed(ctx context.Context, tx *core.Tx, runID, nodeID string, text func(name string) msg.Text) error {
	r, err := core.SubjectOf(ctx, tx, core.AgentSession{RunID: &runID})
	if err != nil || o.RunUnprepared == nil {
		return ignoreMissing(err)
	}
	return o.RunUnprepared(ctx, tx, *r.Run, nodeID, text(r.Name))
}
