package orchestrator

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestSessionContext (#157): the threshold is the role's, else the user's default, else none
// (nothing sent unless there is a focus); the focus is the role's.
func TestSessionContext(t *testing.T) {
	n := func(v int) *int { return &v }
	cases := []struct {
		name     string
		role     store.Role
		defaults store.RoleDefaults
		want     *int
		focus    string
		none     bool
	}{
		{"neither: runtime default", store.Role{}, store.RoleDefaults{}, nil, "", true},
		{"inherits the default", store.Role{}, store.RoleDefaults{CompactAtTokens: n(300000)}, n(300000), "", false},
		{"role overrides the default", store.Role{CompactAtTokens: n(500000)}, store.RoleDefaults{CompactAtTokens: n(300000)}, n(500000), "", false},
		{"role without a default", store.Role{CompactAtTokens: n(200000)}, store.RoleDefaults{}, n(200000), "", false},
		{"focus only", store.Role{CompactFocus: "keep"}, store.RoleDefaults{}, nil, "keep", false},
	}
	for _, c := range cases {
		got := sessionContext(c.role, c.defaults)
		if (got == nil) != c.none {
			t.Fatalf("%s: %+v", c.name, got)
		}
		if got == nil {
			continue
		}
		if (got.CompactAtTokens == nil) != (c.want == nil) || c.want != nil && *got.CompactAtTokens != *c.want {
			t.Errorf("%s: threshold %v", c.name, got.CompactAtTokens)
		}
		if focus := deref(got.Focus); focus != c.focus || got.LimitTokens != nil || got.InTaskPct != nil || got.WindowTokens != nil {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

// TestAgentEffort (#157): the role layer of the effort is the running agent's effort, else the
// role's; a project pick still wins over it for the coordinator and leads.
func TestAgentEffort(t *testing.T) {
	spec := store.Role{Effort: "low", Agents: []store.RoleAgent{
		{ID: "claude", Runtime: "claude", Enabled: true, Effort: "max"},
		{ID: "claude-2", Runtime: "claude", Enabled: true},
	}}
	cases := []struct {
		name, tier, agent string
		p                 store.Project
		want              string
	}{
		{"member on an agent with its effort", "member", "claude", store.Project{}, "max"},
		{"member on an agent without", "member", "claude-2", store.Project{}, "low"},
		{"lead: lead_pick wins", "lead", "claude", store.Project{LeadPick: store.AgentPick{Effort: "high"}}, "high"},
		{"lead without a pick", "lead", "claude", store.Project{}, "max"},
		{"coordinator without a pick", "coordinator", "claude-2", store.Project{}, "low"},
	}
	for _, c := range cases {
		e := emp(c.tier, c.tier, spec)
		e.AgentID = c.agent
		if got := effort(e, c.p); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
