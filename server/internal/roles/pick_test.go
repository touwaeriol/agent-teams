package roles

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestCheckPick (#151): the agent must be in the role (a runtime resolves to its id), the model
// run on it, and the effort be one its runtime takes as a role effort (Codex none, Antigravity up
// to xhigh); a lead may be auto, without a model.
func TestCheckPick(t *testing.T) {
	r := store.Role{Tier: Lead, Agents: []store.RoleAgent{{ID: "cl", Runtime: "claude", Enabled: true},
		{ID: "cx", Runtime: "codex", Enabled: true}, {ID: "ag", Runtime: "antigravity", Enabled: false}}}
	cases := []struct {
		pick  store.AgentPick
		auto  bool
		field string
	}{
		{store.AgentPick{Agent: "codex"}, false, ""},
		{store.AgentPick{Agent: "cl", Effort: "max"}, false, ""},
		{store.AgentPick{Agent: "ag", Effort: "xhigh"}, false, ""},
		{store.AgentPick{Agent: "ag", Effort: "max"}, false, "effort"},
		{store.AgentPick{Agent: "cx", Effort: "high"}, false, "effort"},
		{store.AgentPick{Agent: "cx", Model: "claude-sonnet-5-5"}, false, "model"},
		{store.AgentPick{Agent: "gone"}, false, "agent"},
		{store.AgentPick{}, false, "agent"},
		{store.AgentPick{Effort: "max"}, true, ""},
		{store.AgentPick{Model: "opus"}, true, "model"},
		{store.AgentPick{Agent: "cl", Effort: "huge"}, false, "effort"},
	}
	for _, c := range cases {
		got, bad := CheckPick(r, c.pick, c.auto)
		field := ""
		if bad != nil {
			field = bad.Field
		}
		if field != c.field {
			t.Errorf("%+v: problem %q, want %q", c.pick, field, c.field)
		}
		if c.pick.Agent == "codex" && got.Agent != "cx" {
			t.Errorf("runtime ref resolved to %q", got.Agent)
		}
	}
}
