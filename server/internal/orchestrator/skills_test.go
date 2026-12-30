package orchestrator

import (
	"context"
	"slices"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/skills"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

var designBundle = []protocol.SkillBundle{{Name: "design", Files: []protocol.SkillFile{{Path: "SKILL.md", Content: "# Design rules"}}}}

func TestApplySkillsClaude(t *testing.T) {
	o, err := buildOpen(open(t, emp("lead", "lead", store.Role{}), store.Node{Isolation: "sandbox"}))
	if err != nil {
		t.Fatal(err)
	}
	applySkills(&o, designBundle)
	if len(o.Skills) != 1 || !contains(o.Claude.Tools, "Skill") || !contains(o.Claude.AllowedTools, "Skill") {
		t.Fatalf("claude skills %+v tools %v allowed %v", o.Skills, o.Claude.Tools, o.Claude.AllowedTools)
	}
	if ok, bad := ToolsAllowed(emp("lead", "lead", store.Role{}), o.Claude.Tools, false); !ok {
		t.Fatalf("Skill must pass the read-only init check, refused %s", bad)
	}
}

func TestApplySkillsCodex(t *testing.T) {
	e := emp("member", "dev", store.Role{})
	e.Runtime = "codex"
	o, err := buildOpen(open(t, e, store.Node{Isolation: "agent_user"}))
	if err != nil {
		t.Fatal(err)
	}
	applySkills(&o, designBundle)
	if len(o.Skills) != 0 || !strings.Contains(*o.Codex.DeveloperInstructions, "# Design rules") ||
		!strings.HasPrefix(*o.Codex.DeveloperInstructions, "sys") {
		t.Fatalf("codex %+v", o.Codex)
	}
}

func TestAddSkillsSkipsCoordinatorAndEmpty(t *testing.T) {
	o := &Orchestrator{}
	coord := emp("coordinator", "coordinator", store.Role{Skills: []string{"design"}})
	open := protocol.SessionOpen{}
	// No database is touched for the coordinator or a role without skills.
	if err := o.addSkills(context.Background(), nil, "u1", coord, &open); err != nil || open.Skills != nil {
		t.Fatalf("coordinator got skills: %v %+v", err, open.Skills)
	}
	if err := o.addSkills(context.Background(), nil, "u1", emp("member", "dev", store.Role{}), &open); err != nil || open.Skills != nil {
		t.Fatalf("empty role got skills: %v", err)
	}
}

func TestApplySkillsAntigravity(t *testing.T) {
	e := emp("member", "dev", store.Role{})
	e.Runtime = "antigravity"
	o, err := buildOpen(open(t, e, store.Node{Isolation: "agent_user"}))
	if err != nil {
		t.Fatal(err)
	}
	applySkills(&o, designBundle)
	if len(o.Skills) != 0 || !strings.Contains(*o.Antigravity.SystemAppend, "# Design rules") ||
		!strings.HasPrefix(*o.Antigravity.SystemAppend, "sys") {
		t.Fatalf("antigravity %+v", o.Antigravity)
	}
}

// TestBrowserOnlyWithOne: a session without a browser gets neither the browser skill nor the
// browser's tools; with one, every tier and a run gets the tools, the observer does not.
func TestBrowserOnlyWithOne(t *testing.T) {
	names := []string{"docs", skills.Browser}
	without := sessionSkills(names, &protocol.SessionOpen{})
	with := sessionSkills(names, &protocol.SessionOpen{Browser: &protocol.SessionOpenBrowser{Enabled: true}})
	if !slices.Equal(without, []string{"docs"}) || !slices.Equal(with, names) {
		t.Fatalf("skills without %v, with %v", without, with)
	}
	for _, tool := range []string{protocol.ToolRequestBrowserHelp, protocol.ToolUseBrowser} {
		if protocol.Tools[tool].Requires != "browser" || !slices.Contains(soloTools, tool) || !slices.Contains(RunTools, tool) || slices.Contains(observerTools, tool) {
			t.Errorf("%s is offered to the wrong sessions", tool)
		}
	}
	tools, err := platformTools(emp("lead", "lead", store.Role{}))
	if err != nil || slices.ContainsFunc(tools, func(p protocol.PlatformToolSpec) bool { return p.Name == protocol.ToolUseBrowser }) {
		t.Fatalf("offered without a browser: %v", err)
	}
}
