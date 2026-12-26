package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Session controls (#53): the user of a session (多仓库会话, Spec.Solo) switches its employee's
// permission mode, model and thinking effort while it runs. The pick is kept on the employee
// (at_employees.session_mode / model / session_effort), so a reopened session keeps it and the
// role is left alone. Claude applies a switch at once, Codex and Antigravity from the next turn;
// the node answers with session.mode_set and the web shows what the server wrote back.

// FeatureSessionControls is the hello feature of daemons that answer set_mode with session.mode_set.
const FeatureSessionControls = "session_controls"

// controlsPendingFor is how long a switch waits for session.mode_set before the view stops
// showing it as on its way (a daemon that restarted in between never answers).
const controlsPendingFor = 2 * time.Minute

// errNoAnswer is the session's controls error once a switch got no session.mode_set in time.
var errNoAnswer = msg.K("节点没有回应，切换未生效")

// modeLabels are the menu labels of the set_mode values.
var modeLabels = map[string]string{
	"auto":              msg.K("自动"),
	"default":           msg.K("手动"),
	"acceptEdits":       msg.K("接受编辑"),
	"plan":              msg.K("计划"),
	"bypassPermissions": msg.K("跳过权限确认"),
}

// modeHints say what each mode does, by runtime where it differs.
var modeHints = map[string]string{
	"auto":              msg.K("模型自动判断哪些操作可以直接做，有风险的才拦下"),
	"default":           msg.K("需要权限的操作逐条请你确认，不会超时"),
	"acceptEdits":       msg.K("文件编辑直接通过，其他需要权限的操作请你确认"),
	"plan":              msg.K("只读代码、给出计划，不改文件"),
	"bypassPermissions": msg.K("所有操作直接执行，不再确认"),
	"codex:auto":        msg.K("Codex 的审核子代理判断哪些请求可以放行"),
}

// ModeOption is one entry of the permission menu.
type ModeOption struct {
	ID      string `json:"id" enum:"auto,default,acceptEdits,plan,bypassPermissions" doc:"session.set_mode value"`
	Label   string `json:"label"`
	Hint    string `json:"hint"`
	Applies string `json:"applies" enum:"now,next_turn" doc:"now: Claude switches at once; next_turn: Codex/Antigravity from the next turn"`
}

// ModelChoice is a model the session can switch to.
type ModelChoice struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	Description   string   `json:"description,omitempty"`
	Efforts       []string `json:"efforts" doc:"Thinking effort levels of the model; [] = none to pick (Antigravity: its thought_level values)"`
	DefaultEffort string   `json:"default_effort,omitempty"`
	SupportsAuto  bool     `json:"supports_auto" doc:"Claude: the model supports the auto permission mode"`
	Default       bool     `json:"default,omitempty" doc:"The runtime's default model"`
}

// ControlsPending is a switch sent to the node and not answered yet.
type ControlsPending struct {
	PermissionMode string    `json:"permission_mode,omitempty"`
	Model          string    `json:"model,omitempty"`
	Effort         string    `json:"effort,omitempty"`
	Since          time.Time `json:"since"`
	// clearEffort: the new model does not take the effort picked before (checkChange).
	clearEffort bool
}

// SessionControls is GET /api/projects/{pid}/session-controls: what the session's employee runs in and
// what it may switch to.
type SessionControls struct {
	ThreadID       string           `json:"thread_id"`
	Runtime        string           `json:"runtime"`
	Live           bool             `json:"live" doc:"A session is open on a node: a switch goes to it now; false: the next session opens with it"`
	PermissionMode string           `json:"permission_mode" doc:"The mode in force (set_mode value), as the node wrote it back; without a live session the one the next session opens in"`
	Model          string           `json:"model"`
	Effort         string           `json:"effort" doc:"'' = the model's default"`
	Pending        *ControlsPending `json:"pending" doc:"A switch on its way to the node (null: none); a session_controls event follows its answer"`
	Error          string           `json:"error,omitempty" doc:"Why the last switch failed (the fields show what still runs)"`
	Modes          []ModeOption     `json:"modes" doc:"Permission menu in order: auto only when the model supports it, bypassPermissions only when the role allows skipping permission prompts"`
	Models         []ModelChoice    `json:"models" doc:"Models reported by the session's runtime ([] until a session opened on a daemon with session_controls)"`
	Efforts        []string         `json:"efforts" doc:"Effort levels of the current model ([] = none to pick)"`
	NodeOutdated   bool             `json:"node_outdated" doc:"The session's node runs a daemon without session_controls: only the model and Claude's default / acceptEdits / bypassPermissions can be switched, no effort (upgrade the node for the rest)"`
}

// legacyModes are the set_mode values a daemon without session_controls takes (Claude only:
// the old enum, without plan; its Codex and Antigravity drivers did not switch reliably).
var legacyModes = []string{"default", "acceptEdits", "bypassPermissions"}

// Errors of SetSessionControls.
var (
	ErrNotSession   = msg.Err("只有普通会话可以切换权限模式、模型和思考强度")
	ErrBadControl   = errors.New("invalid session control")
	ErrControlsBusy = msg.Err("上一次切换还没有回音，请稍后再试")
)

// ControlError is a refused value: the field and why.
type ControlError struct {
	Field string
	Text  msg.Text
}

func (e *ControlError) Error() string { return e.Text.String() }

// Msg is the translatable message (web i18n).
func (e *ControlError) Msg() msg.Text { return e.Text }
func (e *ControlError) Unwrap() error { return ErrBadControl }

// soloMode is the permission mode (a set_mode value) a session's employee opens in: the user's
// pick kept on the employee, else Claude's auto (the node falls back to default when the model
// cannot run it) and, for Codex and Antigravity, the role's (bypass or ask).
func soloMode(e core.Employee) string {
	rt := runtimes.Of(e.Runtime)
	if m := e.SessionMode; m != "" && slices.Contains(rt.Modes, m) && (m != "bypassPermissions" || Bypass(e)) {
		return m
	}
	switch {
	case rt.ID == runtimes.Claude:
		return "auto"
	case Bypass(e):
		return "bypassPermissions"
	}
	return "default"
}

// SkipsApprovals reports whether a session's approval requests are allowed without a card: a
// bypass member's (Bypass), and a session employee's only while its session runs in
// bypassPermissions (its user may have switched to a mode that asks, #53).
func SkipsApprovals(e core.Employee, s core.AgentSession) bool {
	if e.Spec.Solo {
		return Bypass(e) && s.PermissionMode == "bypassPermissions"
	}
	return Bypass(e)
}

// soloClaude sets a session employee's Claude mode: auto opens as default with prefer_auto (the
// daemon switches once the model says it supports auto); bypassPermissions may be picked later
// whenever the role allows it.
func soloClaude(c *protocol.ClaudeSessionOptions, e core.Employee) {
	mode := soloMode(e)
	c.PermissionMode = protocol.PermissionMode(mode)
	if mode == "auto" {
		t := true
		c.PermissionMode, c.PreferAuto = "default", &t
	}
	if Bypass(e) {
		t := true
		c.AllowDangerouslySkipPermissions = &t
	} else {
		c.AllowDangerouslySkipPermissions = nil
	}
}

// soloCodex sets a session employee's Codex sandbox, approval policy, reviewer and effort.
func soloCodex(c *protocol.CodexSessionOptions, e core.Employee, writable json.RawMessage) {
	switch soloMode(e) {
	case "bypassPermissions":
		// The writable roots stay: a switch to 手动/自动 later builds its sandbox policy from them.
		c.Sandbox, c.ApprovalPolicy, c.Config = "danger-full-access", "never", &writable
	case "auto":
		c.Sandbox, c.ApprovalPolicy = "workspace-write", "on-request"
		r := protocol.CodexSessionOptionsApprovalsReviewerAutoReview
		c.ApprovalsReviewer = &r
		c.Config = &writable
	default:
		c.Sandbox, c.ApprovalPolicy, c.Config = "workspace-write", "untrusted", &writable
	}
	if e.SessionEffort != "" {
		eff := e.SessionEffort
		c.Effort = &eff
	}
}

// soloAntigravity: bypassPermissions answers permission requests on the node, default asks.
func soloAntigravity(a *protocol.AntigravitySessionOptions, e core.Employee) {
	a.Approval = protocol.AntigravitySessionOptionsApprovalAsk
	if soloMode(e) == "bypassPermissions" {
		a.Approval = protocol.AntigravitySessionOptionsApprovalAuto
	}
}

// openMode is the set_mode value a session.open runs in (recorded as the session's permission_mode).
func openMode(open protocol.SessionOpen) string {
	switch {
	case open.Claude != nil:
		return string(open.Claude.PermissionMode)
	case open.Codex != nil:
		if open.Codex.Sandbox == "danger-full-access" {
			return "bypassPermissions"
		}
		if open.Codex.ApprovalsReviewer != nil && *open.Codex.ApprovalsReviewer == protocol.CodexSessionOptionsApprovalsReviewerAutoReview {
			return "auto"
		}
		return "default"
	case open.Antigravity != nil:
		if open.Antigravity.Approval == protocol.AntigravitySessionOptionsApprovalAuto {
			return "bypassPermissions"
		}
		return "default"
	}
	return ""
}

// openControls is the model and effort a session.open runs with.
func openControls(open protocol.SessionOpen) core.SessionControls {
	var c core.SessionControls
	switch {
	case open.Claude != nil:
		c.Model, c.Effort = open.Claude.Model, deref(open.Claude.Effort)
	case open.Codex != nil:
		c.Model, c.Effort = open.Codex.Model, deref(open.Codex.Effort)
	case open.Antigravity != nil:
		c.Model = open.Antigravity.Model
		if open.Agent != nil {
			c.Effort = deref(open.Agent.Effort) // the legacy block has none; a daemon with agent_spec applies it
		}
	}
	return c
}

// recordOpenControls keeps the mode, model, effort and platform tools a session opens with.
func recordOpenControls(ctx context.Context, tx *core.Tx, sessionID string, open protocol.SessionOpen) error {
	c := openControls(open)
	for _, t := range open.PlatformTools {
		c.Tools = append(c.Tools, t.Name)
	}
	return tx.Gorm(ctx).Table("at_agent_sessions").Where("id = ?", sessionID).
		Updates(map[string]any{"permission_mode": openMode(open), "controls": jsonOf(c)}).Error
}

// recordInitControls takes what session.opened says the session runs: Claude's mode (prefer_auto
// opens in default and may have switched to auto), the model the runtime resolved and the effort.
func recordInitControls(ctx context.Context, tx *core.Tx, s core.AgentSession, init *protocol.SessionInit) error {
	if init == nil {
		return nil
	}
	set := map[string]any{}
	c := s.Controls
	if m := deref(init.Model); m != "" {
		c.Model = m
	}
	if eff := deref(init.Effort); eff != "" {
		c.Effort = eff
	}
	set["controls"] = jsonOf(c)
	if pm := deref(init.PermissionMode); runtimes.Of(s.Runtime).ID == runtimes.Claude && pm != "" {
		set["permission_mode"] = pm
	}
	return tx.Gorm(ctx).Table("at_agent_sessions").Where("id = ?", s.ID).Updates(set).Error
}

// ControlsChange is PUT /api/projects/{pid}/session-controls: nil fields stay.
type ControlsChange struct {
	ProjectID      string
	PermissionMode *string
	Model          *string
	Effort         *string
}

// SessionControlsOf is the controls of a session (the project of kind session).
func (o *Orchestrator) SessionControlsOf(ctx context.Context, projectID string) (SessionControls, error) {
	var out SessionControls
	err := o.core.InTx(ctx, func(tx *core.Tx) error {
		lead, t, err := soloLead(ctx, tx, projectID)
		if err != nil {
			return err
		}
		if lead, err = expireSwitch(ctx, tx, lead); err != nil {
			return err
		}
		p, err := o.project(ctx, tx, projectID)
		if err != nil {
			return err
		}
		out, err = controlsView(ctx, tx, t, lead, p)
		return err
	})
	return out, err
}

// expireSwitch ends a switch that got no session.mode_set within controlsPendingFor (a daemon that
// restarted in between never answers): the employee's picks that switch changed go back to what
// the session still runs, and the session records errNoAnswer so the view says so instead of
// showing picks that never took effect. Locks the session before the employee, as HandleModeSet.
func expireSwitch(ctx context.Context, tx *core.Tx, e core.Employee) (core.Employee, error) {
	latest, err := core.LatestSession(ctx, tx, e.ID)
	if errors.Is(err, core.ErrNotFound) {
		return e, nil
	}
	if err != nil {
		return e, err
	}
	if pd := latest.Controls.Pending; pd == nil || time.Since(pd.At) < controlsPendingFor {
		return e, nil
	}
	s, err := core.LockSession(ctx, tx, latest.ID)
	if err != nil {
		return e, err
	}
	sent := s.Controls.Pending
	if sent == nil || time.Since(sent.At) < controlsPendingFor {
		return e, nil // answered meanwhile
	}
	set := map[string]any{}
	if sent.PermissionMode != "" && s.PermissionMode != "" {
		set["session_mode"] = s.PermissionMode
	}
	if sent.Model != "" && s.Controls.Model != "" {
		set["model"] = s.Controls.Model
	}
	c := s.Controls
	if sent.ClearEffort {
		c.Effort = sent.PrevEffort // the model switch dropped it at once; the old model still runs with it
	}
	if sent.Effort != "" || sent.ClearEffort {
		set["session_effort"] = sent.PrevChoiceEffort // explicit only if it was: a default stays the default
	}
	c.Pending, c.Error = nil, errNoAnswer
	if err := tx.Gorm(ctx).Table("at_agent_sessions").Where("id = ?", s.ID).Update("controls", jsonOf(c)).Error; err != nil {
		return e, err
	}
	if len(set) > 0 {
		if err := tx.Gorm(ctx).Table("at_employees").Where("id = ?", e.ID).Updates(set).Error; err != nil {
			return e, err
		}
	}
	return core.EmployeeByID(ctx, tx, e.ID)
}

// SetSessionControls switches a session's permission mode, model and/or effort: the pick is kept
// on the employee and, when a session runs on a node, sent to it (session.set_mode). It returns
// the controls with the switch pending until session.mode_set comes back (daemons without
// session_controls: in force at once, as they never answer).
func (o *Orchestrator) SetSessionControls(ctx context.Context, in ControlsChange) (SessionControls, error) {
	var out SessionControls
	err := o.core.InTx(ctx, func(tx *core.Tx) error {
		lead, t, err := soloLead(ctx, tx, in.ProjectID)
		if err != nil {
			return err
		}
		if lead, err = expireSwitch(ctx, tx, lead); err != nil {
			return err
		}
		if err := tx.Gorm(ctx).Exec(`SELECT 1 FROM at_employees WHERE id = ? FOR UPDATE`, lead.ID).Error; err != nil {
			return err
		}
		p, err := o.project(ctx, tx, in.ProjectID)
		if err != nil {
			return err
		}
		cur, err := controlsView(ctx, tx, t, lead, p)
		if err != nil {
			return err
		}
		ch, err := checkChange(cur, in)
		if err != nil {
			return err
		}
		if ch == (ControlsPending{}) {
			out = cur
			return nil
		}
		if err := saveChoice(ctx, tx, lead.ID, ch); err != nil {
			return err
		}
		if err := o.sendControls(ctx, tx, lead, ch); err != nil {
			return err
		}
		if lead, err = core.EmployeeByID(ctx, tx, lead.ID); err != nil {
			return err
		}
		if out, err = controlsView(ctx, tx, t, lead, p); err != nil {
			return err
		}
		return emitControls(ctx, tx, t, "", out.Pending == nil)
	})
	return out, err
}

// soloLead is the employee of a session's thread; ErrNotSession for anything else.
func soloLead(ctx context.Context, q core.DB, projectID string) (core.Employee, core.Thread, error) {
	t, err := SessionThread(ctx, q, projectID)
	if errors.Is(err, core.ErrNotFound) {
		return core.Employee{}, t, ErrNotSession
	}
	if err != nil {
		return core.Employee{}, t, err
	}
	lead, err := core.Lead(ctx, q, t.ID)
	if err != nil {
		return lead, t, err
	}
	if !lead.Spec.Solo {
		return lead, t, ErrNotSession
	}
	return lead, t, nil
}

// checkChange refuses values the session cannot take and drops the ones it already runs.
func checkChange(cur SessionControls, in ControlsChange) (ControlsPending, error) {
	var ch ControlsPending
	if cur.Pending != nil {
		return ch, ErrControlsBusy
	}
	model := cur.Model
	if in.Model != nil && *in.Model != "" && *in.Model != cur.Model {
		if len(cur.Models) > 0 && !slices.ContainsFunc(cur.Models, func(m ModelChoice) bool { return m.ID == *in.Model }) {
			return ch, &ControlError{"model", msg.T("这个会话不能切换到模型 {model}", "model", *in.Model)}
		}
		ch.Model, model = *in.Model, *in.Model
	}
	modes := cur.Modes
	if ch.Model != "" {
		modes = modesFor(cur.Runtime, cur.Models, model, slices.ContainsFunc(cur.Modes, func(m ModeOption) bool { return m.ID == "bypassPermissions" }))
		if cur.NodeOutdated {
			modes = legacyMenu(cur.Runtime, modes)
		}
	}
	onMenu := func(id string) bool { return slices.ContainsFunc(modes, func(m ModeOption) bool { return m.ID == id }) }
	if in.PermissionMode != nil && *in.PermissionMode != "" && *in.PermissionMode != cur.PermissionMode {
		if !onMenu(*in.PermissionMode) {
			return ch, &ControlError{"permission_mode", msg.T("这个会话不能用 {mode} 模式", "mode", *in.PermissionMode)}
		}
		ch.PermissionMode = *in.PermissionMode
	}
	// (On an outdated daemon the menu is the legacy one, which may not hold the mode the session
	// opened in, e.g. a Codex role's bypass: a model switch alone keeps that mode.)
	if ch.Model != "" && ch.PermissionMode == "" && cur.PermissionMode != "" && !cur.NodeOutdated && !onMenu(cur.PermissionMode) {
		return ch, &ControlError{"model", msg.T("模型 {model} 不支持当前的{mode}模式，请先换一个权限模式", "model", model, "mode", msg.T(modeLabels[cur.PermissionMode]))}
	}
	if in.Effort != nil && *in.Effort != "" && (*in.Effort != cur.Effort || ch.Model != "") {
		if cur.NodeOutdated {
			return ch, &ControlError{"effort", msg.T("会话所在节点的守护进程太旧，不能切换思考强度，请先升级节点")}
		}
		if !runtimes.Of(cur.Runtime).Efforts {
			return ch, &ControlError{"effort", msg.T("这个运行时的思考强度写在模型里，请切换模型")}
		}
		if runtimes.Of(cur.Runtime).EffortFeature != "" && len(cur.Efforts) == 0 {
			return ch, &ControlError{"effort", msg.T("会话所在节点的守护进程太旧，不能切换思考强度，请先升级节点")}
		}
		if efforts := effortsOf(cur.Runtime, cur.Models, model); effortsKnown(cur) && !slices.Contains(efforts, *in.Effort) {
			return ch, &ControlError{"effort", msg.T("模型 {model} 没有 {effort} 这一档思考强度", "model", model, "effort", *in.Effort)}
		}
		ch.Effort = *in.Effort
	}
	if ch.Model != "" && ch.Effort == "" && cur.Effort != "" && effortsKnown(cur) && !slices.Contains(effortsOf(cur.Runtime, cur.Models, model), cur.Effort) {
		ch.clearEffort = true // the new model has no such level: back to its default
	}
	return ch, nil
}

// effortsKnown reports whether the effort menu is known: the session's models were reported, or
// the runtime has default levels (Antigravity).
func effortsKnown(cur SessionControls) bool {
	return len(cur.Models) > 0 || len(runtimes.Of(cur.Runtime).DefaultEfforts) > 0
}

// menuEffort is the session's effort as the menu shows it: none when the menu is known (the
// model's levels, else the runtime's defaults) and lacks it, e.g. a project's "max" for
// Antigravity; the session runs on its default.
func menuEffort(c SessionControls) string {
	if effortsKnown(c) && !slices.Contains(c.Efforts, c.Effort) {
		return ""
	}
	return c.Effort
}

// saveChoice keeps the picks on the employee: a reopened session opens with them.
func saveChoice(ctx context.Context, tx *core.Tx, employeeID string, ch ControlsPending) error {
	set := map[string]any{}
	if ch.PermissionMode != "" {
		set["session_mode"] = ch.PermissionMode
	}
	if ch.Model != "" {
		set["model"] = ch.Model
	}
	if ch.Effort != "" {
		set["session_effort"] = ch.Effort
	}
	if ch.clearEffort {
		set["session_effort"] = ""
	}
	return tx.Gorm(ctx).Table("at_employees").Where("id = ?", employeeID).Updates(set).Error
}

// sendControls sends the switch to the employee's live session, if it has one on a node.
func (o *Orchestrator) sendControls(ctx context.Context, tx *core.Tx, e core.Employee, ch ControlsPending) error {
	s, err := core.LiveSession(ctx, tx, e.ID)
	if errors.Is(err, core.ErrNotFound) || (err == nil && s.NodeID == nil) {
		return nil // the next session opens with the picks
	}
	if err != nil {
		return err
	}
	body := protocol.SessionSetMode{SessionID: protocol.SessionID(s.ID)}
	if ch.PermissionMode != "" {
		m := protocol.SessionSetModePermissionMode(ch.PermissionMode)
		body.PermissionMode = &m
	}
	if ch.Model != "" {
		body.Model = &ch.Model
	}
	answers, err := core.NodeHasFeature(ctx, tx, *s.NodeID, FeatureSessionControls)
	if err != nil {
		return err
	}
	if ch.Effort != "" && answers { // older daemons refuse the field (checkChange keeps it out)
		body.Effort = &ch.Effort
	}
	c := s.Controls
	c.Error = ""
	prevEffort := c.Effort
	if ch.clearEffort {
		c.Effort = "" // the new model does not take it
	}
	set := map[string]any{}
	if answers {
		id := core.NewID("ms")
		body.RequestID = &id
		c.Pending = &core.ControlsSwitch{RequestID: id, PermissionMode: ch.PermissionMode, Model: ch.Model, Effort: ch.Effort,
			ClearEffort: ch.clearEffort, PrevChoiceEffort: e.SessionEffort, At: time.Now().UTC()}
		if ch.clearEffort {
			c.Pending.PrevEffort = prevEffort
		}
	} else {
		applyControls(&c, set, ch.PermissionMode, ch.Model, ch.Effort)
	}
	set["controls"] = jsonOf(c)
	if err := tx.Gorm(ctx).Table("at_agent_sessions").Where("id = ?", s.ID).Updates(set).Error; err != nil {
		return err
	}
	_, err = o.gw.Enqueue(ctx, tx, *s.NodeID, nodegw.Command{Type: protocol.TypeSessionSetMode, Body: body,
		SessionID: s.ID, OpenGen: s.OpenGen})
	return err
}

func applyControls(c *core.SessionControls, set map[string]any, mode, model, effort string) {
	if mode != "" {
		set["permission_mode"] = mode
	}
	if model != "" {
		c.Model = model
	}
	if effort != "" {
		c.Effort = effort
	}
}

// HandleModeSet takes session.mode_set from nodeID: the session runs in what it reports; a failed
// switch is recorded and the employee's picks go back to what still runs. A session_controls event
// tells the web to refetch.
func (o *Orchestrator) HandleModeSet(ctx context.Context, nodeID string, m *protocol.SessionModeSet) error {
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		s, err := core.LockSession(ctx, tx, string(m.SessionID))
		if err != nil || s.NodeID == nil || *s.NodeID != nodeID || int(m.OpenGen) != s.OpenGen {
			return ignoreMissing(err)
		}
		c := s.Controls
		var sent *core.ControlsSwitch
		if c.Pending != nil && c.Pending.RequestID == deref(m.RequestID) {
			sent, c.Pending = c.Pending, nil
		}
		reported := deref(m.Effort)
		if sent != nil && m.Ok && sent.ClearEffort && sent.Effort == "" {
			// The model switch dropped the effort: older daemons still report the old level (the new
			// model does not take it), so the session and the employee stay on the model's default.
			reported, m.Effort = "", nil
		}
		set := map[string]any{}
		applyControls(&c, set, deref(m.PermissionMode), deref(m.Model), reported)
		c.Error = ""
		lead, err := switchedLead(ctx, tx, s)
		if err != nil {
			return err
		}
		if !m.Ok {
			c.Error = deref(m.Error)
			if c.Error == "" {
				c.Error = "节点没有接受这次切换"
			}
			if err := revertChoice(ctx, tx, s.EmployeeID, sent, m); err != nil {
				return err
			}
		} else if lead != nil {
			// A lead's or the coordinator's switch keeps the model picked ('' = the agent's); the card
			// says it took.
			if sent != nil && sent.Model != "" {
				if err := o.switchTook(ctx, tx, *lead); err != nil {
					return err
				}
			}
		} else if sent != nil {
			// The switch took: the employee's picks follow what the session now runs (also undoing a
			// late answer to an older switch that came in while this one waited). The effort only
			// when this switch changed it: a pick that follows the default stays so.
			if err := syncChoice(ctx, tx, s.EmployeeID, m, sent.Effort != "" || sent.ClearEffort); err != nil {
				return err
			}
		} else if m.RequestID != nil && c.Pending == nil {
			// The answer to a switch that already timed out (expireSwitch put the picks back): the
			// session runs what it reports, so the employee's picks follow it again. Not while a newer
			// switch waits: its picks are the user's latest and its own answer settles them.
			if err := syncChoice(ctx, tx, s.EmployeeID, m, true); err != nil {
				return err
			}
		}
		set["controls"] = jsonOf(c)
		if err := tx.Gorm(ctx).Table("at_agent_sessions").Where("id = ?", s.ID).Updates(set).Error; err != nil {
			return err
		}
		if lead != nil {
			return o.emitConversationModel(ctx, tx, *lead)
		}
		if s.ThreadID == nil {
			return nil
		}
		t, err := core.ThreadByID(ctx, tx, *s.ThreadID)
		if err != nil {
			return ignoreMissing(err)
		}
		return emitControls(ctx, tx, t, c.Error, m.Ok)
	})
}

// switchedLead is the session's employee when it is a coordinator or lead (their switches,
// switch.go), nil for anyone else.
func switchedLead(ctx context.Context, tx *core.Tx, s core.AgentSession) (*core.Employee, error) {
	if s.EmployeeID == "" {
		return nil, nil
	}
	e, err := core.EmployeeByID(ctx, tx, s.EmployeeID)
	if err != nil || !core.LeadTier(e.Tier) || e.Spec.Solo {
		return nil, ignoreMissing(err)
	}
	return &e, nil
}

// revertChoice puts the picks the failed switch made back to what the session still runs (only the
// fields that switch changed; an answer to no pending switch changes nothing).
func revertChoice(ctx context.Context, tx *core.Tx, employeeID string, sent *core.ControlsSwitch, m *protocol.SessionModeSet) error {
	if sent == nil {
		return nil
	}
	set := map[string]any{}
	if sent.PermissionMode != "" {
		set["session_mode"] = deref(m.PermissionMode)
	}
	if v := deref(m.Model); sent.Model != "" && v != "" {
		set["model"] = v
	}
	if sent.Effort != "" || sent.ClearEffort {
		set["session_effort"] = deref(m.Effort)
	}
	if len(set) == 0 {
		return nil
	}
	return tx.Gorm(ctx).Table("at_employees").Where("id = ?", employeeID).Updates(set).Error
}

// syncChoice sets the employee's picks to what a session.mode_set that took reports (the effort
// only with effort: a reported one, or none when the switch dropped it).
func syncChoice(ctx context.Context, tx *core.Tx, employeeID string, m *protocol.SessionModeSet, effort bool) error {
	set := map[string]any{}
	if v := deref(m.PermissionMode); v != "" {
		set["session_mode"] = v
	}
	if v := deref(m.Model); v != "" {
		set["model"] = v
	}
	if effort {
		set["session_effort"] = deref(m.Effort)
	}
	if len(set) == 0 {
		return nil
	}
	return tx.Gorm(ctx).Table("at_employees").Where("id = ?", employeeID).Updates(set).Error
}

// emitControls tells the session's page that its controls changed (api.md §1.1 session_controls).
func emitControls(ctx context.Context, tx *core.Tx, t core.Thread, errText string, applied bool) error {
	payload := map[string]any{"thread_id": t.ID, "applied": applied}
	if errText != "" {
		payload["error"] = errText
	}
	_, err := tx.Emit(ctx, t.ProjectID, &t.ID, core.EvSessionControls, "", payload)
	return err
}

// controlsView computes SessionControls for a session's employee.
func controlsView(ctx context.Context, q core.DB, t core.Thread, e core.Employee, p store.Project) (SessionControls, error) {
	out := SessionControls{ThreadID: t.ID, Runtime: runtimes.Of(e.Runtime).ID, Modes: []ModeOption{}, Models: []ModelChoice{}, Efforts: []string{}}
	out.PermissionMode, out.Model, out.Effort = soloMode(e), core.Model(e, p), soloEffort(e, p)
	latest, err := core.LatestSession(ctx, q, e.ID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return out, err
	}
	if err == nil {
		out.Models = initModels(latest.Init)
	}
	if err == nil && latest.State != "closed" && latest.NodeID != nil {
		out.Live = true
		if latest.PermissionMode != "" {
			out.PermissionMode = latest.PermissionMode
		}
		if latest.Controls.Model != "" {
			out.Model = latest.Controls.Model
		}
		if latest.Controls.Effort != "" {
			out.Effort = latest.Controls.Effort
		}
		out.Error = latest.Controls.Error
		if pd := latest.Controls.Pending; pd != nil && time.Since(pd.At) < controlsPendingFor {
			out.Pending = &ControlsPending{PermissionMode: pd.PermissionMode, Model: pd.Model, Effort: pd.Effort, Since: pd.At}
		}
	}
	bypass := Bypass(e)
	out.Modes = modesFor(out.Runtime, out.Models, out.Model, bypass)
	out.Efforts = effortsOf(out.Runtime, out.Models, out.Model)
	if !runtimes.Of(out.Runtime).Efforts {
		out.Efforts = []string{}
	}
	if f := runtimes.Of(out.Runtime).EffortFeature; f != "" {
		has, err := nodeHas(ctx, q, e, latest, f)
		if err != nil {
			return out, err
		}
		if !has {
			out.Efforts, out.Effort = []string{}, "" // e.g. Antigravity before agent_spec: no effort reaches agy
		}
	}
	out.Effort = menuEffort(out)
	if out.NodeOutdated, err = nodeOutdated(ctx, q, e, latest); err != nil || !out.NodeOutdated {
		return out, err
	}
	// A daemon without session_controls: the session runs in the role's mode, switches only to
	// the old set_mode values (Claude) and has no effort to pick.
	if !out.Live {
		out.PermissionMode = legacyMode(e)
	}
	out.Efforts = []string{}
	out.Modes = legacyMenu(out.Runtime, out.Modes)
	return out, nil
}

// legacyMenu keeps the modes a daemon without session_controls switches to: Claude's old set_mode
// values; none for Codex and Antigravity.
func legacyMenu(runtime string, modes []ModeOption) []ModeOption {
	return slices.DeleteFunc(slices.Clone(modes), func(m ModeOption) bool {
		return runtimes.Of(runtime).ID != runtimes.Claude || !slices.Contains(legacyModes, m.ID)
	})
}

// nodeOutdated reports whether the node of the employee's latest session (else its own node)
// runs a daemon without session_controls; false when there is no node yet.
func nodeOutdated(ctx context.Context, q core.DB, e core.Employee, latest core.AgentSession) (bool, error) {
	ok, err := nodeHas(ctx, q, e, latest, FeatureSessionControls)
	return !ok, err
}

// nodeHas reports whether the node of the employee's latest session (else its own node) has a
// hello feature; true when there is no node yet.
func nodeHas(ctx context.Context, q core.DB, e core.Employee, latest core.AgentSession, feature string) (bool, error) {
	node := latest.NodeID
	if node == nil {
		node = e.NodeID
	}
	if node == nil {
		return true, nil
	}
	return core.NodeHasFeature(ctx, q, *node, feature)
}

// legacyMode is the mode a session's employee opens in on a daemon without session_controls: the
// role's, as before session controls.
func legacyMode(e core.Employee) string {
	if Bypass(e) {
		return "bypassPermissions"
	}
	return "default"
}

// soloEffort is the effort a session's employee runs with: the user's pick, else (Claude,
// Antigravity: RoleEffort) the project's thread effort or the role's; Codex sessions only take an
// effort the user picked.
func soloEffort(e core.Employee, p store.Project) string {
	if runtimes.Of(e.Runtime).RoleEffort {
		return effort(e, p)
	}
	if runtimes.Of(e.Runtime).Efforts {
		return e.SessionEffort
	}
	return ""
}

// modesFor is the permission menu of a runtime for a model: auto only when the model supports it
// (Claude; unknown models keep it, the daemon refuses it if not), bypassPermissions only when allowed.
func modesFor(runtime string, models []ModelChoice, model string, bypass bool) []ModeOption {
	rt := runtimes.Of(runtime)
	applies := "next_turn"
	if rt.ModeSwitchNow {
		applies = "now"
	}
	out := []ModeOption{}
	for _, id := range rt.Modes {
		if id == "bypassPermissions" && !bypass {
			continue
		}
		if id == "auto" && rt.ID == runtimes.Claude {
			if i := slices.IndexFunc(models, func(m ModelChoice) bool { return m.ID == model }); i >= 0 && !models[i].SupportsAuto {
				continue
			}
		}
		hint := modeHints[id]
		if h, ok := modeHints[rt.ID+":"+id]; ok {
			hint = h
		}
		out = append(out, ModeOption{ID: id, Label: modeLabels[id], Hint: hint, Applies: applies})
	}
	return out
}

// effortsOf is the effort menu of a model: the levels the daemon reported for it, else the
// runtime's DefaultEfforts (Antigravity: low / medium / high / xhigh).
func effortsOf(runtime string, models []ModelChoice, model string) []string {
	if i := slices.IndexFunc(models, func(m ModelChoice) bool { return m.ID == model }); i >= 0 && len(models[i].Efforts) > 0 {
		return slices.Clone(models[i].Efforts)
	}
	return append([]string{}, runtimes.Of(runtime).DefaultEfforts...)
}

// initModels reads the models session.opened reported.
func initModels(raw json.RawMessage) []ModelChoice {
	var init protocol.SessionInit
	out := []ModelChoice{}
	if len(raw) == 0 || json.Unmarshal(raw, &init) != nil {
		return out
	}
	for _, m := range init.Models {
		c := ModelChoice{ID: m.ID, Name: deref(m.Name), Description: deref(m.Description), Efforts: slices.Clone(m.Efforts),
			DefaultEffort: deref(m.DefaultEffort), SupportsAuto: m.SupportsAuto != nil && *m.SupportsAuto, Default: m.Default != nil && *m.Default}
		if c.Efforts == nil {
			c.Efforts = []string{}
		}
		out = append(out, c)
	}
	return out
}

func jsonOf(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// SessionOptions is GET /api/session-options: the permission modes, models and efforts a new
// session made from a role can start with (the new-session page).
type SessionOptions struct {
	Runtime     string        `json:"runtime"`
	DefaultMode string        `json:"default_mode" doc:"What the session opens in without a pick: Claude auto (when the model supports it, else default), Codex/Antigravity the role's"`
	Model       string        `json:"model" doc:"The model the session would run without a pick"`
	Modes       []ModeOption  `json:"modes"`
	Models      []ModelChoice `json:"models" doc:"From the user's latest session on this runtime ([] = none reported yet: type a model id)"`
	Efforts     []string      `json:"efforts" doc:"Effort levels of the model ([] = none to pick or not known yet)"`
}

// SessionOptionsFor computes SessionOptions for a role template, the agent (runtime) picked among
// its runtimes (empty: its first) and an optional model pick.
func (o *Orchestrator) SessionOptionsFor(ctx context.Context, userID string, role store.Role, runtime, model string) (SessionOptions, error) {
	if runtime == "" {
		runtime = role.RuntimeList()[0]
	}
	e := core.Employee{Tier: "lead", Runtime: runtimes.Of(runtime).ID, Spec: SessionRole(role, runtime, model, "")}
	e.Spec.Solo = true
	out := SessionOptions{Runtime: e.Runtime, Modes: []ModeOption{}, Models: []ModelChoice{}, Efforts: []string{}}
	var raw []json.RawMessage
	err := o.core.Pool.Gorm(ctx).Raw(`SELECT s.init FROM at_agent_sessions s
		JOIN at_employees e ON e.id = s.employee_id JOIN at_projects p ON p.id = e.project_id
		WHERE p.user_id = ? AND s.runtime = ? AND s.init->'models' IS NOT NULL ORDER BY s.opened_at DESC LIMIT 1`, userID, e.Runtime).Scan(&raw).Error
	if err != nil {
		return out, err
	}
	if len(raw) > 0 {
		out.Models = initModels(raw[0])
	}
	out.Model = firstNonEmpty(model, e.AgentModel(), core.BuiltinModel(e.Runtime))
	if out.Model == "" {
		if i := slices.IndexFunc(out.Models, func(m ModelChoice) bool { return m.Default }); i >= 0 {
			out.Model = out.Models[i].ID
		}
	}
	out.Modes = modesFor(e.Runtime, out.Models, out.Model, Bypass(e))
	out.DefaultMode = soloMode(e)
	if !slices.ContainsFunc(out.Modes, func(m ModeOption) bool { return m.ID == out.DefaultMode }) {
		out.DefaultMode = "default"
	}
	if runtimes.Of(e.Runtime).Efforts {
		out.Efforts = effortsOf(out.Runtime, out.Models, out.Model)
	}
	return out, nil
}
