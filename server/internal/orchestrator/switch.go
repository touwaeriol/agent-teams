package orchestrator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Switching the coordinator or a thread lead to another agent of its role or another model (#143).
// The switch is a pin on the employee (core.AgentPin) kept until the next switch (#151); the
// coordinator's is the project's coordinator_pick (switching it writes the project, and a project
// update switches it):
//
//   - same runtime: the running session switches its model (session.set_mode with a request_id,
//     sendControls; HandleModeSet records the answer), how "live";
//   - no session: the pin waits for the next one (pickNode only picks the pinned agent), "next_open";
//   - another runtime with a session in a turn: the pin waits for the turn's end
//     (SwitchAfterTurn), "after_turn", unless the user asked to switch now;
//   - another runtime otherwise: startSwitch closes the old session and asks its node for the
//     transcript (session.transcript, FeatureTranscript); the employee's messages wait in a hold
//     until session.transcribed (HandleTranscribed) or transcriptTimeout (SweepTranscripts), then
//     finishSwitch opens the new session with the transcript (transcript.go) — or the platform's
//     recap when the transcript could not be read — and the messages that were still on their way.
//
// The session a switch opens takes the pin (adoptPin); a lead's reset goes back to the project's
// lead_pick (auto: no pin, the role's enabled agents by load).

// FeatureTranscript is the hello feature of daemons that answer session.transcript.
const FeatureTranscript = "transcript"

// CloseModelSwitch closes the old session of a cross-runtime switch.
const CloseModelSwitch = "model_switch"

// CardModelSwitched is the chat card of a switch that took ({from, to, how}).
const CardModelSwitched = "model_switched"

// transcriptTimeout: a session.transcript not answered by then falls back to the recap (the
// daemon gives Antigravity 120 s to replay a session).
const transcriptTimeout = 150 * time.Second

// MaxTranscript caps an uploaded transcript (PUT /nodes/transcripts/{id}).
const MaxTranscript = 32 << 20

// maxFirstBytes caps the first message of a switched session: the session.open frame carrying it
// must stay under the node's frame limit (nodegw.MaxFrame, 4 MiB) with room for JSON escaping and
// the rest of session.open.
const maxFirstBytes = 2560 << 10

// transcriptTTL is how long an uploaded transcript waits for its session.transcribed in the KV.
const transcriptTTL = 10 * time.Minute

// Switch "how" values (ModelSwitch.How).
const (
	switchLive      = "live"
	switchHandoff   = "handoff"
	switchAfterTurn = "after_turn"
	switchNextOpen  = "next_open"
)

// Errors of a switch.
var (
	ErrAgentNotInRole   = msg.Err("岗位里没有这个方案：只能选组长 / 统筹岗位里配置过的方案")
	ErrSwitchBusy       = msg.Err("上一次切换正在迁移会话记录，请稍后再试")
	ErrModelRuntime     = msg.Err("这个模型不能在所选方案的运行时上跑，请换一个模型或方案")
	ErrEffortRuntime    = msg.Err("所选方案的运行时不支持这个思考强度（Codex 不支持设置，Antigravity 最高 xhigh）")
	ErrCoordinatorReset = msg.Err("统筹必须选一个方案：请直接选要切换到的方案")
)

// AgentChoice is a role agent (an agent id or a runtime, store.Role.AgentByRef; "" = the role's
// first enabled agent), a model ("" = the agent's) and an effort ("" = the role's) a lead or
// coordinator starts with.
type AgentChoice struct{ Agent, Model, Effort string }

// choiceOf is a project's agent pick as a choice.
func choiceOf(p store.AgentPick) AgentChoice {
	return AgentChoice{Agent: p.Agent, Model: p.Model, Effort: p.Effort}
}

// Set reports whether anything was chosen.
func (c AgentChoice) Set() bool { return c.Agent != "" || c.Model != "" }

// choiceAgent resolves the choice in the employee's role copy (disabled agents count).
func choiceAgent(e core.Employee, ref string) (store.RoleAgent, error) {
	if ref == "" {
		if enabled := e.Spec.EnabledAgents(); len(enabled) > 0 {
			return enabled[0], nil
		}
	}
	a, ok := e.Spec.AgentByRef(ref)
	if !ok {
		return a, ErrAgentNotInRole
	}
	return a, nil
}

// checkModel refuses a model the agent's runtime cannot run (a Claude id for Codex…).
func checkModel(a store.RoleAgent, model string) error {
	if model != "" && !runtimes.Of(a.Runtime).Runs(model) {
		return ErrModelRuntime
	}
	return nil
}

// PinNew gives a new lead or coordinator the agent, model and effort it runs on (open_thread
// lead_agent / lead_model, a new thread from forwarded messages, the project's lead_pick or
// coordinator_pick): as if the user switched it before it ever ran.
func PinNew(ctx context.Context, tx *core.Tx, e core.Employee, c AgentChoice) error {
	a, err := choiceAgent(e, c.Agent)
	if err != nil {
		return err
	}
	if err := checkModel(a, c.Model); err != nil {
		return err
	}
	return core.SetPin(ctx, tx, e.ID, &core.AgentPin{RoleAgent: a, Effort: c.Effort, Since: time.Now().UTC()}, c.Model)
}

// pinLeadPick pins a new lead to its project's lead_pick; a pick its role copy cannot take (an
// agent since removed, a model its runtime does not run) leaves it on auto.
func pinLeadPick(ctx context.Context, tx *core.Tx, e core.Employee, c AgentChoice) error {
	if err := PinNew(ctx, tx, e, c); !pickBroken(err) {
		return err
	}
	return nil
}

// pickBroken: a project's pick the employee's role copy cannot take.
func pickBroken(err error) bool {
	return errors.Is(err, ErrAgentNotInRole) || errors.Is(err, ErrModelRuntime)
}

// switchLead switches the conversation's lead or coordinator (ModelChange without WholeThread).
// The coordinator's switch is the project's coordinator_pick too; a lead's reset goes back to the
// project's lead_pick.
func (o *Orchestrator) switchLead(ctx context.Context, tx *core.Tx, e core.Employee, p store.Project, in ModelChange, out *ModelResult) error {
	if e.Spec.Solo {
		return ErrSoloSwitch
	}
	if e.Tier == "coordinator" && in.Reset {
		return ErrCoordinatorReset
	}
	if err := core.LockProject(ctx, tx, e.ProjectID); err != nil {
		return err
	}
	e, err := core.EmployeeByID(ctx, tx, e.ID)
	if err != nil {
		return err
	}
	if e.PinAgent != nil && e.PinAgent.Transcript != nil {
		return ErrSwitchBusy
	}
	if in.Reset {
		if _, err := choiceAgent(e, p.LeadPick.Agent); p.LeadPick.Agent == "" || err != nil {
			return o.unpinLead(ctx, tx, e, p, out) // auto, or a pick the role copy no longer has
		}
		in = ModelChange{Agent: p.LeadPick.Agent, Model: p.LeadPick.Model, Effort: &p.LeadPick.Effort, Now: in.Now}
	}
	target, model, err := switchTarget(e, in)
	if err != nil {
		return err
	}
	s, live, err := liveOnNode(ctx, tx, e.ID)
	if err != nil {
		return err
	}
	from := core.ModelRef{Runtime: e.Runtime, Model: core.Model(e, p)}
	if live {
		from = core.ModelRef{Runtime: s.Runtime, Model: firstNonEmpty(s.Controls.Model, from.Model)}
	}
	sw := &ModelSwitch{FromRuntime: runtimes.Of(from.Runtime).ID, ToRuntime: runtimes.Of(target.Runtime).ID}
	sw.How = switchHow(s, live && sw.FromRuntime == sw.ToRuntime, live, in.Now)
	out.Switch = sw
	eff, err := switchEffort(e, p, in, target.Runtime)
	if err != nil {
		return err
	}
	pin := &core.AgentPin{RoleAgent: target, Effort: eff, Since: time.Now().UTC(), From: &from, How: sw.How}
	if sw.How == switchLive {
		pin.Session = s.ID
	}
	if err := core.SetPin(ctx, tx, e.ID, pin, model); err != nil {
		return err
	}
	if err := setCoordinatorPick(ctx, tx, e, store.AgentPick{Agent: target.ID, Model: model, Effort: pin.Effort}, p.UserID); err != nil {
		return err
	}
	e.PinAgent, e.Model = pin, model
	if err := o.runSwitch(ctx, tx, e, p, s, target, sw.How, out); err != nil {
		return err
	}
	return o.emitConversationModel(ctx, tx, e)
}

// SetCoordinatorPick switches the project's coordinator to its new coordinator_pick (checked) as
// its model menu does, saving the pick with the switch; a project without a coordinator yet only
// saves it (its coordinator starts on it).
func (o *Orchestrator) SetCoordinatorPick(ctx context.Context, projectID string, pick store.AgentPick) error {
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		p, err := o.project(ctx, tx, projectID)
		if err != nil {
			return err
		}
		e, err := core.Coordinator(ctx, tx, projectID)
		if errors.Is(err, core.ErrNotFound) {
			return setCoordinatorPick(ctx, tx, core.Employee{Tier: "coordinator", ProjectID: projectID}, pick, p.UserID)
		}
		if err != nil {
			return err
		}
		in := ModelChange{Agent: pick.Agent, Model: pick.Model, Effort: &pick.Effort}
		return o.switchLead(ctx, tx, e, p, in, &ModelResult{})
	})
}

// switchHow is how a switch takes: in the running session of the same runtime (same), at the
// next session (no live one), or by a handoff now or after the running turn.
func switchHow(s core.AgentSession, same, live, now bool) string {
	switch {
	case same:
		return switchLive
	case !live:
		return switchNextOpen
	case s.InTurn && !now:
		return switchAfterTurn
	}
	return switchHandoff
}

// unpinLead puts a lead back on auto (its role's enabled agents by load): no pin; a running
// session keeps its agent and takes the agent's model.
func (o *Orchestrator) unpinLead(ctx context.Context, tx *core.Tx, e core.Employee, p store.Project, out *ModelResult) error {
	rt := runtimes.Of(e.Runtime).ID // a switch still waiting is dropped: the runtime it runs stays
	if err := core.SetPin(ctx, tx, e.ID, nil, ""); err != nil {
		return err
	}
	e.PinAgent, e.Model = nil, ""
	s, live, err := liveOnNode(ctx, tx, e.ID)
	if err != nil {
		return err
	}
	out.Switch = &ModelSwitch{FromRuntime: rt, ToRuntime: rt, How: switchNextOpen}
	if live {
		out.Switch.How = switchLive
		a, err := o.applySwitch(ctx, tx, e, p, s)
		out.Applied = append(out.Applied, a)
		if err != nil {
			return err
		}
	}
	return o.emitConversationModel(ctx, tx, e)
}

// switchEffort is the effort a switch runs with: the one it names, else the one the employee
// was given (its pin's, else the project's pick; ” = the role's).
// An effort the target runtime takes no role effort at is refused when named (ErrEffortRuntime),
// dropped when carried over.
func switchEffort(e core.Employee, p store.Project, in ModelChange, rt string) (string, error) {
	if in.Effort != nil {
		if !runtimes.Of(rt).TakesEffort(*in.Effort) {
			return "", ErrEffortRuntime
		}
		return *in.Effort, nil
	}
	kept := p.LeadPick.Effort
	switch {
	case e.PinAgent != nil:
		kept = e.PinAgent.Effort
	case e.Tier == "coordinator":
		kept = p.CoordinatorPick.Effort
	}
	if !runtimes.Of(rt).TakesEffort(kept) {
		return "", nil
	}
	return kept, nil
}

// setCoordinatorPick keeps the project's coordinator_pick the coordinator's switch and tells the
// owner's pages (user event project, op update).
func setCoordinatorPick(ctx context.Context, tx *core.Tx, e core.Employee, pick store.AgentPick, userID string) error {
	if e.Tier != "coordinator" {
		return nil
	}
	err := tx.Gorm(ctx).Table("at_projects").Where("id = ?", e.ProjectID).
		Updates(map[string]any{"coordinator_pick": pick, "updated_at": time.Now().UTC()}).Error
	if err != nil {
		return err
	}
	_, err = tx.EmitUser(ctx, userID, "project", map[string]any{"project_id": e.ProjectID, "op": "update"})
	return err
}

// runSwitch carries out a saved switch: the live set_mode, or the handoff to the new runtime.
func (o *Orchestrator) runSwitch(ctx context.Context, tx *core.Tx, e core.Employee, p store.Project, s core.AgentSession,
	target store.RoleAgent, how string, out *ModelResult) error {
	switch how {
	case switchLive:
		if err := tx.Gorm(ctx).Table("at_employees").Where("id = ?", e.ID).Update("agent_id", target.ID).Error; err != nil {
			return err
		}
		e.AgentID = target.ID
		a, err := o.applySwitch(ctx, tx, e, p, s)
		out.Applied = append(out.Applied, a)
		return err
	case switchHandoff:
		return o.startSwitch(ctx, tx, e, s)
	}
	return nil
}

// switchTarget is the agent and model a change switches to: the agent it names, else the agent
// the employee runs on (or is switching to).
func switchTarget(e core.Employee, in ModelChange) (store.RoleAgent, string, error) {
	a := currentAgent(running(e, false)) // a switch waiting for no session counts as taken
	if in.Agent != "" {
		var err error
		if a, err = choiceAgent(e, in.Agent); err != nil {
			return a, "", err
		}
	}
	return a, in.Model, checkModel(a, in.Model)
}

// currentAgent is the agent the employee's session runs on (the old one while a switch waits).
func currentAgent(e core.Employee) store.RoleAgent {
	if !e.SwitchPending() {
		if a, ok := e.Agent(); ok {
			return a
		}
	}
	if a, ok := e.Spec.Agent(e.AgentID, e.Runtime); ok {
		return a
	}
	return store.RoleAgent{ID: e.AgentID, Runtime: e.Runtime, NodeIDs: []string{}}
}

// liveOnNode is the employee's live session when it has a node.
func liveOnNode(ctx context.Context, tx *core.Tx, employeeID string) (core.AgentSession, bool, error) {
	s, err := core.LiveSession(ctx, tx, employeeID)
	if errors.Is(err, core.ErrNotFound) {
		return s, false, nil
	}
	return s, err == nil && s.NodeID != nil, err
}

// applySwitch sends a same-runtime switch's model to the running session (with a request_id when
// the daemon answers; the card follows its answer, HandleModeSet), or records it as taken.
func (o *Orchestrator) applySwitch(ctx context.Context, tx *core.Tx, e core.Employee, p store.Project, s core.AgentSession) (ModelApplied, error) {
	m := core.Model(e, p)
	out := ModelApplied{Employee: e.Name, Model: m}
	answers, err := core.NodeHasFeature(ctx, tx, *s.NodeID, FeatureSessionControls)
	if err != nil || m == "" {
		return out, err
	}
	ch := ControlsPending{Model: m}
	if runtimes.Of(e.Runtime).RoleEffort { // Codex takes no role effort (agentEffort)
		ch.Effort = effort(e, p)
	}
	if err := o.sendControls(ctx, tx, e, ch); err != nil {
		return out, err
	}
	out.Live = true
	if answers {
		return out, nil
	}
	return out, o.switchTook(ctx, tx, e)
}

// switchTook records a pin's switch as taken: the model_switched card (once: From is cleared).
func (o *Orchestrator) switchTook(ctx context.Context, tx *core.Tx, e core.Employee) error {
	pin := e.PinAgent
	if pin == nil || pin.From == nil {
		return nil
	}
	from, how := *pin.From, pin.How
	pin.From, pin.How = nil, ""
	if err := core.SavePin(ctx, tx, e.ID, pin); err != nil {
		return err
	}
	p, err := o.project(ctx, tx, e.ProjectID)
	if err != nil {
		return err
	}
	to := core.ModelRef{Runtime: runtimes.Of(e.Runtime).ID, Model: core.Model(e, p)}
	conv, err := o.conversationOf(ctx, tx, e)
	if err != nil {
		return err
	}
	return o.recordCard(ctx, tx, e, conv, CardModelSwitched, "已切换到 "+modelLabel(to.Model)+"（"+runtimes.Of(to.Runtime).Title+"）",
		map[string]any{"model_switch": map[string]any{"from": from, "to": to, "how": how}})
}

// startSwitch moves a cross-runtime switch on from its old session: closed, and its transcript
// asked for when its node can read it (the messages wait in a hold), else the new session opens
// at once with the platform's recap.
func (o *Orchestrator) startSwitch(ctx context.Context, tx *core.Tx, e core.Employee, s core.AgentSession) error {
	if err := o.closeSession(ctx, tx, s, CloseModelSwitch); err != nil {
		return err
	}
	queued, err := o.inFlight(ctx, tx, s, nil)
	if err != nil {
		return err
	}
	first, err := o.fold(ctx, tx, s.ID, "", queued)
	if err != nil {
		return err
	}
	ok, err := o.canTranscribe(ctx, tx, s)
	if err != nil || !ok {
		if err != nil {
			return err
		}
		_, err := o.finishSwitch(ctx, tx, e, first, nil)
		return err
	}
	return o.askTranscript(ctx, tx, e, s, first)
}

// transcribeOnOpen reads the old session's transcript before the first session of a switch to
// another runtime that was saved while no session ran (next_open) opens, as a live handoff does:
// the message waits in a hold until session.transcribed or the timeout (endTranscript opens the
// session). False when the old session cannot be read (moveResume recaps it instead).
func (o *Orchestrator) transcribeOnOpen(ctx context.Context, tx *core.Tx, e core.Employee, rt string, first *protocol.FirstMessage) (bool, error) {
	if !switchingRuntime(e, rt) {
		return false, nil
	}
	last, err := core.LatestSession(ctx, tx, e.ID)
	if errors.Is(err, core.ErrNotFound) || (err == nil && last.State != "closed") {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if ok, err := o.canTranscribe(ctx, tx, last); err != nil || !ok {
		return false, err
	}
	return true, o.askTranscript(ctx, tx, e, last, first)
}

// switchingRuntime: the session about to open on rt is the first of a user's switch to another
// runtime whose first message does not carry the old session yet.
func switchingRuntime(e core.Employee, rt string) bool {
	pin := e.PinAgent
	return pin != nil && pin.From != nil && !pin.Carried && pin.Transcript == nil && runtimes.Of(rt).ID != runtimes.Of(e.Runtime).ID
}

// switchesWithHistory: switchingRuntime, and the employee had a session before (whose context
// the new one should get).
func (o *Orchestrator) switchesWithHistory(ctx context.Context, tx *core.Tx, e core.Employee, rt string) (bool, error) {
	if e.IsRun() || !switchingRuntime(e, rt) {
		return false, nil
	}
	_, err := core.LatestSession(ctx, tx, e.ID)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// askTranscript asks the old session's node for its transcript; the employee's messages (first,
// then whatever comes meanwhile) wait in a hold.
func (o *Orchestrator) askTranscript(ctx context.Context, tx *core.Tx, e core.Employee, s core.AgentSession, first *protocol.FirstMessage) error {
	tr := &core.PinTranscript{ID: core.NewID("tr"), NodeID: *s.NodeID, SessionID: s.ID, At: time.Now().UTC()}
	e.PinAgent.Transcript = tr
	if err := core.SavePin(ctx, tx, e.ID, e.PinAgent); err != nil {
		return err
	}
	if err := o.hold(ctx, tx, e, first, nil, "正在迁移会话记录（切换模型）"); err != nil {
		return err
	}
	body := protocol.SessionTranscript{TranscriptID: protocol.TranscriptID(tr.ID), SessionID: protocol.SessionID(s.ID),
		Runtime: protocol.SessionTranscriptRuntime(runtimes.Of(s.Runtime).ID), Resume: *resumeRef(s), Cwd: protocol.RelPath(s.Cwd)}
	_, err := o.gw.Enqueue(ctx, tx, tr.NodeID, nodegw.Command{Type: protocol.TypeSessionTranscript, Body: body,
		Meta: map[string]any{"purpose": "model_switch", "employee_id": e.ID}})
	return err
}

// canTranscribe: the old session has a conversation id and its node is online with FeatureTranscript.
func (o *Orchestrator) canTranscribe(ctx context.Context, tx *core.Tx, s core.AgentSession) (bool, error) {
	if s.NodeID == nil || resumeRef(s) == nil || !o.gw.Online(*s.NodeID) {
		return false, nil
	}
	return core.NodeHasFeature(ctx, tx, *s.NodeID, FeatureTranscript)
}

// SwitchAfterTurn runs a cross-runtime switch that waited for the end of the turn that just ended
// in session s.
func (o *Orchestrator) SwitchAfterTurn(ctx context.Context, tx *core.Tx, employeeID, sessionID string) error {
	e, err := core.EmployeeByID(ctx, tx, employeeID)
	if err != nil || !e.SwitchPending() || e.PinAgent.Transcript != nil {
		return ignoreMissing(err)
	}
	if err := core.LockProject(ctx, tx, e.ProjectID); err != nil {
		return err
	}
	if e, err = core.EmployeeByID(ctx, tx, employeeID); err != nil || !e.SwitchPending() || e.PinAgent.Transcript != nil {
		return ignoreMissing(err) // changed while waiting for the lock (another switch, a reset)
	}
	s, live, err := liveOnNode(ctx, tx, e.ID)
	if err != nil || !live || s.ID != sessionID {
		return err
	}
	if err := o.startSwitch(ctx, tx, e, s); err != nil {
		return err
	}
	return o.emitConversationModel(ctx, tx, e)
}

// PutTranscript keeps a transcript the old node uploaded (PUT /nodes/transcripts/{id}) until its
// session.transcribed: only for a switch waiting for it from that node. ErrNotFound otherwise.
func (o *Orchestrator) PutTranscript(ctx context.Context, nodeID, id string, data []byte, digest string) error {
	if _, err := core.TranscriptHolder(ctx, o.core.Pool, id, nodeID); err != nil {
		return err
	}
	return o.KV.Set(ctx, transcriptKey(id), digest+"\n"+string(data), transcriptTTL)
}

func transcriptKey(id string) string { return "transcript:" + id }

// takeTranscript reads and drops the uploaded transcript of a session.transcribed that reports
// success; false when it is missing or not the one reported.
func (o *Orchestrator) takeTranscript(ctx context.Context, m *protocol.SessionTranscribed) ([]protocol.TranscriptEntry, bool) {
	key := transcriptKey(string(m.TranscriptID))
	raw, found, err := o.KV.Get(ctx, key)
	o.logErr("drop transcript", o.KV.Del(ctx, key))
	if err != nil || !found || !m.Ok {
		return nil, false
	}
	digest, data, _ := strings.Cut(raw, "\n")
	sum := sha256.Sum256([]byte(data))
	if digest != hex.EncodeToString(sum[:]) || (m.SHA256 != nil && *m.SHA256 != digest) {
		return nil, false
	}
	return parseTranscript([]byte(data)), true
}

// HandleTranscribed takes the old node's answer to session.transcript: the switch's new session
// opens with the transcript, or with the recap when it failed or never arrived.
func (o *Orchestrator) HandleTranscribed(ctx context.Context, node store.Node, m *protocol.SessionTranscribed) error {
	entries, ok := o.takeTranscript(ctx, m)
	if !ok {
		o.log.Warn("session transcript not usable, switching with the recap", "transcript_id", m.TranscriptID, "error", deref(m.Error))
	}
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		e, err := core.TranscriptHolder(ctx, tx, string(m.TranscriptID), node.ID)
		if err != nil || e.PinAgent.Transcript.SessionID != string(m.SessionID) {
			return ignoreMissing(err)
		}
		return o.endTranscript(ctx, tx, e.ID, string(m.TranscriptID), entries)
	})
}

// SweepTranscripts gives up the transcripts not answered within transcriptTimeout (the switch goes
// on with the recap).
func (o *Orchestrator) SweepTranscripts(ctx context.Context, now time.Time) error {
	ids, err := core.StaleTranscripts(ctx, o.core.Pool, now.Add(-transcriptTimeout))
	if err != nil {
		return err
	}
	for _, id := range ids {
		err := o.core.InTx(ctx, func(tx *core.Tx) error {
			e, err := core.EmployeeByID(ctx, tx, id)
			if err != nil || e.PinAgent == nil || e.PinAgent.Transcript == nil {
				return ignoreMissing(err)
			}
			o.logErr("drop transcript", o.KV.Del(ctx, transcriptKey(e.PinAgent.Transcript.ID)))
			return o.endTranscript(ctx, tx, e.ID, e.PinAgent.Transcript.ID, nil)
		})
		if err != nil && ctx.Err() == nil {
			o.log.Warn("give up switch transcript", "employee_id", id, "err", err) // the others still go on
		}
	}
	return nil
}

// endTranscript ends the wait for transcript id: the hold's messages follow the new session's
// head (finishSwitch); when the employee's thread ended meanwhile they stay in its conversation.
func (o *Orchestrator) endTranscript(ctx context.Context, tx *core.Tx, employeeID, id string, entries []protocol.TranscriptEntry) error {
	e, err := core.EmployeeByID(ctx, tx, employeeID)
	if err != nil {
		return ignoreMissing(err)
	}
	if err := core.LockProject(ctx, tx, e.ProjectID); err != nil {
		return err
	}
	if e, err = core.EmployeeByID(ctx, tx, employeeID); err != nil || e.PinAgent == nil || e.PinAgent.Transcript == nil || e.PinAgent.Transcript.ID != id {
		return ignoreMissing(err)
	}
	e.PinAgent.Transcript = nil
	if err := core.SavePin(ctx, tx, e.ID, e.PinAgent); err != nil {
		return err
	}
	var first *protocol.FirstMessage
	var more []string
	h, err := core.LockHold(ctx, tx, e.ID)
	switch {
	case err == nil:
		first, more = &h.First, h.More
		if err := core.DropHold(ctx, tx, e.ID); err != nil {
			return err
		}
	case !errors.Is(err, core.ErrNotFound):
		return err
	}
	if awake, err := o.awake(ctx, tx, e); err != nil || !awake {
		return err
	}
	sess, err := o.finishSwitch(ctx, tx, e, first, entries)
	if err != nil {
		return err
	}
	if sess.ID == "" {
		err = keepMore(ctx, tx, e.ID, more) // held again (no node yet): the messages wait in the new hold
	} else {
		err = markHeldDelivered(ctx, tx, more)
	}
	if err != nil {
		return err
	}
	return o.emitConversationModel(ctx, tx, e)
}

// keepMore puts the msg ids merged into a hold back into the hold made again after it.
func keepMore(ctx context.Context, tx *core.Tx, employeeID string, more []string) error {
	if len(more) == 0 {
		return nil
	}
	h, err := core.LockHold(ctx, tx, employeeID)
	if err != nil {
		return ignoreMissing(err)
	}
	h.More = append(more, h.More...)
	return core.SaveHold(ctx, tx, h)
}

// finishSwitch opens the switch's new session on the pinned agent: the transcript (or the recap
// when there is none) with the messages that were still on their way (pending). The session is
// the zero value when it was held (no node can take it yet).
func (o *Orchestrator) finishSwitch(ctx context.Context, tx *core.Tx, e core.Employee, pending *protocol.FirstMessage,
	entries []protocol.TranscriptEntry) (core.AgentSession, error) {
	held := ""
	if pending != nil {
		held = strings.TrimPrefix(pending.Text, "\n\n---\n")
	}
	text, err := o.switchHead(ctx, tx, e, entries, held)
	if err != nil {
		return core.AgentSession{}, err
	}
	first := &protocol.FirstMessage{MsgID: protocol.MsgID(core.NewID("m")), Text: text}
	if pending != nil {
		first = pending
		first.Text = text
	}
	if err := setSubjectNode(ctx, tx, e, nil); err != nil {
		return core.AgentSession{}, err
	}
	e.NodeID = nil
	if e.PinAgent != nil {
		e.PinAgent.Carried = true // the first message carries the old session: no second transcript on open
		if err := core.SavePin(ctx, tx, e.ID, e.PinAgent); err != nil {
			return core.AgentSession{}, err
		}
	}
	return o.openSession(ctx, tx, e, first, nil)
}

// switchHead is a switched session's first message within the new runtime's bytes
// (firstMessageBytes) and model's budget: the old session's transcript with the held messages
// right after its intro, else the platform's recap in the switch's words followed by them. The
// held messages are never cut.
func (o *Orchestrator) switchHead(ctx context.Context, tx *core.Tx, e core.Employee, entries []protocol.TranscriptEntry, held string) (string, error) {
	p, err := o.project(ctx, tx, e.ProjectID)
	if err != nil {
		return "", err
	}
	pin := e.PinAgent
	next := onAgent(e, pin.Pinned(e.Spec))
	to := core.ModelRef{Runtime: runtimes.Of(next.Runtime).ID, Model: core.Model(next, p)}
	from := to
	if pin.From != nil {
		from = *pin.From
	}
	room := firstMessageBytes(to.Runtime)
	if len(entries) == 0 {
		recap, err := o.recap(ctx, tx, e, switchRecapIntro(e, from, to))
		if err != nil {
			return "", err
		}
		if held != "" {
			held = "\n\n---\n" + held
		}
		return fitBytes(recap, room-len(held)) + held, nil
	}
	window, err := core.ModelContextWindow(ctx, tx, p.UserID, to.Runtime, to.Model)
	if err != nil {
		return "", err
	}
	return transcriptText(transcriptIntro(from, to)+heldText(held), entries, transcriptLimit{tokens: transcriptBudget(to.Runtime, window), bytes: room},
		func() (string, error) { return o.recap(ctx, tx, e, "") })
}

// adoptPin gives the pin to the session just opened for the employee; a switch that waited for
// it took now (its card).
func (o *Orchestrator) adoptPin(ctx context.Context, tx *core.Tx, e core.Employee, sessionID string) error {
	if e.IsRun() || e.PinAgent == nil {
		return nil
	}
	e.PinAgent.Session, e.PinAgent.Carried = sessionID, false
	if err := core.SavePin(ctx, tx, e.ID, e.PinAgent); err != nil {
		return err
	}
	if e.PinAgent.From == nil {
		return nil
	}
	if err := o.switchTook(ctx, tx, e); err != nil {
		return err
	}
	return o.emitConversationModel(ctx, tx, e)
}

// emitConversationModel tells the conversation's page that the model state of its lead or
// coordinator changed (api.md §1.1 conversation_model).
func (o *Orchestrator) emitConversationModel(ctx context.Context, tx *core.Tx, e core.Employee) error {
	if !core.LeadTier(e.Tier) || e.Spec.Solo {
		return nil
	}
	conv, err := o.conversationOf(ctx, tx, e)
	if err != nil {
		return err
	}
	_, err = tx.Emit(ctx, e.ProjectID, e.WorkThreadID(), core.EvConversationModel, "", map[string]any{"conversation_id": conv})
	return err
}
