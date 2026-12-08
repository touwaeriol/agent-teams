package orchestrator

import (
	"encoding/json"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// soloOpen is open() on a node whose daemon has session_controls.
func soloOpen(t *testing.T, e core.Employee, n store.Node) sessionInput {
	in := open(t, e, n)
	in.controls = true
	return in
}

func soloEmp(runtime, perm string) core.Employee {
	e := emp("lead", "dev", store.Role{Solo: true, PermissionMode: perm})
	e.Runtime = runtime
	return e
}

// TestSoloInitialModes: a session's Claude employee opens for auto (as default with prefer_auto,
// the daemon switches when the model supports it) and may skip prompts only when its role
// allows; Codex and Antigravity keep the role's mode. A mode picked in the session wins, except
// bypass on an ask role.
func TestSoloInitialModes(t *testing.T) {
	o, _ := buildOpen(soloOpen(t, soloEmp("claude", store.PermBypass), store.Node{Isolation: "none"}))
	c := o.Claude
	if c.PermissionMode != "default" || c.PreferAuto == nil || !*c.PreferAuto || c.AllowDangerouslySkipPermissions == nil || !*c.AllowDangerouslySkipPermissions {
		t.Fatalf("claude session opens for auto: %+v", c)
	}
	if openMode(o) != "default" {
		t.Fatalf("recorded as default until session.opened says auto: %q", openMode(o))
	}
	ask := soloEmp("claude", store.PermAsk)
	if o, _ = buildOpen(soloOpen(t, ask, store.Node{Isolation: "none"})); o.Claude.PreferAuto == nil || o.Claude.AllowDangerouslySkipPermissions != nil {
		t.Fatalf("ask role: auto, no bypass: %+v", o.Claude)
	}
	ask.SessionMode = "bypassPermissions"
	if o, _ = buildOpen(soloOpen(t, ask, store.Node{Isolation: "none"})); o.Claude.PermissionMode != "default" || o.Claude.PreferAuto == nil {
		t.Fatalf("a bypass pick on an ask role is ignored: %+v", o.Claude)
	}
	for _, m := range []string{"plan", "acceptEdits", "default", "bypassPermissions"} {
		e := soloEmp("claude", store.PermBypass)
		e.SessionMode = m
		o, _ = buildOpen(soloOpen(t, e, store.Node{Isolation: "none"}))
		if string(o.Claude.PermissionMode) != m || o.Claude.PreferAuto != nil {
			t.Fatalf("picked %s: %+v", m, o.Claude)
		}
	}
	member, _ := buildOpen(open(t, emp("member", "dev", store.Role{PermissionMode: store.PermBypass}), store.Node{Isolation: "none"}))
	if member.Claude.PermissionMode != "bypassPermissions" || member.Claude.PreferAuto != nil {
		t.Fatalf("members are unchanged: %+v", member.Claude)
	}

	cx := soloEmp("codex", store.PermAsk)
	o, _ = buildOpen(soloOpen(t, cx, store.Node{Isolation: "agent_user"}))
	if o.Codex.Sandbox != "workspace-write" || o.Codex.ApprovalPolicy != "untrusted" || o.Codex.ApprovalsReviewer != nil || openMode(o) != "default" {
		t.Fatalf("codex session keeps the ask role: %+v", o.Codex)
	}
	cx.SessionMode, cx.SessionEffort = "auto", "high"
	o, _ = buildOpen(soloOpen(t, cx, store.Node{Isolation: "agent_user"}))
	if o.Codex.Sandbox != "workspace-write" || o.Codex.ApprovalPolicy != "on-request" || o.Codex.ApprovalsReviewer == nil ||
		*o.Codex.ApprovalsReviewer != "auto_review" || o.Codex.Effort == nil || *o.Codex.Effort != "high" ||
		!strings.Contains(string(*o.Codex.Config), "o__web/.git") || openMode(o) != "auto" || openControls(o).Effort != "high" {
		t.Fatalf("codex auto: %+v", o.Codex)
	}
	byp := soloEmp("codex", store.PermBypass)
	if o, _ = buildOpen(soloOpen(t, byp, store.Node{Isolation: "agent_user"})); o.Codex.Sandbox != "danger-full-access" || openMode(o) != "bypassPermissions" ||
		o.Codex.Config == nil || !strings.Contains(string(*o.Codex.Config), "o__web/.git") {
		t.Fatalf("codex session keeps the bypass role, and its writable roots for a later switch: %+v", o.Codex)
	}

	old, _ := buildOpen(open(t, soloEmp("claude", store.PermBypass), store.Node{Isolation: "none"}))
	if old.Claude.PermissionMode != "bypassPermissions" || old.Claude.PreferAuto != nil {
		t.Fatalf("a daemon without session_controls gets the role's mode: %+v", old.Claude)
	}
	ag := soloEmp("antigravity", store.PermBypass)
	if o, _ = buildOpen(soloOpen(t, ag, store.Node{Isolation: "agent_user"})); o.Antigravity.Approval != "auto" {
		t.Fatalf("antigravity keeps the role: %+v", o.Antigravity)
	}
	ag.SessionMode = "default"
	if o, _ = buildOpen(soloOpen(t, ag, store.Node{Isolation: "agent_user"})); o.Antigravity.Approval != "ask" || openMode(o) != "default" {
		t.Fatalf("antigravity picked default: %+v", o.Antigravity)
	}
}

// TestSoloModelAndEffort: a session's employee runs the model and effort its user picked in the
// session (unlike a thread lead, whose model is fixed).
func TestSoloModelAndEffort(t *testing.T) {
	p := store.Project{LeadPick: store.AgentPick{Effort: "high"}}
	e := soloEmp("claude", store.PermBypass)
	e.Spec.Model = "claude-role"
	if core.Model(e, p) != "claude-role" || effort(e, p) != "high" {
		t.Fatalf("before a pick: %q %q", core.Model(e, p), effort(e, p))
	}
	e.Model, e.SessionEffort = "claude-picked", "low"
	if core.Model(e, p) != "claude-picked" || effort(e, p) != "low" {
		t.Fatalf("picked: %q %q", core.Model(e, p), effort(e, p))
	}
	lead := emp("lead", "lead", store.Role{Model: "claude-role"})
	lead.Model = "claude-picked"
	if core.Model(lead, p) != "claude-role" {
		t.Fatalf("a thread lead's model stays fixed: %q", core.Model(lead, p))
	}
}

// TestModesFor: the menu follows the runtime and the model: auto hidden for a model without
// supportsAutoMode, bypass only when allowed, Codex and Antigravity from the next turn.
func TestModesFor(t *testing.T) {
	models := []ModelChoice{{ID: "claude-a", SupportsAuto: true, Efforts: []string{"low", "high"}}, {ID: "claude-old", Efforts: []string{}}}
	ids := func(list []ModeOption) string {
		out := []string{}
		for _, m := range list {
			out = append(out, m.ID+"/"+m.Applies)
		}
		return strings.Join(out, ",")
	}
	if got := ids(modesFor("claude", models, "claude-a", true)); got != "auto/now,default/now,acceptEdits/now,plan/now,bypassPermissions/now" {
		t.Fatalf("claude %s", got)
	}
	if got := ids(modesFor("claude", models, "claude-old", false)); got != "default/now,acceptEdits/now,plan/now" {
		t.Fatalf("claude without auto or bypass %s", got)
	}
	if got := ids(modesFor("claude", nil, "claude-unknown", false)); !strings.HasPrefix(got, "auto/now") {
		t.Fatalf("an unknown model keeps auto (the daemon refuses it if not): %s", got)
	}
	if got := ids(modesFor("codex", nil, "", true)); got != "auto/next_turn,default/next_turn,bypassPermissions/next_turn" {
		t.Fatalf("codex %s", got)
	}
	if got := ids(modesFor("antigravity", nil, "", true)); got != "default/next_turn,bypassPermissions/next_turn" {
		t.Fatalf("antigravity %s", got)
	}
	cur := SessionControls{Runtime: "claude", PermissionMode: "auto", Model: "claude-a", Effort: "high", Models: models,
		Modes: modesFor("claude", models, "claude-a", false)}
	str := func(s string) *string { return &s }
	if _, err := checkChange(cur, ControlsChange{PermissionMode: str("bypassPermissions")}); err == nil {
		t.Fatal("bypass is not on the menu")
	}
	if _, err := checkChange(cur, ControlsChange{Model: str("claude-old"), PermissionMode: str("auto")}); err == nil {
		t.Fatal("auto with a model without auto")
	}
	if _, err := checkChange(cur, ControlsChange{Effort: str("max")}); err == nil {
		t.Fatal("an effort the model lacks")
	}
	if _, err := checkChange(cur, ControlsChange{Model: str("gpt-x")}); err == nil {
		t.Fatal("a model not listed")
	}
	ch, err := checkChange(cur, ControlsChange{PermissionMode: str("auto"), Effort: str("low"), Model: str("claude-a")})
	if err != nil || ch != (ControlsPending{Effort: "low"}) {
		t.Fatalf("unchanged values are dropped: %+v %v", ch, err)
	}
	if _, err := checkChange(SessionControls{Runtime: "antigravity", Models: []ModelChoice{}}, ControlsChange{Effort: str("high")}); err == nil {
		t.Fatal("antigravity on a daemon without agent_spec has no effort menu")
	}
	ch, err = checkChange(SessionControls{Runtime: "claude", PermissionMode: "default", Model: "claude-a", Effort: "high", Models: models,
		Modes: modesFor("claude", models, "claude-a", false)}, ControlsChange{Model: str("claude-old")})
	if err != nil || ch.Model != "claude-old" || !ch.clearEffort {
		t.Fatalf("a model without the effort drops it: %+v %v", ch, err)
	}
	if _, err := checkChange(SessionControls{Runtime: "claude", NodeOutdated: true}, ControlsChange{Effort: str("low")}); err == nil {
		t.Fatal("no effort on an outdated daemon")
	}
	old := SessionControls{Runtime: "claude", PermissionMode: "default", Model: "claude-a", Models: models, NodeOutdated: true,
		Modes: legacyMenu("claude", modesFor("claude", models, "claude-a", true))}
	if _, err := checkChange(old, ControlsChange{Model: str("claude-old"), PermissionMode: str("plan")}); err == nil {
		t.Fatal("an outdated daemon: model + plan must not get past the legacy menu")
	}
	if ch, err := checkChange(old, ControlsChange{Model: str("claude-old"), PermissionMode: str("acceptEdits")}); err != nil || ch.PermissionMode != "acceptEdits" {
		t.Fatalf("an outdated daemon: model + a legacy mode %+v %v", ch, err)
	}
	for _, rt := range []string{"codex", "antigravity"} {
		oc := SessionControls{Runtime: rt, PermissionMode: "bypassPermissions", Model: "m1", NodeOutdated: true, Models: []ModelChoice{},
			Modes: legacyMenu(rt, modesFor(rt, nil, "m1", true))}
		for _, mode := range []string{"default", "auto", "plan"} {
			if _, err := checkChange(oc, ControlsChange{Model: str("m2"), PermissionMode: str(mode)}); err == nil {
				t.Fatalf("%s on an outdated daemon: model + %s must be refused", rt, mode)
			}
		}
		if ch, err := checkChange(oc, ControlsChange{Model: str("m2")}); err != nil || ch.Model != "m2" {
			t.Fatalf("%s on an outdated daemon: a model switch alone %+v %v", rt, ch, err)
		}
	}
	cur.Pending = &ControlsPending{Effort: "low"}
	if _, err := checkChange(cur, ControlsChange{Effort: str("low")}); err != ErrControlsBusy {
		t.Fatalf("one switch at a time: %v", err)
	}
}

// TestAntigravityEffortMenu (#96): Antigravity's effort menu is the thought levels the daemon
// reported for the model, else low / medium / high / xhigh (also without any model list); Claude
// and Codex have no fallback. An empty menu (a daemon without agent_spec, controlsView) refuses an
// effort. Without a pick Antigravity takes the project's effort, then the role's.
func TestAntigravityEffortMenu(t *testing.T) {
	models := []ModelChoice{{ID: "gemini-4-neon", Efforts: []string{"low", "high"}}, {ID: "gemini-4-flash", Efforts: []string{}}}
	for _, c := range []struct{ runtime, model, want string }{
		{"antigravity", "gemini-4-neon", "low,high"},
		{"antigravity", "gemini-4-flash", "low,medium,high,xhigh"},
		{"antigravity", "unknown", "low,medium,high,xhigh"},
		{"claude", "unknown", ""},
		{"codex", "gemini-4-flash", ""},
	} {
		if got := strings.Join(effortsOf(c.runtime, models, c.model), ","); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.runtime, c.model, got, c.want)
		}
	}
	str := func(s string) *string { return &s }
	cur := SessionControls{Runtime: "antigravity", PermissionMode: "default", Model: "gemini-4-neon", Models: models,
		Modes: modesFor("antigravity", models, "gemini-4-neon", false), Efforts: effortsOf("antigravity", models, "gemini-4-neon")}
	if ch, err := checkChange(cur, ControlsChange{Effort: str("high")}); err != nil || ch.Effort != "high" {
		t.Fatalf("a reported level: %+v %v", ch, err)
	}
	if _, err := checkChange(cur, ControlsChange{Effort: str("xhigh")}); err == nil {
		t.Fatal("a level the model did not report")
	}
	if ch, err := checkChange(cur, ControlsChange{Model: str("gemini-4-flash"), Effort: str("xhigh")}); err != nil || ch.Effort != "xhigh" {
		t.Fatalf("the default levels of a model without reported ones: %+v %v", ch, err)
	}
	noModels := SessionControls{Runtime: "antigravity", PermissionMode: "default", Models: []ModelChoice{},
		Modes: modesFor("antigravity", nil, "", false), Efforts: effortsOf("antigravity", nil, "")}
	if _, err := checkChange(noModels, ControlsChange{Effort: str("max")}); err == nil {
		t.Fatal("without a model list the default levels still check the pick")
	}
	if ch, err := checkChange(noModels, ControlsChange{Effort: str("medium")}); err != nil || ch.Effort != "medium" {
		t.Fatalf("a default level without a model list: %+v %v", ch, err)
	}
	cur.Efforts = []string{}
	if _, err := checkChange(cur, ControlsChange{Effort: str("high")}); err == nil {
		t.Fatal("no menu (daemon without agent_spec): no effort")
	}
	e := soloEmp("antigravity", store.PermBypass)
	if got := soloEffort(e, store.Project{LeadPick: store.AgentPick{Effort: "high"}}); got != "high" {
		t.Fatalf("antigravity takes the project's effort: %q", got)
	}
	e.Spec.Effort = "low"
	if got := soloEffort(e, store.Project{}); got != "low" {
		t.Fatalf("then the role's: %q", got)
	}
	e.SessionEffort = "xhigh"
	if got := soloEffort(e, store.Project{LeadPick: store.AgentPick{Effort: "high"}}); got != "xhigh" {
		t.Fatalf("the session's pick first: %q", got)
	}
}

// TestMenuEffort (#96): an effort not on the menu is cleared, also when the menu is the runtime's
// defaults for lack of a model list; kept when the menu is unknown.
func TestMenuEffort(t *testing.T) {
	models := []ModelChoice{{ID: "claude-opus", Efforts: []string{"high", "max"}}}
	for _, c := range []struct {
		name string
		in   SessionControls
		want string
	}{
		{"antigravity default menu, max", SessionControls{Runtime: "antigravity", Effort: "max", Models: []ModelChoice{}, Efforts: effortsOf("antigravity", nil, "")}, ""},
		{"antigravity default menu, high", SessionControls{Runtime: "antigravity", Effort: "high", Models: []ModelChoice{}, Efforts: effortsOf("antigravity", nil, "")}, "high"},
		{"antigravity without agent_spec", SessionControls{Runtime: "antigravity", Effort: "high", Models: []ModelChoice{}, Efforts: []string{}}, ""},
		{"claude reported, max", SessionControls{Runtime: "claude", Model: "claude-opus", Effort: "max", Models: models, Efforts: effortsOf("claude", models, "claude-opus")}, "max"},
		{"claude reported, low", SessionControls{Runtime: "claude", Model: "claude-opus", Effort: "low", Models: models, Efforts: effortsOf("claude", models, "claude-opus")}, ""},
		{"claude unknown menu", SessionControls{Runtime: "claude", Effort: "max", Models: []ModelChoice{}, Efforts: []string{}}, "max"},
	} {
		if got := menuEffort(c.in); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestOpenControlsAntigravity: the recorded effort of an Antigravity session is the AgentSpec's
// (a daemon with agent_spec applies it), none on the legacy block alone.
func TestOpenControlsAntigravity(t *testing.T) {
	eff := "high"
	open := protocol.SessionOpen{Antigravity: &protocol.AntigravitySessionOptions{Model: "gemini-4-neon"}}
	if c := openControls(open); c.Model != "gemini-4-neon" || c.Effort != "" {
		t.Fatalf("legacy %+v", c)
	}
	open.Agent = &protocol.AgentSpec{Effort: &eff}
	if c := openControls(open); c.Model != "gemini-4-neon" || c.Effort != "high" {
		t.Fatalf("agent_spec %+v", c)
	}
}

func TestInitModels(t *testing.T) {
	yes := true
	name := "Opus"
	raw, _ := json.Marshal(protocol.SessionInit{Tools: []string{}, Models: []protocol.ModelOption{{ID: "claude-a", Name: &name, Efforts: []string{"low"}, SupportsAuto: &yes, Default: &yes}, {ID: "x"}}})
	got := initModels(raw)
	if len(got) != 2 || got[0].ID != "claude-a" || got[0].Name != "Opus" || strings.Join(got[0].Efforts, ",") != "low" || !got[0].SupportsAuto ||
		!got[0].Default || got[1].Efforts == nil || got[1].SupportsAuto {
		t.Fatalf("models %+v", got)
	}
	if len(initModels(nil)) != 0 {
		t.Fatal("no init")
	}
}
