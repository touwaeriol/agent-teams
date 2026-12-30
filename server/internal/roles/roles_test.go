package roles

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

var looks = Looks{
	Outfits:     []string{"coat", "hoodie", "suit", "tee"},
	Accessories: []string{"cap", "glasses", "headset", "none"},
	Colors:      []string{"#4C7BD0", "#3F8F6B"},
	Defaults: map[string]LookDefault{
		"coordinator": {Color: "#7A4FD1", Outfit: "hoodie", Accessory: "headset"},
		"*":           {Color: "#4C7BD0", Outfit: "tee", Accessory: "none"},
	},
}

func nodes() map[string]store.Node {
	return map[string]store.Node{
		"n1": {ID: "n1", Name: "rc-erio", Isolation: "none"},
		"n2": {ID: "n2", Name: "cvp", Isolation: "agent_user"},
		"n3": {ID: "n3", Name: "box", Isolation: "sandbox", Isolated: true},
	}
}

func TestDefaultsValidate(t *testing.T) {
	roles := Defaults(looks)
	if p := Validate(roles, Context{Nodes: nodes(), Looks: looks}); len(p) != 0 {
		t.Fatalf("defaults invalid: %v", p)
	}
	if roles[0].Look.Outfit != "hoodie" || roles[2].Look.Outfit != "tee" {
		t.Fatalf("looks not filled: %+v", roles[0].Look)
	}
}

func problemPaths(ps []Problem) string {
	var s []string
	for _, p := range ps {
		s = append(s, p.Path)
	}
	return strings.Join(s, " ")
}

func TestValidateRules(t *testing.T) {
	roles := Defaults(looks)
	ro := true
	roles = append(roles,
		store.Role{Tier: Member, Role: "Bad Key"},
		store.Role{Tier: Member, Role: "qa", Runtime: Codex, NodeIDs: []string{"n1"}},
		store.Role{Tier: Member, Role: "ops", PermissionMode: "always", NodeIDs: []string{"n1", "n2"}},
		store.Role{Tier: Member, Role: "rev", ReadOnly: &ro, PermissionMode: store.PermBypass, NodeIDs: []string{"n2"}},
		store.Role{Tier: Member, Role: "x", ReadOnly: &ro, NodeIDs: []string{"ghost"}, Look: store.Look{Outfit: "kimono"}},
	)
	Normalize(roles, looks)
	got := problemPaths(Validate(roles, Context{Nodes: nodes(), Looks: looks}))
	for _, want := range []string{"roles[3].role", "roles[4].agents[0].node_ids", "roles[5].permission_mode",
		"roles[7].agents[0].node_ids", "roles[7].look.outfit"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if roles[6].ReadOnly == nil || !*roles[6].ReadOnly {
		t.Fatal("read_only lost")
	}
}

// TestTierCountsAndCoordinatorRuntime: a Codex coordinator is no problem, a missing lead is.
func TestTierCountsAndCoordinatorRuntime(t *testing.T) {
	roles := []store.Role{{Tier: Coordinator, Role: "coordinator", Runtime: Codex}}
	Normalize(roles, looks)
	got := Validate(roles, Context{Nodes: nodes(), Looks: looks})
	if problemPaths(got) != "roles" {
		t.Fatalf("problems %v", got)
	}
}

// TestBypassIsDefault: members default to bypass and keep it on any node without a warning,
// legacy auto reads as bypass, ask stays (on any tier, #125), read-only roles may carry bypass.
func TestBypassIsDefault(t *testing.T) {
	ro := true
	roles := append(Defaults(looks), store.Role{Tier: Member, Role: "ops", PermissionMode: store.PermAsk, NodeIDs: []string{"n1"}},
		store.Role{Tier: Member, Role: "old", PermissionMode: store.PermLegacyAuto, NodeIDs: []string{"n1"}},
		store.Role{Tier: Member, Role: "rev", ReadOnly: &ro, PermissionMode: store.PermBypass},
		store.Role{Tier: Lead, Role: "lead2", PermissionMode: store.PermAsk})
	Normalize(roles, looks)
	if p := Validate(roles[:6], Context{Nodes: nodes(), Looks: looks}); len(p) != 0 {
		t.Fatalf("unexpected %v", p)
	}
	var got []string
	for _, r := range roles {
		got = append(got, r.PermissionMode)
	}
	if strings.Join(got, ",") != "bypass,bypass,bypass,ask,bypass,bypass,ask" {
		t.Fatalf("modes %v", got)
	}
	if w := Warnings(roles, nodes()); len(w) != 0 {
		t.Fatalf("warnings %v", w)
	}
	if p := Validate([]store.Role{{Tier: Member, Role: "x", PermissionMode: store.PermLegacyAuto}}, Context{Nodes: nodes(), Looks: looks}); !strings.Contains(problemPaths(p), "permission_mode") {
		t.Fatalf("auto accepted without normalize: %v", p)
	}
}

func TestWarnings(t *testing.T) {
	roles := []store.Role{{Role: "ops", PermissionMode: store.PermBypass, NodeIDs: []string{"gone", "n1"}}}
	w := Warnings(roles, nodes())
	if len(w) != 1 || w[0].Message != "Claude Code 的候选节点已删除" {
		t.Fatalf("warnings %v", w)
	}
}

// TestOldFormatRejected: the retired platform's leader/employees YAML is no longer read.
func TestOldFormatRejected(t *testing.T) {
	if _, err := FromYAML("leader: lead\nemployees:\n  - name: lead\n", nil); err == nil || !strings.Contains(err.Error(), "不再支持") {
		t.Fatalf("old format: %v", err)
	}
}

func TestYAMLRoundTrip(t *testing.T) {
	roles := append(Defaults(looks), store.Role{Tier: Member, Role: "qa", Title: "测试", Runtime: Codex,
		Sandbox: "workspace-write", NodeIDs: []string{"n2"}, PermissionMode: store.PermAsk})
	Normalize(roles, looks)
	text, err := ToYAML(roles, store.RoleDefaults{}, map[string]string{"n2": "cvp"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "coordinator:") || !strings.Contains(text, "type: codex") || !strings.Contains(text, "- cvp") {
		t.Fatalf("yaml:\n%s", text)
	}
	back, err := FromYAML(text, map[string]string{"cvp": "n2"})
	if err != nil {
		t.Fatal(err)
	}
	Normalize(back.Roles, looks)
	if len(back.Roles) != 4 || back.Roles[3].Runtime != Codex || back.Roles[3].NodeIDs[0] != "n2" || strings.Contains(text, "count:") ||
		back.Roles[3].PermissionMode != store.PermAsk || back.Roles[2].PermissionMode != store.PermBypass || strings.Contains(text, "bypass") {
		t.Fatalf("round trip %+v", back.Roles)
	}
	if _, err := FromYAML("members:\n  - {role: dev, count: 3}\n", nil); err != nil { // retired headcount: ignored
		t.Fatalf("older YAML with count: %v", err)
	}
	if _, err := FromYAML("members:\n  - {role: dev, colour: red}\n", nil); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestRandomLook(t *testing.T) {
	l := RandomLook(looks, rand.New(rand.NewPCG(1, 2)))
	if l.Color == "" || l.Outfit == "" || l.Accessory == "" {
		t.Fatalf("look %+v", l)
	}
}

func TestSkillsValidation(t *testing.T) {
	roles := Defaults(looks)
	roles[0].Skills = []string{"design"}
	roles[2].Skills = []string{"design", "design", "ghost"}
	Normalize(roles, looks)
	if len(roles[2].Skills) != 2 {
		t.Fatalf("skills not deduplicated: %v", roles[2].Skills)
	}
	known := map[string]bool{"design": true, "docs": true, "browser": true}
	got := problemPaths(Validate(roles, Context{Nodes: nodes(), Looks: looks, Skills: known}))
	if got != "roles[2].skills" {
		t.Fatalf("problems %q", got)
	}
	roles[2].Skills = []string{"docs"}
	if p := Validate(roles, Context{Nodes: nodes(), Looks: looks, Skills: known}); len(p) != 0 {
		t.Fatalf("valid skills refused: %v", p)
	}
}

func TestServersValidation(t *testing.T) {
	roles := append(Defaults(looks), store.Role{Tier: Member, Role: "qa", Title: "测试", ReadOnly: ptr(true)})
	roles[1].Servers = []string{"web"}
	roles[2].Servers = []string{"web", "web", "ghost"}
	roles[3].Servers = []string{"web"}
	Normalize(roles, looks)
	if len(roles[2].Servers) != 2 {
		t.Fatalf("servers not deduplicated: %v", roles[2].Servers)
	}
	known := map[string]bool{"web": true, "db": true}
	got := problemPaths(Validate(roles, Context{Nodes: nodes(), Looks: looks, Servers: known}))
	if got != "roles[2].servers" {
		t.Fatalf("problems %q", got)
	}
	roles[2].Servers = []string{"db", "web"}
	if p := Validate(roles, Context{Nodes: nodes(), Looks: looks, Servers: known}); len(p) != 0 {
		t.Fatalf("valid servers refused: %v", p)
	}
	text, err := ToYAML(roles, store.RoleDefaults{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := FromYAML(text, nil)
	if err != nil || strings.Join(parsed.Roles[2].Servers, ",") != "db,web" {
		t.Fatalf("yaml round trip %+v %v", parsed.Roles, err)
	}
}

// TestMembersGetBrowser: every ready-made member role has the browser skill, coordinator and lead do not.
func TestMembersGetBrowser(t *testing.T) {
	for _, r := range append(Defaults(looks), Presets(looks)...) {
		if got := slices.Contains(r.Skills, "browser"); got != (r.Tier == Member) {
			t.Errorf("%s: browser skill %v", r.Role, got)
		}
	}
}

func TestDesignerPreset(t *testing.T) {
	p := Presets(looks)
	if len(p) == 0 || p[0].Role != "designer" || p[0].Title != "设计师" || strings.Join(p[0].Skills, ",") != "design,docs,browser" {
		t.Fatalf("presets %+v", p)
	}
	roles := append(Defaults(looks), p[0])
	known := map[string]bool{"design": true, "docs": true, "browser": true}
	if probs := Validate(roles, Context{Nodes: nodes(), Looks: looks, Skills: known}); len(probs) != 0 {
		t.Fatalf("designer preset invalid: %v", probs)
	}
	text, err := ToYAML(roles, store.RoleDefaults{}, nil)
	if err != nil || !strings.Contains(text, "skills:") {
		t.Fatalf("yaml %v %s", err, text)
	}
	parsed, err := FromYAML(text, nil)
	if err != nil || strings.Join(parsed.Roles[3].Skills, ",") != "design,docs,browser" {
		t.Fatalf("yaml round trip %+v %v", parsed.Roles, err)
	}
}

// TestTierRuntimes: the coordinator and the lead may run on every runtime (what one only holds
// them to as far as it can is a caveat in the web); a client that only sends runtime is checked the same way.
func TestTierRuntimes(t *testing.T) {
	cases := []struct {
		name, tier, runtime, want string
	}{
		{"lead codex", Lead, Codex, ""},
		{"lead antigravity", Lead, runtimes.Antigravity, ""},
		{"coordinator antigravity", Coordinator, runtimes.Antigravity, ""},
		{"coordinator codex", Coordinator, Codex, ""},
		{"lead unknown", Lead, "gpt", "roles[1].agents[0].runtime runtime 只能是 claude / codex / antigravity"},
	}
	for _, c := range cases {
		roles := Defaults(looks)
		i := slices.IndexFunc(roles, func(r store.Role) bool { return r.Tier == c.tier })
		roles[i].Runtime, roles[i].Agents, roles[i].NodeIDs = c.runtime, nil, []string{"n2"}
		Normalize(roles, looks)
		got := ""
		for _, p := range Validate(roles, Context{Nodes: nodes(), Looks: looks}) {
			got = strings.TrimSpace(got + " " + p.Path + " " + p.Message)
		}
		if got != c.want {
			t.Errorf("%s: problems %q, want %q", c.name, got, c.want)
		}
	}
}

// TestModelValidation: role.model is typed by hand for every tier: empty follows the project and
// the built-in default; otherwise only the format is checked (no list).
func TestModelValidation(t *testing.T) {
	member := func(model, runtime string) store.Role {
		return store.Role{Tier: Member, Role: "m", Runtime: runtime, Model: model, NodeIDs: []string{"n1"}}
	}
	cases := []struct {
		name string
		role store.Role
		want string // the problem message, "" = valid
	}{
		{"empty follows the defaults", member("", Claude), ""},
		{"any claude id", member("claude-sonnet-x", Claude), ""},
		{"any codex id", member("gpt-x", Codex), ""},
		{"bad format", member("a b", Claude), composer.ModelFormatProblem},
		{"lead model kept and checked", store.Role{Tier: Lead, Role: "lead", Model: "claude-lead-x"}, ""},
		{"lead bad format", store.Role{Tier: Lead, Role: "lead", Model: "bad model"}, composer.ModelFormatProblem},
		{"coordinator model kept", store.Role{Tier: Coordinator, Role: "coordinator", Model: "claude-coord-x"}, ""},
	}
	for _, c := range cases {
		roles := Defaults(looks)
		roles[0].Agents, roles[1].Agents = nil, nil // set through the legacy model field
		var at int
		switch c.role.Tier {
		case Coordinator:
			roles[0].Model, at = c.role.Model, 0
		case Lead:
			roles[1].Model, at = c.role.Model, 1
		default:
			roles, at = append(roles, c.role), len(roles)
		}
		Normalize(roles, looks)
		if roles[at].Model != strings.TrimSpace(c.role.Model) {
			t.Errorf("%s: model not kept: %q", c.name, roles[at].Model)
		}
		var msgs []string
		for _, p := range Validate(roles, Context{Nodes: nodes(), Looks: looks}) {
			if strings.HasSuffix(p.Path, ".model") {
				msgs = append(msgs, p.Message)
			}
		}
		if got := strings.Join(msgs, "; "); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestSeveralRuntimes: runtimes is the list (runtime its first entry), models keeps the further
// runtimes' models; a role may name Codex next to Claude even where no node isolates Codex (it
// then only runs Claude: a warning, not a problem); passthrough commands need every runtime to
// have slash commands; a lead may add Codex as any role.
func TestSeveralRuntimes(t *testing.T) {
	roles := Defaults(looks)
	roles[2].Runtimes = []string{Claude, Codex, Claude}
	roles[2].Models = map[string]string{Claude: "ignored", Codex: " gpt-x ", "gemini": "nope"}
	roles[2].NodeIDs = []string{"n1"}
	roles[1].Runtimes = []string{Claude, Codex}
	roles[1].Agents, roles[2].Agents = nil, nil // set through the legacy fields
	Normalize(roles, looks)
	dev := roles[2]
	if strings.Join(dev.Runtimes, ",") != "claude,codex" || dev.Runtime != Claude || len(dev.Models) != 1 || dev.Models[Codex] != "gpt-x" {
		t.Fatalf("normalized %v %s %v", dev.Runtimes, dev.Runtime, dev.Models)
	}
	if dev.ModelFor("", Codex) != "gpt-x" || dev.ModelFor("", Claude) != dev.Model {
		t.Fatalf("ModelFor %q %q", dev.ModelFor("", Codex), dev.ModelFor("", Claude))
	}
	got := Validate(roles, Context{Nodes: nodes(), Looks: looks})
	if len(got) != 0 { // the lead's Codex is fine too
		t.Fatalf("problems %v", got)
	}
	if w := Warnings([]store.Role{dev}, nodes()); len(w) != 1 || !strings.Contains(w[0].Message, "只会用其他 agent") {
		t.Fatalf("warnings %v", w)
	}
	dev.Commands = []store.CustomCommand{{Name: "ship", Mode: store.CommandPassthrough}}
	if p := commandProblems("r", &dev); len(p) != 1 || p[0].Path != "r.commands[0].mode" {
		t.Fatalf("passthrough on a role with Codex: %v", p)
	}
}

// TestRuntimeOnlyClients: a client that only sets runtime (or changes it next to the old
// single-entry list) gets that runtime.
func TestRuntimeOnlyClients(t *testing.T) {
	roles := []store.Role{{Tier: Member, Role: "a", Runtime: Codex}, {Tier: Member, Role: "b", Runtime: Codex, Runtimes: []string{Claude}},
		{Tier: Member, Role: "c", Runtime: Claude, Runtimes: []string{Codex, Claude}}}
	Normalize(roles, looks)
	if strings.Join(roles[0].Runtimes, ",") != "codex" || strings.Join(roles[1].Runtimes, ",") != "codex" ||
		strings.Join(roles[2].Runtimes, ",") != "codex,claude" || roles[2].Runtime != Codex {
		t.Fatalf("runtimes %v %v %v", roles[0].Runtimes, roles[1].Runtimes, roles[2].Runtimes)
	}
}

func TestYAMLSeveralRuntimes(t *testing.T) {
	text := "members:\n  - role: dev\n    types: [claude_code, codex]\n    model: claude-fable-5-2\n    models: {codex: gpt-x}\n"
	p, err := FromYAML(text, nil)
	if err != nil {
		t.Fatal(err)
	}
	Normalize(p.Roles, looks)
	r := p.Roles[0]
	if strings.Join(r.Runtimes, ",") != "claude,codex" || r.Model != "claude-fable-5-2" || r.Models[Codex] != "gpt-x" {
		t.Fatalf("from yaml %+v", r)
	}
	out, err := ToYAML(p.Roles, store.RoleDefaults{}, nil)
	if err != nil || !strings.Contains(out, "types:") || !strings.Contains(out, "- codex") || !strings.Contains(out, "codex: gpt-x") || strings.Contains(out, "type: claude_code") {
		t.Fatalf("to yaml %v:\n%s", err, out)
	}
}

// TestReviewerHelperPresets: the Team page offers a reviewer (writable since #153: a review runs
// tests and scratch files too) and a helper, after the designer; next to the default team they
// validate cleanly and survive a YAML round trip. The default team itself has neither.
func TestReviewerHelperPresets(t *testing.T) {
	p := Presets(looks)
	byRole := map[string]store.Role{}
	var order []string
	for _, r := range p {
		byRole[r.Role] = r
		order = append(order, r.Role)
	}
	if strings.Join(order, ",") != "designer,reviewer,helper" {
		t.Fatalf("preset order %v", order)
	}
	rev, help := byRole["reviewer"], byRole["helper"]
	if rev.Title != "审查员" || rev.Tier != Member || rev.ReadOnly == nil || *rev.ReadOnly ||
		rev.Look.Accessory != "headset" || !strings.Contains(rev.Instructions, "report_result") || strings.Contains(rev.Instructions, "complete_task") {
		t.Fatalf("reviewer preset %+v", rev)
	}
	if help.Title != "助手" || help.Tier != Member || help.ReadOnly == nil || *help.ReadOnly ||
		help.Look.Accessory != "cap" {
		t.Fatalf("helper preset %+v", help)
	}
	for _, r := range Defaults(looks) {
		if r.Role == "reviewer" || r.Role == "helper" {
			t.Fatalf("default team gained %s", r.Role)
		}
	}
	roles := append(Defaults(looks), p...)
	known := map[string]bool{"design": true, "docs": true, "browser": true}
	if probs := Validate(roles, Context{Nodes: nodes(), Looks: looks, Skills: known}); len(probs) != 0 {
		t.Fatalf("presets invalid: %v", probs)
	}
	text, err := ToYAML(roles, store.RoleDefaults{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := FromYAML(text, nil)
	if err != nil || len(parsed.Roles) != 6 || parsed.Roles[4].ReadOnly == nil || *parsed.Roles[4].ReadOnly {
		t.Fatalf("yaml round trip %+v %v", parsed.Roles, err)
	}
}

// TestBuiltinTools: builtin_tools defaults to all, its names are trimmed and kept once, allow with
// no tools is valid (only the platform's tools); a bad mode or an empty name is refused.
func TestBuiltinTools(t *testing.T) {
	b := normalizeBuiltin(store.BuiltinTools{Mode: store.BuiltinDeny, Tools: []string{" Bash", "Bash ", "WebFetch", " "}})
	if strings.Join(b.Tools, ",") != "Bash,WebFetch," {
		t.Fatalf("normalized %q", b.Tools)
	}
	if p := builtinProblems("r", b); len(p) != 1 || p[0].Path != "r.tools[2]" {
		t.Fatalf("empty name %+v", p)
	}
	if d := normalizeBuiltin(store.BuiltinTools{}); d.Mode != store.BuiltinAll || d.Tools == nil {
		t.Fatalf("default %+v", d)
	}
	if p := builtinProblems("r", store.BuiltinTools{Mode: store.BuiltinAllow, Tools: []string{}}); len(p) != 0 {
		t.Fatalf("allow with no tools %+v", p)
	}
	if p := builtinProblems("r", store.BuiltinTools{Mode: "some", Tools: []string{}}); len(p) != 1 || p[0].Path != "r.mode" {
		t.Fatalf("bad mode %+v", p)
	}
}

// TestYAMLLegacyGate: an older export's gate review / decision reads as read_only (the gate is
// gone, #119); ToYAML writes read_only and never a gate.
func TestYAMLLegacyGate(t *testing.T) {
	parsed, err := FromYAML("members:\n  - role: rev\n    gate: review\n  - role: pick\n    gate: decision\n    read_only: false\n  - role: dev\n", nil)
	if err != nil || len(parsed.Roles) != 3 {
		t.Fatalf("parse %+v %v", parsed.Roles, err)
	}
	Normalize(parsed.Roles, looks)
	for i, want := range []bool{true, true, false} {
		if r := parsed.Roles[i]; r.ReadOnly == nil || *r.ReadOnly != want {
			t.Fatalf("%s read_only %v, want %v", r.Role, r.ReadOnly, want)
		}
	}
	text, err := ToYAML(parsed.Roles, store.RoleDefaults{}, nil)
	if err != nil || strings.Contains(text, "gate") || strings.Count(text, "read_only: true") != 2 {
		t.Fatalf("yaml %v\n%s", err, text)
	}
}

// TestAnyTierConfigures (#125): every tier, read-only roles included, may set skills, MCP
// servers, servers, built-in tools, ask, read_only and platform_only; only the coordinator and
// the lead must stay (exactly one each).
func TestAnyTierConfigures(t *testing.T) {
	roles := append(Defaults(looks), store.Role{Tier: Member, Role: "rev", ReadOnly: ptr(true)})
	for i := range roles {
		r := &roles[i]
		r.Skills, r.McpServers, r.Servers = []string{"docs"}, []string{"fs"}, []string{"web"}
		r.BuiltinTools = store.BuiltinTools{Mode: store.BuiltinAllow, Tools: []string{"Read"}}
		r.PermissionMode = store.PermAsk
		r.ReadOnly, r.PlatformOnly = ptr(i%2 == 0), ptr(i%2 == 1)
	}
	Normalize(roles, looks)
	ctx := Context{Nodes: nodes(), Looks: looks, Skills: map[string]bool{"docs": true},
		McpServers: map[string]bool{"fs": false}, Servers: map[string]bool{"web": true}}
	if p := Validate(roles, ctx); len(p) != 0 {
		t.Fatalf("problems %v", p)
	}
	for i, r := range roles {
		if r.PermissionMode != store.PermAsk || *r.ReadOnly != (i%2 == 0) || *r.PlatformOnly != (i%2 == 1) {
			t.Errorf("%s: %+v", r.Role, r)
		}
	}
	for _, tier := range []string{Coordinator, Lead} {
		rest := slices.DeleteFunc(slices.Clone(roles), func(r store.Role) bool { return r.Tier == tier })
		if got := problemPaths(Validate(rest, ctx)); got != "roles" {
			t.Errorf("without %s: %q", tier, got)
		}
	}
}

// TestTierDefaults: the default coordinator is platform_only and the default lead read_only;
// Normalize leaves an omitted flag false whatever the tier; YAML omits a tier's default and an
// export without the flags keeps the tier's default.
func TestTierDefaults(t *testing.T) {
	roles := Defaults(looks)
	if !*roles[0].PlatformOnly || *roles[0].ReadOnly || !*roles[1].ReadOnly || *roles[1].PlatformOnly ||
		*roles[2].ReadOnly || *roles[2].PlatformOnly {
		t.Fatalf("defaults %+v", roles)
	}
	bare := []store.Role{{Tier: Coordinator, Role: "c"}, {Tier: Lead, Role: "l"}}
	Normalize(bare, looks)
	if *bare[0].PlatformOnly || *bare[1].ReadOnly {
		t.Fatalf("normalize filled tier flags %+v", bare)
	}
	text, err := ToYAML(roles, store.RoleDefaults{}, nil)
	if err != nil || strings.Contains(text, "read_only") || strings.Contains(text, "platform_only") {
		t.Fatalf("defaults in yaml %v:\n%s", err, text)
	}
	back, err := FromYAML(text, nil)
	if err != nil || !*back.Roles[0].PlatformOnly || !*back.Roles[1].ReadOnly || *back.Roles[2].ReadOnly {
		t.Fatalf("round trip %+v %v", back.Roles, err)
	}
	roles[0].PlatformOnly, roles[1].ReadOnly, roles[2].PlatformOnly = ptr(false), ptr(false), ptr(true)
	text, _ = ToYAML(roles, store.RoleDefaults{}, nil)
	back, err = FromYAML(text, nil)
	if err != nil || *back.Roles[0].PlatformOnly || *back.Roles[1].ReadOnly || !*back.Roles[2].PlatformOnly {
		t.Fatalf("changed flags lost:\n%s", text)
	}
}

// TestDefaultsSortByPosition: the default team is numbered as PUT /api/roles numbers a saved list
// (its position), so saving the defaults back unchanged does not change their sort.
func TestDefaultsSortByPosition(t *testing.T) {
	for i, r := range Defaults(DefaultLooks()) {
		if r.Sort != i {
			t.Errorf("%s sort %d, want %d", r.Role, r.Sort, i)
		}
	}
}
