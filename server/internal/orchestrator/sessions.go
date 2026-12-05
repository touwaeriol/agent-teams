package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/sshgw"
	"github.com/touwaeriol/agent-teams/server/internal/status"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Delivery is one message for an employee's session (architecture.md §6.4).
type Delivery struct {
	Text      string
	Kind      string // user | task | mail | answer | system
	Priority  string // now | next | later
	Interrupt bool
	// Attachments go with the message (#58): to a daemon with attachments_v2 as attachments
	// (any type), to an older one as images where they fit (fitAttachments).
	Attachments []core.AttachmentRef
	// Record is the conversation message to store with the msg_id; nil stores a system event
	// in the employee's conversation addressed to it (meta.to).
	Record *core.NewMessage
	// Event is that system event's meta.event (nil: classified by the text's head,
	// core.EventFromText). Unused with a Record.
	Event *core.SystemEvent
	// Words: the text is someone's words (mail between employees), not a platform event: without
	// a Record it is stored as a plain note.
	Words bool
	// Anchor is the task anchor the daemon keeps and re-injects after the runtime compacts
	// (task briefs; shared-members.md §5.2); "" clears it. nil: decided by the member's task
	// (sendAnchor, withOpenAnchor).
	Anchor *string
}

// firstMessage is a delivery that opens (or reopens) a session.
func firstMessage(msgID, text string, d Delivery) *protocol.FirstMessage {
	return &protocol.FirstMessage{MsgID: protocol.MsgID(msgID), Text: text, Attachments: attachmentRefs(dedupeRefs(d.Attachments)), Anchor: d.Anchor}
}

// Deliver records the message and sends it to the employee's session, opening one when needed.
// It takes the project row lock first (core.LockProject): moving a member and opening its
// session update member rows after the message's event, in the order every claim pass uses.
func (o *Orchestrator) Deliver(ctx context.Context, tx *core.Tx, e core.Employee, d Delivery) (core.Message, error) {
	if e.IsRun() {
		return o.deliverRun(ctx, tx, e, d)
	}
	if err := core.LockProject(ctx, tx, e.ProjectID); err != nil {
		return core.Message{}, err
	}
	msgID := core.NewID("m")
	tg, err := o.deliveryTarget(ctx, tx, e, d)
	if err != nil {
		return core.Message{}, err
	}
	e, d = tg.emp, tg.d
	var m core.Message
	if tg.conv != "" {
		if m, err = o.recordDelivery(ctx, tx, e, d, tg.conv, msgID); err != nil {
			return m, err
		}
	}
	if !tg.wake {
		return m, nil // an ended thread's employee or a member without a thread: the message is only kept
	}
	o.wake(tx, e.ID)
	sess, err := core.LiveSession(ctx, tx, e.ID)
	switch {
	case errors.Is(err, core.ErrNotFound):
		if held, err := o.appendHeld(ctx, tx, e, firstMessage(msgID, d.Text, d)); held || err != nil {
			return m, err
		}
		text, resume, err := o.continuation(ctx, tx, e, d.Text)
		if err != nil {
			return m, err
		}
		_, err = o.openSession(ctx, tx, e, firstMessage(msgID, text, d), resume)
		return m, err
	case err != nil:
		return m, err
	case sess.State == "crashed":
		return m, o.reopen(ctx, tx, e, sess, firstMessage(msgID, d.Text, d))
	}
	if d.Anchor, err = sendAnchor(ctx, tx, e, d); err != nil {
		return m, err
	}
	return m, o.send(ctx, tx, sess, e.ProjectID, msgID, d)
}

// target is where a delivery goes.
type target struct {
	emp  core.Employee // the employee as it works now (a project member pinned to its work thread)
	d    Delivery      // the delivery, its text headed when the member works in another thread
	conv string        // the conversation its row goes to ("" = none)
	wake bool          // the employee's session gets it
}

// deliveryTarget decides where a delivery is recorded and whether the session gets it
// (shared-members.md §6). With a record, the record's conversation (recordTarget). Without one,
// the employee's own conversation; a project member without a thread gets nothing: the mail,
// answer or note is kept where it was made (never in the coordinator conversation), and its
// next task brings it.
func (o *Orchestrator) deliveryTarget(ctx context.Context, tx *core.Tx, e core.Employee, d Delivery) (target, error) {
	e, err := atWork(ctx, tx, e)
	if err != nil {
		return target{}, err
	}
	if d.Record != nil {
		return o.recordTarget(ctx, tx, e, d)
	}
	tg := target{emp: e, d: d}
	if e.ProjectMember() && e.CurrentThreadID == nil {
		return tg, nil
	}
	if tg.conv, err = o.conversationOf(ctx, tx, e); err != nil {
		return tg, err
	}
	tg.wake, err = o.awake(ctx, tx, e)
	return tg, err
}

// recordTarget: the message is recorded in its record's conversation. A project member that does
// not work in that thread now moves there when it has no task; while its task is in another
// thread it gets the message in its current session, headed "[#N · 来自 X 的留言]", without
// switching.
func (o *Orchestrator) recordTarget(ctx context.Context, tx *core.Tx, e core.Employee, d Delivery) (target, error) {
	tg := target{emp: e, d: d, conv: d.Record.ConversationID}
	t, other, err := otherThread(ctx, tx, e, tg.conv)
	if err != nil {
		return tg, err
	}
	if other {
		if tg, err = o.reachElsewhere(ctx, tx, tg, t); err != nil {
			return tg, err
		}
	}
	tg.wake, err = o.awake(ctx, tx, tg.emp)
	return tg, err
}

// reachElsewhere brings a message of thread t to a project member working elsewhere (or nowhere).
func (o *Orchestrator) reachElsewhere(ctx context.Context, tx *core.Tx, tg target, t core.Thread) (target, error) {
	stay, err := staysPut(ctx, tx, tg.emp)
	if err != nil {
		return tg, err
	}
	if !stay {
		tg.emp, err = o.MoveToThread(ctx, tx, tg.emp, t.ID)
		return tg, err
	}
	tg.d.Text = elsewhereHeader(t.No, tg.d) + "\n" + tg.d.Text
	return tg, nil
}

// staysPut: a project member with a task, or in the middle of a turn in a going thread, is not
// moved to another thread (moving closes its session).
func staysPut(ctx context.Context, q core.DB, e core.Employee) (bool, error) {
	_, err := core.CurrentTaskOf(ctx, q, e)
	if !errors.Is(err, core.ErrNotFound) {
		return err == nil, err
	}
	s, err := core.LiveSession(ctx, q, e.ID)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil || !s.InTurn || s.State != "active" {
		return false, err
	}
	if s.ThreadID != nil {
		t, terr := core.ThreadByID(ctx, q, *s.ThreadID)
		if terr != nil || threadOver(t.Status) {
			return false, ignoreMissing(terr)
		}
	}
	return true, nil
}

// inTurnElsewhere reports whether a project member is currently running a turn in another thread.
func inTurnElsewhere(ctx context.Context, q core.DB, e core.Employee, threadID string) (bool, error) {
	if !e.ProjectMember() {
		return false, nil
	}
	s, err := core.LiveSession(ctx, q, e.ID)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return s.State == "active" && s.InTurn && !sameThread(s.ThreadID, &threadID), nil
}

// otherThread returns the thread conv is when it is a thread of a project member's project that
// the member does not work in now (other=false otherwise).
func otherThread(ctx context.Context, q core.DB, e core.Employee, conv string) (core.Thread, bool, error) {
	if !e.ProjectMember() || sameThread(e.CurrentThreadID, &conv) {
		return core.Thread{}, false, nil
	}
	t, err := core.ThreadByID(ctx, q, conv)
	if errors.Is(err, core.ErrNotFound) {
		return t, false, nil
	}
	return t, err == nil && t.ProjectID == e.ProjectID, err
}

// elsewhereKind names what a delivery is in the header of a message from another thread.
var elsewhereKind = map[string]string{"answer": "回答", "task": "任务", "system": "通知"}

// elsewhereHeader heads a message of thread no for a member working in another thread.
func elsewhereHeader(no int, d Delivery) string {
	kind, ok := elsewhereKind[d.Kind]
	if !ok {
		kind = "留言"
	}
	return fmt.Sprintf("[#%d · 来自 %s 的%s]", no, authorName(d.Record.Author), kind)
}

func authorName(author string) string {
	switch author {
	case "user":
		return "用户"
	case "platform", "":
		return "平台"
	}
	return author
}

// awake reports whether the employee's session gets a delivery: not when it works in a thread
// that ended, nor when it is a project member without a thread (no worktree to wake in).
func (o *Orchestrator) awake(ctx context.Context, tx *core.Tx, e core.Employee) (bool, error) {
	if e.ProjectMember() && e.CurrentThreadID == nil {
		return false, nil
	}
	ended, err := o.threadEnded(ctx, tx, e)
	return !ended, err
}

// threadEnded reports whether the employee works in a thread that is done, failed or archived.
func (o *Orchestrator) threadEnded(ctx context.Context, tx *core.Tx, e core.Employee) (bool, error) {
	if e.WorkThreadID() == nil {
		return false, nil
	}
	t, err := core.ThreadByID(ctx, tx, *e.WorkThreadID())
	if err != nil {
		return false, ignoreMissing(err)
	}
	return threadOver(t.Status), nil
}

func threadOver(status string) bool {
	return status == "done" || status == "failed" || status == "archived"
}

// wake shows the employee as busy (waking) from the moment a message is on its way: a parked
// or closed session takes a while to come back before its turn starts.
func (o *Orchestrator) wake(tx *core.Tx, employeeID string) {
	tx.AfterCommit(func(ctx context.Context) {
		o.status.Observe(ctx, employeeID, status.Observation{Kind: status.Woken, Cause: "message"})
	})
}

// resumableClose are close reasons after which the employee's next session picks up the old
// conversation by its SDK session id (thread finished and reopened, user cut off and back, a
// project member back in the thread it left before its next session opened elsewhere).
// A policy violation starts clean; a removed node cannot resume and gets the recap instead.
var resumableClose = []string{"thread_done", "employee_removed", "node_closed", "switch_thread", CloseNodeMove}

// reopenedPrefix starts the first message of a session that resumes after its thread ended
// (the user reopened it, or unarchived and resumed it): the employee goes on from where it was.
const reopenedPrefix = "[平台] 讨论串已重新打开，接着之前的对话继续。\n\n"

// continuation decides how a new session for e starts: resuming the previous session's
// conversation, with the recap prefixed when that session was lost with its node, or fresh.
func (o *Orchestrator) continuation(ctx context.Context, tx *core.Tx, e core.Employee, text string) (string, *protocol.ResumeRef, error) {
	last, err := core.LatestSession(ctx, tx, e.ID)
	if errors.Is(err, core.ErrNotFound) {
		return text, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	if last.CloseReason == "node_removed" {
		summary, err := o.handoffSummary(ctx, tx, e)
		if err != nil {
			return "", nil, err
		}
		return summary + "\n\n---\n" + text, nil, o.resumedNote(ctx, tx, e)
	}
	if fresh := freshReason(e, last); fresh != "" {
		// A project member's session belongs to one thread's worktree (moved), or was cleared
		// after its tasks (context_clear): a fresh one, with a digest of the thread.
		digest, err := o.switchDigest(ctx, tx, e, *e.WorkThreadID(), fresh)
		if err != nil {
			return "", nil, err
		}
		return digest + "\n---\n" + text, nil, nil
	}
	if slices.Contains(resumableClose, last.CloseReason) {
		if last.CloseReason == "thread_done" && e.WorkThreadID() != nil {
			text = reopenedPrefix + text
		}
		return text, resumeRef(last), nil
	}
	return text, nil, nil
}

// CloseContextClear closes a member's session after clear_after_tasks tasks or a context too full
// to compact (shared-members.md §5): the next task starts a fresh session with a thread digest.
const CloseContextClear = "context_clear"

// freshReason is why the employee's next session starts fresh with a thread digest:
// switch_thread (a project member moved threads) or context_clear; "" otherwise.
func freshReason(e core.Employee, last core.AgentSession) string {
	if movedThread(e, last) {
		return "switch_thread"
	}
	if last.CloseReason == CloseContextClear && e.WorkThreadID() != nil {
		return CloseContextClear
	}
	return ""
}

// movedThread reports whether a project member's last session was in another thread than the
// one it works in now; a session whose thread was deleted (thread_id NULL) counts as another
// thread: its conversation belongs to a worktree that is gone, never resumed across cwd.
func movedThread(e core.Employee, last core.AgentSession) bool {
	return e.ProjectMember() && e.CurrentThreadID != nil && !sameThread(last.ThreadID, e.CurrentThreadID)
}

// MoveToThread makes a project member work in a thread (it claimed a task there): its current
// thread is recorded and a live or parked session it has in another thread's worktree is closed
// (switch_thread), so the next message opens a fresh session in this thread's worktree whose
// first message carries a digest of the thread (continuation). Others are returned unchanged.
func (o *Orchestrator) MoveToThread(ctx context.Context, tx *core.Tx, e core.Employee, threadID string) (core.Employee, error) {
	if !e.ProjectMember() {
		return e, nil
	}
	if err := core.SetCurrentThread(ctx, tx, e.ID, &threadID); err != nil {
		return e, err
	}
	e.CurrentThreadID = &threadID
	if err := o.dropOtherThreadHold(ctx, tx, e, threadID); err != nil {
		return e, err
	}
	s, err := core.LiveSession(ctx, tx, e.ID)
	if errors.Is(err, core.ErrNotFound) || (err == nil && sameThread(s.ThreadID, &threadID)) {
		return e, nil
	}
	if err != nil {
		return e, err
	}
	return e, o.closeAll(ctx, tx, []core.AgentSession{s}, "switch_thread")
}

// atWork pins a project member to the thread it works in now (its current task's, else its
// current thread; shared-members.md §3), so paths, conversation and session follow that thread,
// with the agent and model its current task binds (core.BindTask, #93).
func atWork(ctx context.Context, q core.DB, e core.Employee) (core.Employee, error) {
	e, err := core.BindTask(ctx, q, e)
	if err != nil || !e.ProjectMember() {
		return e, err
	}
	th, err := core.WorkThreadOf(ctx, q, e)
	e.CurrentThreadID = th
	return e, err
}

// NodeRemoved closes the sessions of a node that is being deleted; the next message to
// each employee opens a fresh session elsewhere with a handoff summary (§6.2).
func (o *Orchestrator) NodeRemoved(ctx context.Context, tx *core.Tx, nodeID string) error {
	live, err := core.NodeLiveSessions(ctx, tx, nodeID)
	if err != nil {
		return err
	}
	for _, s := range live {
		if err := core.CloseSession(ctx, tx, s.ID, "node_removed"); err != nil {
			return err
		}
	}
	return tx.Gorm(ctx).Table("at_employees").Where("node_id = ?", nodeID).Update("node_id", nil).Error
}

// recordDelivery stores the delivery in conv (its record, else a note addressed to the employee)
// with the msg_id, and emits it on conv's thread.
func (o *Orchestrator) recordDelivery(ctx context.Context, tx *core.Tx, e core.Employee, d Delivery, conv, msgID string) (core.Message, error) {
	rec := d.Record
	if rec == nil {
		meta := map[string]any{"to": e.Name}
		if len(d.Attachments) > 0 {
			meta["attachments"] = d.Attachments // shown on the note; keeps the files while the thread lives
		}
		rec = deliveryRecord(conv, d, meta)
	}
	if rec.Meta == nil {
		rec.Meta = map[string]any{}
	}
	rec.Meta["msg_id"] = msgID
	if e.IsRun() {
		rec.Meta["run_id"] = e.ID
	}
	return o.insertEmit(ctx, tx, e, rec)
}

// insertEmit stores rec (with its thread's number) and emits it on that thread.
func (o *Orchestrator) insertEmit(ctx context.Context, tx *core.Tx, e core.Employee, rec *core.NewMessage) (core.Message, error) {
	var thread *string
	if no, err := core.ThreadNoOf(ctx, tx, &rec.ConversationID); err == nil && no != nil {
		rec.Meta["thread_no"], thread = *no, &rec.ConversationID
	}
	m, err := core.InsertMessage(ctx, tx, *rec)
	if err != nil {
		return m, err
	}
	return m, tx.EmitMessage(ctx, e.ProjectID, thread, m)
}

// RecordEvent stores a platform text the employee got some other way (folded into a first
// message) as a system event in its conversation, addressed to it; nothing is sent.
func (o *Orchestrator) RecordEvent(ctx context.Context, tx *core.Tx, e core.Employee, text string, ev core.SystemEvent) error {
	if e.ProjectMember() && e.CurrentThreadID == nil {
		return nil // no conversation of its own (deliveryTarget)
	}
	conv, err := o.conversationOf(ctx, tx, e)
	if err != nil {
		return err
	}
	_, err = o.insertEmit(ctx, tx, e, core.EventRecord(conv, text, ev, map[string]any{"to": e.Name}))
	return err
}

// deliveryRecord is the row of a delivery stored without a record: a note for someone's words, else
// a system event.
func deliveryRecord(conv string, d Delivery, meta map[string]any) *core.NewMessage {
	if d.Words {
		return &core.NewMessage{ConversationID: conv, Role: "system", Author: "platform", Kind: "note", Content: d.Text, Meta: meta}
	}
	return core.EventRecord(conv, d.Text, eventOf(d), meta)
}

// eventOf is the system event of a delivery stored without a record.
func eventOf(d Delivery) core.SystemEvent {
	if d.Event != nil {
		return *d.Event
	}
	return core.EventFromText(d.Text)
}

// conversationOf is the conversation an employee's messages belong to.
func (o *Orchestrator) conversationOf(ctx context.Context, tx *core.Tx, e core.Employee) (string, error) {
	if th := e.WorkThreadID(); th != nil {
		return *th, nil
	}
	userID, err := ownerOf(ctx, tx, e.ProjectID)
	if err != nil {
		return "", err
	}
	return core.EnsureCoordinatorConversation(ctx, tx, userID, e.ProjectID)
}

func ownerOf(ctx context.Context, q core.DB, projectID string) (string, error) {
	return core.ProjectOwner(ctx, q, projectID)
}

func (o *Orchestrator) send(ctx context.Context, tx *core.Tx, s core.AgentSession, projectID, msgID string, d Delivery) error {
	if s.NodeID == nil {
		return ErrNoNode
	}
	f, err := o.fitAttachments(ctx, tx, *s.NodeID, projectID, d.Text, dedupeRefs(d.Attachments))
	if err != nil {
		return err
	}
	prio := d.Priority
	if prio == "" {
		prio = "next"
	}
	if d.Interrupt || prio == "now" {
		o.markInterrupted(ctx, s.ID)
	}
	kind := protocol.SessionSendKind(orDefault(d.Kind, "system"))
	body := protocol.SessionSend{SessionID: protocol.SessionID(s.ID), MsgID: protocol.MsgID(msgID), Text: f.text,
		Priority: protocol.SessionSendPriority(prio), Kind: &kind, InterruptFirst: d.Interrupt, Images: f.images,
		Attachments: f.atts, Anchor: d.Anchor}
	_, err = o.gw.Enqueue(ctx, tx, *s.NodeID, nodegw.Command{Type: protocol.TypeSessionSend, Body: body,
		SessionID: s.ID, OpenGen: s.OpenGen, Meta: f.meta()})
	return err
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// openSession creates a logical session on a node and queues git.prepare + session.open. When no
// node can run it (pickNode hold) the messages are held instead and the session is the zero value.
func (o *Orchestrator) openSession(ctx context.Context, tx *core.Tx, e core.Employee, first *protocol.FirstMessage,
	resume *protocol.ResumeRef) (core.AgentSession, error) {
	env, err := o.loadEnv(ctx, tx, e)
	if err != nil {
		return core.AgentSession{}, err
	}
	if e.IsRun() {
		s, err := o.openRun(ctx, tx, env, first, resume)
		return s, o.runLost(ctx, tx, *e.Run, err)
	}
	e = env.emp
	if err := o.pinThread(ctx, tx, e); err != nil {
		return core.AgentSession{}, err
	}
	worked, err := o.workedHere(ctx, tx, e)
	if err != nil {
		return core.AgentSession{}, err
	}
	pick, err := o.pickNode(ctx, tx, e, env.project, resume != nil || worked, pickOpen)
	if err != nil {
		return core.AgentSession{}, err
	}
	if pick.hold != "" {
		return core.AgentSession{}, o.hold(ctx, tx, e, first, resume, pick.hold)
	}
	node, rt := pick.node, pick.rt
	if e, err = pinLocal(ctx, tx, e, node.ID); err != nil {
		return core.AgentSession{}, err
	}
	if first, resume, err = o.moveResume(ctx, tx, e, node.ID, rt, first, resume); err != nil {
		return core.AgentSession{}, err
	}
	if e, err = switchAgent(ctx, tx, e, pick.agent, rt); err != nil {
		return core.AgentSession{}, err
	}
	env.emp = e
	return o.openOn(ctx, tx, env, node, first, resume, nil)
}

// openOn creates the session row on the chosen node, records the employee there and queues
// git.prepare + session.open (imp: a session moved from another node, move.go).
func (o *Orchestrator) openOn(ctx context.Context, tx *core.Tx, env sessionEnv, node store.Node, first *protocol.FirstMessage,
	resume *protocol.ResumeRef, imp *protocol.SessionImport) (core.AgentSession, error) {
	e := env.emp
	paths := PathsOf(e, env.thread)
	sess, err := core.InsertSession(ctx, tx, subjectSession(e, core.NewSession{NodeID: node.ID, Runtime: e.Runtime,
		Cwd: paths.Cwd, Branch: paths.Branch, PermissionMode: "default", ThreadID: env.threadID()}))
	if err != nil {
		return sess, err
	}
	if e.IsRun() {
		if err := core.SetAgentRunPlace(ctx, tx, e.ID, node.ID, sess.ID); err != nil {
			return sess, err
		}
	}
	if err := o.placeEmployee(ctx, tx, e, node.ID, o.checkoutPaths(ctx, tx, paths, env)); err != nil {
		return sess, err
	}
	return sess, o.queueOpen(ctx, tx, env, node, sess, first, resume, imp)
}

// pinLocal pins a session's employee working in a local folder (Spec.Local) to the node its first
// session opens on: from then on it is the employee's only candidate (spec.node_ids), so the
// folder and the files in it stay usable; the session waits for that node when it is offline.
func pinLocal(ctx context.Context, tx *core.Tx, e core.Employee, nodeID string) (core.Employee, error) {
	if !e.Spec.Solo || !e.Spec.Local || len(e.Spec.NodeIDs) > 0 {
		return e, nil
	}
	e.Spec.NodeIDs = []string{nodeID}
	return e, core.SetSpecNodes(ctx, tx, e.ID, e.Spec.NodeIDs)
}

// pinThread records the thread a project member opens a session in as its current thread.
func (o *Orchestrator) pinThread(ctx context.Context, tx *core.Tx, e core.Employee) error {
	if !e.ProjectMember() || e.CurrentThreadID == nil {
		return nil
	}
	return core.SetCurrentThread(ctx, tx, e.ID, e.CurrentThreadID)
}

// sessionEnv is what opening a session needs to know besides the employee.
type sessionEnv struct {
	emp     core.Employee
	project store.Project
	thread  *core.Thread
	repos   []ghops.Repo
}

// threadID is the thread the session works in (nil: coordinator).
func (env sessionEnv) threadID() *string {
	if env.thread == nil {
		return nil
	}
	return &env.thread.ID
}

// slugs lists the repositories checked out for the employee (none for the coordinator).
func (env sessionEnv) slugs() []string {
	if env.emp.Tier == "coordinator" || env.thread == nil {
		return nil
	}
	out := make([]string, len(env.repos))
	for i, r := range env.repos {
		out[i] = r.Slug
	}
	return out
}

// gitHosts are the standalone repositories' hosts (deduplicated, with their transport) the
// session's git may get credentials for (git-repos.md §5).
func (env sessionEnv) gitHosts() []protocol.SessionOpenGitHostsElem {
	var out []protocol.SessionOpenGitHostsElem
	seen := map[string]bool{}
	for _, r := range env.repos {
		g := r.GitRepo()
		if g == nil || g.CredentialID == nil || seen[g.Transport+"|"+g.Host] {
			continue
		}
		seen[g.Transport+"|"+g.Host] = true
		out = append(out, protocol.SessionOpenGitHostsElem{Transport: protocol.SessionOpenGitHostsElemTransport(g.Transport), Host: g.Host})
	}
	return out
}

// checkoutPaths are the per-repository checkouts of an employee (cleanup removes them).
func (o *Orchestrator) checkoutPaths(ctx context.Context, q core.DB, p Paths, env sessionEnv) []string {
	slugs := env.slugs()
	if len(slugs) == 0 {
		if env.emp.Spec.Solo {
			// A session's local folder is not a checkout: never cleaned up as one (nor taken for a
			// legacy single-repository checkout once a repository is added); deleting the session
			// purges it.
			return []string{}
		}
		return []string{p.Cwd}
	}
	out := make([]string, len(slugs))
	for i, slug := range slugs {
		out[i] = o.CheckoutCwd(ctx, q, env.emp, *env.thread, slug, len(slugs))
	}
	return out
}

// subjectSession sets who a new session belongs to: the employee, or the run of a run's Subject.
func subjectSession(e core.Employee, n core.NewSession) core.NewSession {
	if e.IsRun() {
		n.RunID = &e.ID
	} else {
		n.EmployeeID = e.ID
	}
	return n
}

func (o *Orchestrator) loadEnv(ctx context.Context, tx *core.Tx, e core.Employee) (sessionEnv, error) {
	if e.IsRun() {
		env, err := o.loadRunEnv(ctx, tx, *e.Run)
		env.emp = e // keeps the runtime and agent the session was opened with
		return env, err
	}
	e, err := atWork(ctx, tx, e)
	if err != nil {
		return sessionEnv{emp: e}, err
	}
	env := sessionEnv{emp: e}
	if env.project, err = o.project(ctx, tx, e.ProjectID); err != nil {
		return env, err
	}
	if th := e.WorkThreadID(); th != nil {
		t, err := core.ThreadByID(ctx, tx, *th)
		if err != nil {
			return env, err
		}
		env.thread = &t
	}
	env.repos = o.ReposIn(ctx, tx, env.project)
	return env, nil
}

func (o *Orchestrator) placeEmployee(ctx context.Context, tx *core.Tx, e core.Employee, nodeID string, paths []string) error {
	if err := setSubjectNode(ctx, tx, e, &nodeID); err != nil {
		return err
	}
	th := e.WorkThreadID()
	if th == nil {
		return nil
	}
	_, err := store.Exec(ctx, tx, `INSERT INTO at_thread_nodes (thread_id, node_id, paths) VALUES ($1, $2, $3::text[])
		ON CONFLICT (thread_id, node_id) DO UPDATE SET cleaned_at = NULL,
		paths = ARRAY(SELECT DISTINCT unnest(at_thread_nodes.paths || EXCLUDED.paths) ORDER BY 1)`,
		*th, nodeID, paths)
	return err
}

// queueOpen enqueues git.prepare (when the employee works in the repository) and session.open.
func (o *Orchestrator) queueOpen(ctx context.Context, tx *core.Tx, env sessionEnv, node store.Node, sess core.AgentSession,
	first *protocol.FirstMessage, resume *protocol.ResumeRef, imp *protocol.SessionImport) error {
	if err := turnStarts(ctx, tx, env.emp, sess.ID, first); err != nil {
		return err
	}
	prepare, err := o.queuePrepare(ctx, tx, env, node.ID, false)
	if err != nil {
		return err
	}
	first, fitMeta, err := o.fitFirst(ctx, tx, node.ID, env.emp.ProjectID, first)
	if err != nil {
		return err
	}
	system, err := o.systemAppend(ctx, tx, env.emp, env.thread, env.project)
	if err != nil {
		return err
	}
	rules, err := o.Rules(ctx, tx, env.emp.ProjectID, env.emp.WorkThreadID(), env.emp.Name)
	if err != nil {
		return err
	}
	window, err := core.LastContextWindow(ctx, tx, env.emp.ID, env.emp.Runtime)
	if err != nil {
		return err
	}
	controls := false
	if env.emp.Spec.Solo {
		if controls, err = core.NodeHasFeature(ctx, tx, node.ID, FeatureSessionControls); err != nil {
			return err
		}
	}
	agent, err := core.NodeHasFeature(ctx, tx, node.ID, FeatureAgentSpec)
	if err != nil {
		return err
	}
	open, err := buildOpen(sessionInput{emp: env.emp, thread: env.thread, project: env.project, node: node, sess: sess,
		prepare: prepare, first: first, resume: resume, system: system, rules: rules, hasRepo: env.project.HasRepos(), // the credential channel is fixed when the session opens
		repos: env.slugs(), protRefs: o.protectedRefs(ctx, tx, env), gitHosts: env.gitHosts(),
		window: window, controls: controls, agentSpec: agent})
	if err != nil {
		return err
	}
	if open.Anchor, err = openAnchor(ctx, tx, env.emp, first); err != nil {
		return err
	}
	open.Import = imp
	// The servers the role is granted in the project (remote-servers.md §7.1); none for the
	// coordinator, the lead, read-only roles and daemons without ssh_gateway.
	if open.SshServers, err = sshgw.SessionServers(ctx, o.store, tx, node.ID, sess.ID); err != nil {
		return err
	}
	if o.SharedFolder != nil {
		if open.Fs, err = o.SharedFolder(ctx, tx, env.project.UserID, node.ID, env.project.ID); err != nil {
			return err
		}
	}
	if err := grantMemoryFiles(ctx, tx, node.ID, env.emp, &open); err != nil {
		return err
	}
	if err := o.addSkills(ctx, tx, env.project.UserID, env.emp, &open); err != nil {
		return err
	}
	if err := o.addMcpServers(ctx, tx, env.project.UserID, env.emp, &open); err != nil {
		return err
	}
	if err := recordMode(ctx, tx, sess.ID, open); err != nil {
		return err
	}
	agentOpen(&open)
	_, err = o.gw.Enqueue(ctx, tx, node.ID, nodegw.Command{Type: protocol.TypeSessionOpen, Body: open,
		SessionID: sess.ID, OpenGen: sess.OpenGen, Meta: fitMeta})
	o.touch(tx, env.emp.ID, "session.open")
	return err
}

// recordMode keeps the mode, model and effort the session opens in, so SetMode and the session's
// controls know what it runs in (Codex and Antigravity: as set_mode values, openMode).
func recordMode(ctx context.Context, tx *core.Tx, sessionID string, open protocol.SessionOpen) error {
	return recordOpenControls(ctx, tx, sessionID, open)
}

// setPermissionMode records the permission mode a session runs in.
func setPermissionMode(ctx context.Context, tx *core.Tx, sessionID, mode string) error {
	return tx.Gorm(ctx).Table("at_agent_sessions").Where("id = ?", sessionID).Update("permission_mode", mode).Error
}

// protectedRefs are the thread branch (not in a session, where it is the employee's own) and,
// in every repository, the thread's base, the project's base and the upstream's default branch
// (which differs from the base when the project works from, say, develop).
func (o *Orchestrator) protectedRefs(ctx context.Context, q core.DB, env sessionEnv) []string {
	refs := []string{}
	if env.thread == nil {
		return refs
	}
	if !env.thread.Solo() {
		refs = append(refs, env.thread.Branch) // a session's employee pushes its own branch
	}
	for _, r := range env.repos {
		for _, b := range []string{o.BaseFor(ctx, q, *env.thread, r), r.Base(), o.upstreamDefault(ctx, r)} {
			if b != "" && !slices.Contains(refs, b) {
				refs = append(refs, b)
			}
		}
	}
	return refs
}

// queuePrepare queues one git.prepare per repository for an employee's checkouts; nil when it needs none.
func (o *Orchestrator) queuePrepare(ctx context.Context, tx *core.Tx, env sessionEnv, nodeID string, fetchOnly bool) ([]string, error) {
	if env.emp.Tier == "coordinator" || env.thread == nil {
		return nil, nil
	}
	jobs := make([]string, 0, len(env.repos))
	for _, r := range env.repos {
		job, err := o.prepareRepo(ctx, tx, env, nodeID, r, prepareOpts{fetchOnly: fetchOnly})
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

// prepareOpts: fetchOnly marks a refresh of an open session; sync (with its meta) brings an
// existing worktree up to date before a task (shared-members.md §4.2).
type prepareOpts struct {
	fetchOnly bool
	sync      *protocol.GitPrepareSync
	meta      map[string]any
}

// prepareRepo queues git.prepare of one repository: the employee's branch, started from the
// thread branch when it exists in that repository, else from the thread's base there.
func (o *Orchestrator) prepareRepo(ctx context.Context, tx *core.Tx, env sessionEnv, nodeID string, r ghops.Repo, opts prepareOpts) (string, error) {
	p := PathsOf(env.emp, env.thread)
	base := orDefault(runBaseOf(env.emp, *env.thread, r.Slug), o.startPoint(ctx, tx, *env.thread, r))
	mode := protocol.GitPrepareMode(orDefault(env.project.WorkMode, "worktree"))
	job := core.NewID("g")
	cwd := o.CheckoutCwd(ctx, tx, env.emp, *env.thread, r.Slug, len(env.repos))
	body := protocol.GitPrepare{JobID: protocol.JobID(job), ProjectID: env.project.ID, Repo: protocol.Repo(r.NodeRepo()),
		RemoteURL: o.gh.NodeRemote(r), Mode: mode, Cwd: protocol.RelPath(cwd), Branch: p.Branch, Base: &base, Fetch: true, Sync: opts.sync}
	if mode == "worktree" {
		shared := protocol.RelPath(sharedFor(env.project.ID, r.Slug, cwd == p.Cwd))
		body.Shared = &shared
	}
	meta := map[string]any{"purpose": "prepare", SubjectKey(env.emp): env.emp.ID, "fetch_only": opts.fetchOnly, "repo": r.Slug, "base": base}
	maps.Copy(meta, opts.meta)
	_, err := o.gw.Enqueue(ctx, tx, nodeID, nodegw.Command{Type: protocol.TypeGitPrepare, Body: body, Meta: meta})
	return job, err
}

// FeatureGitSync is the hello feature of daemons that sync an existing worktree (git.prepare sync).
const FeatureGitSync = "git_sync"

// FeatureReviewSHA is the hello feature of daemons that check out and verify a review sync's
// expect_sha (fetching again while the commit is not there yet). Older daemons reject the field.
const FeatureReviewSHA = "git_review_sha"

// FeatureSyncMerge is the hello feature of daemons that merge a member sync's upstream commits
// (sync.merge, soft dependencies) and report merged_upstreams. Older daemons reject the field.
const FeatureSyncMerge = "git_sync_merge"

// QueueSync queues one git.prepare with sync per repository of the employee's thread, so the
// task about to start sees the current thread branch (member) or the branch under review
// (review, at the commits in expect: repository → sha, see ExpectedSHA); meta comes back with
// each result. It returns how many jobs it queued: 0 when the daemon cannot sync, the project
// checks out full clones, or (member) there is nothing to sync yet (no session in this thread
// so far: it will be opened and prepared anyway). A review syncs even then: the job creates
// the worktree, on the node the session will open on, and checks out the branch under review
// (a reviewer's first review in a thread must not see the thread branch instead). So does a
// member sync with upstream commits to merge (ups, soft dependencies), on daemons that can
// (FeatureSyncMerge): each repository's job merges the upstreams' commits in that repository.
func (o *Orchestrator) QueueSync(ctx context.Context, tx *core.Tx, e core.Employee, sync protocol.GitPrepareSync,
	expect map[string]string, ups []Upstream, meta map[string]any) (int, error) {
	review := sync.Mode == protocol.GitPrepareSyncModeReview
	worked, err := o.workedHere(ctx, tx, e)
	if err != nil || (!worked && !review && len(ups) == 0) {
		return 0, err
	}
	env, err := o.loadEnv(ctx, tx, e)
	if err != nil || env.thread == nil || env.project.WorkMode == "clone" || len(env.repos) == 0 {
		return 0, err
	}
	nodeID, err := o.syncNode(ctx, tx, env, worked)
	if err != nil || nodeID == "" {
		return 0, err
	}
	if ok, err := core.NodeHasFeature(ctx, tx, nodeID, FeatureGitSync); err != nil || !ok {
		return 0, err
	}
	withSHA, err := core.NodeHasFeature(ctx, tx, nodeID, FeatureReviewSHA)
	if err != nil {
		return 0, err
	}
	withMerge, err := core.NodeHasFeature(ctx, tx, nodeID, FeatureSyncMerge)
	if err != nil || (!worked && !review && !withMerge) {
		return 0, err
	}
	if !worked || nodeID != *env.emp.NodeID {
		p := PathsOf(env.emp, env.thread)
		if err := o.placeEmployee(ctx, tx, env.emp, nodeID, o.checkoutPaths(ctx, tx, p, env)); err != nil {
			return 0, err
		}
	}
	meta = maps.Clone(meta)
	meta["purpose"] = "sync"
	for _, r := range env.repos {
		s := sync
		if want := ExpectedSHA(expect, r.Slug, len(env.repos)); review && withSHA && fullSHA(want) {
			s.ExpectSHA = &want
		}
		if !review && withMerge {
			s.Merge = mergeItems(ups, r.Slug, len(env.repos))
		}
		if _, err := o.prepareRepo(ctx, tx, env, nodeID, r, prepareOpts{sync: &s, meta: meta}); err != nil {
			return 0, err
		}
	}
	return len(env.repos), nil
}

// syncNode is the node a pre-task sync runs on: the node of the employee's live session, else the
// node its next session will open on (pickNode with the same stay rule as openSession: a worked
// employee may leave a node over the user's thresholds, and the sync must create the worktree
// where the session will be); "" when there is none.
func (o *Orchestrator) syncNode(ctx context.Context, tx *core.Tx, env sessionEnv, worked bool) (string, error) {
	if worked {
		live, err := core.LiveSession(ctx, tx, env.emp.ID)
		if err == nil && live.NodeID != nil {
			return *live.NodeID, nil
		}
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return "", err
		}
	}
	pick, err := o.pickNode(ctx, tx, env.emp, env.project, worked, pickSync)
	if errors.Is(err, ErrNoNode) || (err == nil && pick.hold != "") {
		return "", nil
	}
	return pick.node.ID, err
}

// Upstream is a soft dependency whose commits a member sync merges: the upstream's member
// branch and its submitted commit per repository (keyed like ExpectedSHA's expect).
type Upstream struct {
	Ref  string
	SHAs map[string]string
}

// mergeItems are the upstream commits to merge in repository repo, in dependency order.
func mergeItems(ups []Upstream, repo string, repos int) []protocol.GitMergeUpstream {
	var out []protocol.GitMergeUpstream
	for _, u := range ups {
		if sha := ExpectedSHA(u.SHAs, repo, repos); fullSHA(sha) {
			out = append(out, protocol.GitMergeUpstream{Ref: u.Ref, SHA: sha})
		}
	}
	return out
}

// ExpectedSHA is the commit expected in repository repo of a review: expect[repo], or for a
// single-repository project the head recorded without a repository (key "").
func ExpectedSHA(expect map[string]string, repo string, repos int) string {
	if sha, ok := expect[repo]; ok {
		return sha
	}
	if repos == 1 {
		return expect[""]
	}
	return ""
}

func fullSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// workedHere reports whether the employee has a node and opened a session in the thread it
// works in before (so its worktree there exists).
func (o *Orchestrator) workedHere(ctx context.Context, tx *core.Tx, e core.Employee) (bool, error) {
	if e.NodeID == nil {
		return false, nil
	}
	last, err := core.LatestSession(ctx, tx, e.ID)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	return err == nil && sameThread(last.ThreadID, e.WorkThreadID()), err
}

func sameThread(a, b *string) bool {
	return a != nil && b != nil && *a == *b
}

// sharedFor is the shared clone a worktree hangs off: the legacy single clone for legacy checkouts.
func sharedFor(projectID, slug string, legacy bool) string {
	if legacy {
		return LegacySharedDir(projectID)
	}
	return SharedDir(projectID, slug)
}

// NodeOnline reports whether the node has a live link to this replica's gateway.
func (o *Orchestrator) NodeOnline(nodeID string) bool { return o.gw.Online(nodeID) }

// RefreshWorktree queues a fetch for a read-only session's worktree before review messages (§10.2).
func (o *Orchestrator) RefreshWorktree(ctx context.Context, tx *core.Tx, e core.Employee) error {
	if !readOnly(e) {
		return nil
	}
	if ok, err := o.workedHere(ctx, tx, e); err != nil || !ok {
		return err
	}
	env, err := o.loadEnv(ctx, tx, e)
	if err != nil {
		return err
	}
	_, err = o.queuePrepare(ctx, tx, env, *e.NodeID, true)
	return err
}

// switchAgent records the role agent and runtime the employee's new session runs on (a role with
// several agents, pickNode). The /model pick goes with the old runtime: its id would not run on a
// new one, so it is cleared when the runtime changes (kept between agents of the same runtime).
func switchAgent(ctx context.Context, tx *core.Tx, e core.Employee, agent, rt string) (core.Employee, error) {
	if rt == "" || (rt == e.Runtime && agent == e.AgentID) {
		return e, nil
	}
	set := map[string]any{"runtime": rt, "agent_id": agent}
	if rt != e.Runtime {
		set["model"], e.Model = "", ""
	}
	err := tx.Gorm(ctx).Table("at_employees").Where("id = ?", e.ID).Updates(set).Error
	e.Runtime, e.AgentID = rt, agent
	return e, err
}

// moveResume turns a resume into a recap (recapOf) when the session opens on another node than the one
// that holds the old conversation's transcript, or on another runtime.
func (o *Orchestrator) moveResume(ctx context.Context, tx *core.Tx, e core.Employee, nodeID, runtime string,
	first *protocol.FirstMessage, resume *protocol.ResumeRef) (*protocol.FirstMessage, *protocol.ResumeRef, error) {
	if resume == nil || ((e.NodeID == nil || *e.NodeID == nodeID) && runtime == e.Runtime) {
		return first, resume, nil
	}
	summary, err := o.recapOf(ctx, tx, e)
	if err != nil {
		return first, resume, err
	}
	moved := protocol.FirstMessage{MsgID: protocol.MsgID(core.NewID("m")), Text: summary}
	if first != nil {
		moved = *first
		moved.Text = summary + "\n\n---\n" + strings.TrimPrefix(first.Text, reopenedPrefix)
	}
	return &moved, nil, o.resumedNote(ctx, tx, e)
}

// reopen starts a new open generation of the same logical session with resume.
func (o *Orchestrator) reopen(ctx context.Context, tx *core.Tx, e core.Employee, s core.AgentSession, first *protocol.FirstMessage) error {
	gen, err := core.BumpOpenGen(ctx, tx, s.ID)
	if err != nil {
		return err
	}
	if err := core.SupersedeOldGen(ctx, tx, s.ID, gen); err != nil {
		return err
	}
	s.OpenGen, s.State = gen, "opening"
	env, err := o.loadEnv(ctx, tx, e)
	if err != nil {
		return err
	}
	node, err := o.store.On(tx).NodeOf(ctx, env.project.UserID, deref(s.NodeID))
	if err != nil {
		return o.handoff(ctx, tx, e, s, first)
	}
	return o.queueOpen(ctx, tx, env, node, s, first, resumeRef(s), nil)
}

func resumeRef(s core.AgentSession) *protocol.ResumeRef {
	if s.SDKSessionID == nil && s.CodexThreadID == nil {
		return nil
	}
	return &protocol.ResumeRef{SDKSessionID: s.SDKSessionID, CodexThreadID: s.CodexThreadID}
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// handoff closes a session and opens a fresh one whose first message is the recap (§6.2):
// the node lost the transcript (resume_failed) or the session had to move. Messages that were
// on their way to the old session (its first message and undelivered sends) follow the recap
// in the same first message, and the chat gets a quiet "会话已恢复" note.
func (o *Orchestrator) handoff(ctx context.Context, tx *core.Tx, e core.Employee, s core.AgentSession, pending *protocol.FirstMessage) error {
	if err := o.closeSession(ctx, tx, s, "employee_removed"); err != nil {
		return err
	}
	summary, err := o.recapOf(ctx, tx, e)
	if err != nil {
		return err
	}
	queued, err := o.inFlight(ctx, tx, s, pending)
	if err != nil {
		return err
	}
	first, err := o.fold(ctx, tx, s.ID, summary, queued)
	if err != nil {
		return err
	}
	if err := setSubjectNode(ctx, tx, e, nil); err != nil {
		return err
	}
	e.NodeID = nil
	if _, err := o.openSession(ctx, tx, e, first, nil); err != nil {
		return err
	}
	return o.resumedNote(ctx, tx, e)
}

// inFlight lists the messages the old session never got: the pending first message (or the
// first message of its last session.open) and its undelivered session.send commands, in order.
// A msg_id met again keeps its first place but takes the later text: a reopen that folded
// messages into its first message reuses the msg_id of the first one (fold).
func (o *Orchestrator) inFlight(ctx context.Context, tx *core.Tx, s core.AgentSession, pending *protocol.FirstMessage) ([]protocol.FirstMessage, error) {
	rows, err := store.Query(ctx, tx, `SELECT CASE WHEN c.type = 'session.open' THEN c.body->'first_message' ELSE c.body END, c.meta
		FROM at_node_commands c
		WHERE c.session_id = $1 AND (c.type = 'session.send' OR (c.type = 'session.open' AND jsonb_exists(c.body, 'first_message')
			AND c.body->'first_message' <> 'null'::jsonb))
		AND EXISTS (SELECT 1 FROM at_messages m WHERE m.meta->>'msg_id' =
			COALESCE(c.body->'first_message'->>'msg_id', c.body->>'msg_id') AND m.delivered_at IS NULL)
		ORDER BY c.created_at, c.seq`, s.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.FirstMessage
	at := map[protocol.MsgID]int{} // place in out of a message from the commands
	if pending != nil {
		out, at[pending.MsgID] = append(out, *pending), -1
	}
	for rows.Next() {
		var raw, meta []byte
		if err := rows.Scan(&raw, &meta); err != nil {
			return nil, err
		}
		var m protocol.FirstMessage
		if json.Unmarshal(raw, &m) != nil || m.MsgID == "" {
			continue
		}
		m = unfit(m, meta) // as it was before an old daemon's rewrite: the new node gets it whole
		i, seen := at[m.MsgID]
		switch {
		case !seen:
			out, at[m.MsgID] = append(out, m), len(out)
		case i >= 0:
			out[i] = m
		}
	}
	return out, rows.Err()
}

// markForwarded stamps messages folded into a first message as delivered (it carries them),
// and hands each newly stamped one to Delivered as if the node had reported it for sessionID.
func (o *Orchestrator) markForwarded(ctx context.Context, tx *core.Tx, sessionID string, msgs []protocol.FirstMessage) error {
	for _, m := range msgs {
		msg, fresh, err := core.MarkDelivered(ctx, tx, string(m.MsgID))
		if err != nil {
			return err
		}
		if fresh && o.Delivered != nil {
			if err := o.Delivered(ctx, tx, msg, sessionID); err != nil {
				return err
			}
		}
	}
	return nil
}

// resumedNote tells the user, quietly, that the coordinator's or lead's session was rebuilt.
func (o *Orchestrator) resumedNote(ctx context.Context, tx *core.Tx, e core.Employee) error {
	if e.Tier == "member" {
		return nil
	}
	conv, err := o.conversationOf(ctx, tx, e)
	if err != nil {
		return err
	}
	return o.recordCard(ctx, tx, e, conv, CardResumed, "会话已恢复", map[string]any{"employee": e.Name})
}

// imageRefs turns message attachments into session.send images.
// closeSession marks the session closed and tells its node.
func (o *Orchestrator) closeSession(ctx context.Context, tx *core.Tx, s core.AgentSession, reason string) error {
	if err := core.CloseSession(ctx, tx, s.ID, reason); err != nil {
		return err
	}
	if s.NodeID == nil {
		return nil
	}
	r := protocol.SessionCloseReason(wireCloseReason(ctx, tx, *s.NodeID, reason))
	gen := protocol.OpenGen(s.OpenGen)
	_, err := o.gw.Enqueue(ctx, tx, *s.NodeID, nodegw.Command{Type: protocol.TypeSessionClose,
		Body: protocol.SessionClose{SessionID: protocol.SessionID(s.ID), OpenGen: &gen, Reason: &r}, SessionID: s.ID, OpenGen: s.OpenGen})
	if s.RunID == nil {
		tx.AfterCommit(func(context.Context) { o.status.Forget(s.EmployeeID) })
	}
	return err
}

// CloseSession exposes closeSession.
func (o *Orchestrator) CloseSession(ctx context.Context, tx *core.Tx, s core.AgentSession, reason string) error {
	return o.closeSession(ctx, tx, s, reason)
}

// Interrupt stops the employee's current turn.
func (o *Orchestrator) Interrupt(ctx context.Context, tx *core.Tx, e core.Employee, reason string) error {
	s, err := core.LiveSession(ctx, tx, e.ID)
	if errors.Is(err, core.ErrNotFound) || (err == nil && s.NodeID == nil) {
		return nil // no session: nothing is running
	}
	if err != nil {
		return err
	}
	o.markInterrupted(ctx, s.ID)
	r := protocol.SessionInterruptReason(reason)
	_, err = o.gw.Enqueue(ctx, tx, *s.NodeID, nodegw.Command{Type: protocol.TypeSessionInterrupt,
		Body: protocol.SessionInterrupt{SessionID: protocol.SessionID(s.ID), Reason: &r}, SessionID: s.ID, OpenGen: s.OpenGen})
	return err
}

// SetMode changes a live session's permission mode for the thread auto-approve switch: Claude
// only (runtimes with ModeSwitchNow), as before sessions could switch Codex and Antigravity too.
func (o *Orchestrator) SetMode(ctx context.Context, tx *core.Tx, s core.AgentSession, mode string) error {
	if s.NodeID == nil || !runtimes.Of(s.Runtime).ModeSwitchNow || s.PermissionMode == mode {
		return nil
	}
	m := protocol.SessionSetModePermissionMode(mode)
	if err := setPermissionMode(ctx, tx, s.ID, mode); err != nil {
		return err
	}
	_, err := o.gw.Enqueue(ctx, tx, *s.NodeID, nodegw.Command{Type: protocol.TypeSessionSetMode,
		Body: protocol.SessionSetMode{SessionID: protocol.SessionID(s.ID), PermissionMode: &m}, SessionID: s.ID, OpenGen: s.OpenGen})
	return err
}

// grantMemoryFiles lets the coordinator and read-only sessions edit the memory files themselves
// when they get the shared folder and their node keeps the file tools inside it.
func grantMemoryFiles(ctx context.Context, tx *core.Tx, nodeID string, e core.Employee, open *protocol.SessionOpen) error {
	if open.Fs == nil {
		return nil
	}
	ok, err := core.NodeHasFeature(ctx, tx, nodeID, FeatureMemoryFiles)
	if ok {
		allowMemoryFiles(e, open.Claude)
		agentMemoryFiles(e, open.Agent)
	}
	return err
}
