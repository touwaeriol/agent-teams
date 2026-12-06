package orchestrator

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// go test ./internal/orchestrator -run TestAgentSpecFixtures -update rewrites the golden files.
var updateFixtures = flag.Bool("update", false, "rewrite protocol/testdata/agentspec")

const fixtureDir = "../../../protocol/testdata/agentspec"

// specCase is one employee setup of the golden fixtures.
type specCase struct {
	name    string
	runtime string
	tier    string
	spec    store.Role
	iso     string
	solo    bool   // a session's employee on a daemon with session controls
	mode    string // its session mode ('' = soloMode's default)
	effort  string // its session effort
	skills  bool
	mcp     bool
	memory  bool // shared folder + memory_files daemon
}

var (
	roTrue  = true
	roFalse = false
	turns   = 40
	member  = store.Role{PermissionMode: store.PermBypass, CanDelegate: true}
	askRole = store.Role{PermissionMode: store.PermAsk}
	review  = store.Role{PermissionMode: store.PermBypass, ReadOnly: &roTrue, DisallowedTools: []string{"WebFetch"}}
	tuned   = store.Role{PermissionMode: store.PermBypass, Effort: "high", MaxTurns: &turns,
		AllowedTools: []string{"Bash(make:*)"}, DisallowedTools: []string{"WebSearch"}}
	// Roles configured off their tier's default: a writing coordinator and lead, a platform-only member.
	writerCoordinator = store.Role{PermissionMode: store.PermBypass, PlatformOnly: &roFalse}
	writerLead        = store.Role{PermissionMode: store.PermBypass, ReadOnly: &roFalse}
	platformMember    = store.Role{PermissionMode: store.PermBypass, PlatformOnly: &roTrue}
)

func specCases() []specCase {
	allow := member
	allow.BuiltinTools = store.BuiltinTools{Mode: store.BuiltinAllow, Tools: []string{"Read", "Grep", "Bash"}}
	deny := member
	deny.BuiltinTools = store.BuiltinTools{Mode: store.BuiltinDeny, Tools: []string{"WebSearch", "WebFetch"}}
	codexDeny := member
	codexDeny.BuiltinTools = store.BuiltinTools{Mode: store.BuiltinDeny, Tools: []string{"web_search", "view_image"}}
	return []specCase{
		{name: "claude-coordinator", runtime: "claude", tier: "coordinator", iso: "agent_user"},
		{name: "claude-coordinator-memory", runtime: "claude", tier: "coordinator", iso: "agent_user", memory: true, spec: store.Role{DisallowedTools: []string{"Write"}}},
		{name: "claude-coordinator-skills-mcp", runtime: "claude", tier: "coordinator", iso: "agent_user", skills: true, mcp: true},
		{name: "claude-coordinator-writer", runtime: "claude", tier: "coordinator", spec: writerCoordinator, iso: "agent_user", memory: true},
		{name: "claude-lead", runtime: "claude", tier: "lead", iso: "sandbox"},
		{name: "claude-lead-memory-skills-mcp", runtime: "claude", tier: "lead", iso: "none", memory: true, skills: true, mcp: true},
		{name: "claude-lead-writer-skills-mcp", runtime: "claude", tier: "lead", spec: writerLead, iso: "agent_user", skills: true, mcp: true},
		{name: "claude-member-platform-only-mcp", runtime: "claude", tier: "member", spec: platformMember, iso: "agent_user", mcp: true},
		{name: "claude-member-bypass", runtime: "claude", tier: "member", spec: member, iso: "agent_user"},
		{name: "claude-member-bypass-sandbox-skills-mcp", runtime: "claude", tier: "member", spec: member, iso: "sandbox", skills: true, mcp: true},
		{name: "claude-member-ask", runtime: "claude", tier: "member", spec: askRole, iso: "agent_user"},
		{name: "claude-member-readonly-memory", runtime: "claude", tier: "member", spec: review, iso: "agent_user", memory: true},
		{name: "claude-member-tuned", runtime: "claude", tier: "member", spec: tuned, iso: "none"},
		{name: "claude-member-builtin-allow", runtime: "claude", tier: "member", spec: allow, iso: "agent_user"},
		{name: "claude-member-builtin-deny", runtime: "claude", tier: "member", spec: deny, iso: "agent_user"},
		{name: "claude-solo-auto", runtime: "claude", tier: "lead", spec: member, iso: "agent_user", solo: true, effort: "max"},
		{name: "claude-solo-plan", runtime: "claude", tier: "lead", spec: member, iso: "agent_user", solo: true, mode: "plan"},
		{name: "claude-solo-bypass-skills", runtime: "claude", tier: "lead", spec: member, iso: "agent_user", solo: true, mode: "bypassPermissions", skills: true},
		{name: "claude-solo-ask-role", runtime: "claude", tier: "lead", spec: askRole, iso: "sandbox", solo: true},
		{name: "codex-coordinator", runtime: "codex", tier: "coordinator", iso: "agent_user"},
		{name: "codex-coordinator-writer", runtime: "codex", tier: "coordinator", spec: writerCoordinator, iso: "agent_user"},
		{name: "codex-lead", runtime: "codex", tier: "lead", iso: "agent_user"},
		{name: "codex-lead-writer", runtime: "codex", tier: "lead", spec: writerLead, iso: "agent_user"},
		{name: "codex-member-bypass", runtime: "codex", tier: "member", spec: member, iso: "agent_user"},
		{name: "codex-member-ask-skills-mcp", runtime: "codex", tier: "member", spec: askRole, iso: "agent_user", skills: true, mcp: true},
		{name: "codex-member-readonly", runtime: "codex", tier: "member", spec: review, iso: "agent_user"},
		{name: "codex-member-builtin-deny", runtime: "codex", tier: "member", spec: codexDeny, iso: "agent_user"},
		{name: "codex-solo-auto", runtime: "codex", tier: "lead", spec: member, iso: "agent_user", solo: true, mode: "auto", effort: "high"},
		{name: "codex-solo-default", runtime: "codex", tier: "lead", spec: member, iso: "agent_user", solo: true, mode: "default"},
		{name: "codex-solo-readonly", runtime: "codex", tier: "lead", spec: review, iso: "agent_user", solo: true, mode: "auto", effort: "high"},
		{name: "codex-solo-bypass-skills", runtime: "codex", tier: "lead", spec: member, iso: "agent_user", solo: true, skills: true},
		{name: "antigravity-coordinator-memory", runtime: "antigravity", tier: "coordinator", iso: "agent_user", memory: true},
		{name: "antigravity-lead-skills", runtime: "antigravity", tier: "lead", iso: "agent_user", skills: true},
		{name: "antigravity-lead-writer", runtime: "antigravity", tier: "lead", spec: writerLead, iso: "agent_user"},
		{name: "antigravity-member-bypass-skills-mcp", runtime: "antigravity", tier: "member", spec: member, iso: "agent_user", skills: true, mcp: true},
		{name: "antigravity-member-ask", runtime: "antigravity", tier: "member", spec: askRole, iso: "agent_user"},
		{name: "antigravity-member-readonly", runtime: "antigravity", tier: "member", spec: review, iso: "agent_user"},
		{name: "antigravity-solo-default", runtime: "antigravity", tier: "lead", spec: member, iso: "agent_user", solo: true, mode: "default"},
		{name: "antigravity-solo-bypass", runtime: "antigravity", tier: "lead", spec: member, iso: "agent_user", solo: true, effort: "xhigh"},
	}
}

// withTierDefaults gives a case's role its tier's default (what the roles migration and
// defaultCoordinator / defaultLead set): the coordinator platform_only, a thread's lead read_only.
func withTierDefaults(spec store.Role, tier string) store.Role {
	if tier == "coordinator" && spec.PlatformOnly == nil {
		spec.PlatformOnly = &roTrue
	}
	if tier == "lead" && !spec.Solo && spec.ReadOnly == nil {
		spec.ReadOnly = &roTrue
	}
	return spec
}

func (c specCase) input(t *testing.T) sessionInput {
	spec := c.spec
	spec.Solo = c.solo
	e := emp(c.tier, map[string]string{"coordinator": "coordinator", "lead": "lead", "member": "dev"}[c.tier], spec)
	e.Runtime, e.SessionMode, e.SessionEffort = c.runtime, c.mode, c.effort
	in := open(t, e, store.Node{Isolation: c.iso})
	in.project = store.Project{ThreadEffort: "medium"}
	in.controls = c.solo
	if e.Tier != "coordinator" {
		in.protRefs = []string{"develop", "thread/3-x"}
	}
	return in
}

var (
	fixtureSkills = []protocol.SkillBundle{{Name: "review", Files: []protocol.SkillFile{{Path: "SKILL.md", Content: "---\nname: review\ndescription: Review a diff\n---\nRead the diff first."}}}}
	fixtureURL    = "https://wiki.example.com/mcp"
	fixtureCmd    = "pg-mcp"
)

// fixtureMcp is what mcpservers.ForSession gives: reading servers only for read-only sessions.
func fixtureMcp(readOnlySession bool) map[string]protocol.McpServer {
	out := map[string]protocol.McpServer{"wiki": {Type: protocol.McpServerTypeHttp, URL: &fixtureURL, ReadOnly: &roTrue}}
	if !readOnlySession {
		out["pg"] = protocol.McpServer{Type: protocol.McpServerTypeStdio, Command: &fixtureCmd}
	}
	return out
}

// render runs what queueOpen does to session.open without a database: buildOpen, the memory
// file grant, the skills and the MCP servers (agentOpen is left to the caller).
func (c specCase) render(t *testing.T, agentSpec bool) protocol.SessionOpen {
	t.Helper()
	in := c.input(t)
	in.agentSpec = agentSpec
	o, err := buildOpen(in)
	if err != nil {
		t.Fatal(err)
	}
	if c.memory {
		allowMemoryFiles(in.emp, o.Claude)
		agentMemoryFiles(in.emp, o.Agent)
	}
	if c.skills {
		applySkills(&o, fixtureSkills)
	}
	if c.mcp {
		applyMcpServers(&o, fixtureMcp(readOnly(in.emp)), !Writer(in.emp))
	}
	return o
}

type fixtureLegacy struct {
	Claude      *protocol.ClaudeSessionOptions      `json:"claude,omitempty"`
	Codex       *protocol.CodexSessionOptions       `json:"codex,omitempty"`
	Antigravity *protocol.AntigravitySessionOptions `json:"antigravity,omitempty"`
}

type fixtureTop struct {
	Runtime    protocol.Runtime              `json:"runtime"`
	Employee   protocol.EmployeeRef          `json:"employee"`
	Skills     []protocol.SkillBundle        `json:"skills,omitempty"`
	McpServers map[string]protocol.McpServer `json:"mcp_servers,omitempty"`
	Env        protocol.SessionOpenEnv       `json:"env"`
}

type fixture struct {
	Agent  *protocol.AgentSpec `json:"agent"`
	Legacy fixtureLegacy       `json:"legacy"`
	Top    fixtureTop          `json:"top"`
}

// fixtureOf pairs the AgentSpec a daemon with agent_spec gets (with the top-level fields it
// sees) against the legacy block an older daemon gets for the same employee.
func fixtureOf(t *testing.T, c specCase) []byte {
	t.Helper()
	legacy := c.render(t, false)
	o := c.render(t, true)
	agentOpen(&o)
	f := fixture{Agent: o.Agent, Legacy: fixtureLegacy{Claude: legacy.Claude, Codex: legacy.Codex, Antigravity: legacy.Antigravity},
		Top: fixtureTop{Runtime: o.Runtime, Employee: o.Employee, Skills: o.Skills, McpServers: o.McpServers, Env: o.Env}}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

// TestAgentSpecFixtures keeps protocol/testdata/agentspec in step with the server: the daemon's
// translator is tested against these files (translator(agent, top) = legacy, but for the
// intended changes in the README).
func TestAgentSpecFixtures(t *testing.T) {
	want := map[string]bool{"README.md": true}
	for _, c := range specCases() {
		name := c.name + ".json"
		want[name] = true
		got := fixtureOf(t, c)
		path := filepath.Join(fixtureDir, name)
		if *updateFixtures {
			if err := os.WriteFile(path, got, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		cur, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(cur, got) {
			t.Errorf("%s is stale (go test ./internal/orchestrator -run TestAgentSpecFixtures -update): %v", name, err)
		}
	}
	entries, err := os.ReadDir(fixtureDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !want[e.Name()] {
			t.Errorf("%s is no fixture case any more", e.Name())
		}
	}
	if !want["README.md"] || len(specCases()) < 20 {
		t.Fatal("too few cases")
	}
}

// TestAgentSpecSplit: a daemon without agent_spec gets exactly what it got before (the legacy
// block is the same whether or not the AgentSpec is built, and no agent); one with it gets only
// the agent, the skills as bundles for every runtime and no skill text anywhere.
func TestAgentSpecSplit(t *testing.T) {
	for _, c := range specCases() {
		old := c.render(t, false)
		withAgent := c.render(t, true)
		if old.Agent != nil || (old.Claude == nil && old.Codex == nil && old.Antigravity == nil) {
			t.Fatalf("%s: old daemon %+v", c.name, old)
		}
		if withAgent.Agent == nil {
			t.Fatalf("%s: no agent", c.name)
		}
		withAgent.Agent = nil
		if c.skills && old.Claude == nil {
			withAgent.Skills = nil // the legacy path inlines them instead
		}
		a, _ := json.Marshal(old)
		b, _ := json.Marshal(withAgent)
		if !bytes.Equal(a, b) {
			t.Fatalf("%s: legacy block changed by the agent path\n%s\n%s", c.name, a, b)
		}

		o := c.render(t, true)
		agentOpen(&o)
		raw, _ := json.Marshal(o)
		if o.Claude != nil || o.Codex != nil || o.Antigravity != nil || strings.Contains(string(raw), "# Skills") ||
			strings.Contains(o.Agent.Instructions, "Read the diff first") {
			t.Fatalf("%s: agent open %s", c.name, raw)
		}
		if c.skills && len(o.Skills) != 1 {
			t.Fatalf("%s: skills %+v", c.name, o.Skills)
		}
		var back protocol.AgentSpec
		if err := json.Unmarshal(mustJSON(t, o.Agent), &back); err != nil {
			t.Fatalf("%s: agent does not validate: %v", c.name, err)
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestAgentSpecFields checks the decisions the AgentSpec states for each kind of employee.
func TestAgentSpecFields(t *testing.T) {
	byName := map[string]protocol.AgentSpec{}
	for _, c := range specCases() {
		o := c.render(t, true)
		byName[c.name] = *o.Agent
	}
	coord := byName["claude-coordinator-memory"]
	if coord.Profile != "coordinator" || coord.Permission != "ask" || coord.DenyNonPlatformTools == nil || coord.MemoryFiles == nil ||
		coord.Effort != nil || coord.ProtectedRefs != nil || coord.Mode != "default" {
		t.Fatalf("coordinator %+v", coord)
	}
	lead := byName["claude-lead"]
	if lead.Profile != "read_only" || lead.BashPolicy == nil || lead.Sandbox == nil || !lead.Sandbox.Enabled || lead.MemoryFiles != nil ||
		len(lead.ProtectedRefs) != 2 || *lead.Effort != "medium" || lead.WritableRoots != nil {
		t.Fatalf("lead %+v", lead)
	}
	if s := byName["claude-lead-memory-skills-mcp"]; s.Sandbox.Enabled || s.MemoryFiles == nil || slices.Contains(s.AllowedTools, "Skill") {
		t.Fatalf("lead on a plain node %+v", s)
	}
	dev := byName["claude-member-bypass-sandbox-skills-mcp"]
	if dev.Profile != "writer" || dev.Permission != "bypass" || dev.Mode != "bypassPermissions" || dev.Sandbox == nil ||
		len(dev.WritableRoots) != 2 || dev.Network == nil || dev.BuiltinTools.Mode != "all" || dev.Solo != nil ||
		strings.Join(dev.AllowedTools, ",") != "Bash(pnpm add:*)" {
		t.Fatalf("member %+v", dev)
	}
	if ask := byName["claude-member-ask"]; ask.Permission != "ask" || ask.Mode != "default" || ask.Sandbox != nil {
		t.Fatalf("ask member %+v", ask)
	}
	tuned := byName["claude-member-tuned"]
	if *tuned.Effort != "medium" || *tuned.MaxTurns != 40 || strings.Join(tuned.AllowedTools, ",") != "Bash(make:*),Bash(pnpm add:*)" ||
		strings.Join(tuned.DisallowedTools, ",") != "WebSearch" {
		t.Fatalf("tuned %+v", tuned)
	}
	if b := byName["claude-member-builtin-allow"].BuiltinTools; b.Mode != "allow" || strings.Join(b.Tools, ",") != "Read,Grep,Bash" {
		t.Fatalf("builtin allow %+v", b)
	}
	solo := byName["claude-solo-auto"]
	if solo.Mode != "auto" || solo.Solo == nil || solo.Permission != "bypass" || *solo.Effort != "max" {
		t.Fatalf("solo %+v", solo)
	}
	if s := byName["claude-solo-ask-role"]; s.Mode != "auto" || s.Permission != "ask" {
		t.Fatalf("solo ask role %+v", s)
	}
	if s := byName["codex-solo-auto"]; s.Mode != "auto" || *s.Effort != "high" {
		t.Fatalf("codex solo %+v", s)
	}
	if s := byName["codex-member-bypass"]; s.Effort != nil || s.MaxTurns != nil || s.Mode != "bypassPermissions" {
		t.Fatalf("codex member %+v", s)
	}
	if s := byName["codex-solo-readonly"]; s.Profile != "read_only" || s.Effort != nil || s.Solo != nil || s.Mode != "default" {
		t.Fatalf("read-only codex solo %+v", s)
	}
	if s := byName["codex-solo-bypass-skills"]; s.Mode != "bypassPermissions" || s.Solo == nil {
		t.Fatalf("codex solo bypass %+v", s)
	}
	// Antigravity (thought_level) takes Claude's layers: the session's pick, the project's, the role's.
	if s := byName["antigravity-solo-default"]; s.Mode != "default" || s.Effort == nil || *s.Effort != "medium" {
		t.Fatalf("antigravity solo %+v", s)
	}
	if s := byName["antigravity-solo-bypass"]; s.Effort == nil || *s.Effort != "xhigh" {
		t.Fatalf("antigravity solo pick %+v", s)
	}
	if s := byName["antigravity-member-readonly"]; s.Profile != "read_only" || s.Effort == nil || *s.Effort != "medium" {
		t.Fatalf("antigravity read-only %+v", s)
	}
	// A role or snapshot from before #96 (no builtin_tools) is all.
	e := emp("member", "dev", store.Role{})
	if a := buildAgentSpec(sessionInput{emp: e, project: store.Project{}}); a.BuiltinTools.Mode != "all" || a.BuiltinTools.Tools == nil {
		t.Fatalf("old snapshot %+v", a.BuiltinTools)
	}
}

// TestAgentSpecTaskModel: the AgentSpec of a member runs the model its current task binds (#93),
// ahead of the session's pick and the project's, when the runtime can run it.
func TestAgentSpecTaskModel(t *testing.T) {
	e := emp("member", "dev", member)
	e.Model = "picked"
	p := store.Project{ThreadModel: "claude-project"}
	e.Bound = core.TaskBinding{Model: "claude-sonnet-5-5"}
	if a := buildAgentSpec(sessionInput{emp: e, project: p}); a.Model != "claude-sonnet-5-5" {
		t.Fatalf("task model: %q", a.Model)
	}
	e.Bound = core.TaskBinding{Model: "gpt-5.5"} // another runtime's model is skipped
	if a := buildAgentSpec(sessionInput{emp: e, project: p}); a.Model != "picked" {
		t.Fatalf("foreign task model: %q", a.Model)
	}
}
