package roles

import (
	"reflect"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func agentRole(agents ...store.RoleAgent) store.Role {
	return agentRoleKey("dev", agents...)
}

func agentRoleKey(key string, agents ...store.RoleAgent) store.Role {
	return store.Role{Tier: Member, Role: key, Agents: agents}
}

// TestNormalizeAgentsDerivesLegacy: ids are kept or given (runtime, runtime-2…), the legacy fields
// come from the enabled agents (node_ids the union, [] when one may run anywhere).
func TestNormalizeAgentsDerivesLegacy(t *testing.T) {
	r := agentRole(
		store.RoleAgent{Runtime: Claude, Model: " opus ", NodeIDs: []string{"n1", "n1"}, Enabled: true},
		store.RoleAgent{ID: "mine", Runtime: Claude, Model: "sonnet", NodeIDs: []string{"n2"}, Enabled: true},
		store.RoleAgent{ID: "mine", Runtime: Codex, Model: "gpt-x", NodeIDs: []string{"n3"}, Enabled: true},
		store.RoleAgent{Runtime: "antigravity", NodeIDs: []string{"n9"}, Enabled: false},
	)
	roles := []store.Role{r}
	Normalize(roles, looks)
	r = roles[0]
	var ids []string
	for _, a := range r.Agents {
		ids = append(ids, a.ID)
	}
	if strings.Join(ids, ",") != "claude,mine,codex,antigravity" || r.Agents[0].Model != "opus" || len(r.Agents[0].NodeIDs) != 1 {
		t.Fatalf("agents %+v", r.Agents)
	}
	if r.Runtime != Claude || r.Model != "opus" || strings.Join(r.Runtimes, ",") != "claude,codex" ||
		!reflect.DeepEqual(r.Models, map[string]string{Codex: "gpt-x"}) || strings.Join(r.NodeIDs, ",") != "n1,n2,n3" {
		t.Fatalf("legacy %s %s %v %v %v", r.Runtime, r.Model, r.Runtimes, r.Models, r.NodeIDs)
	}
	roles[0].Agents[2].NodeIDs = nil // one agent on any node: node_ids []
	Normalize(roles, looks)
	if len(roles[0].NodeIDs) != 0 || roles[0].NodeIDs == nil {
		t.Fatalf("any node %v", roles[0].NodeIDs)
	}
	if a, ok := roles[0].Agent("mine", Claude); !ok || a.Model != "sonnet" {
		t.Fatalf("agent by id %+v", a)
	}
	if a, ok := roles[0].Agent("gone", Claude); !ok || a.ID != "claude" {
		t.Fatalf("agent fallback %+v", a)
	}
	if _, ok := roles[0].Agent("antigravity", "antigravity"); ok {
		t.Fatal("disabled agent resolved")
	}
}

// TestNormalizeAgentsFromLegacy: a role without agents gets one per runtime (the migration's rule).
func TestNormalizeAgentsFromLegacy(t *testing.T) {
	roles := []store.Role{{Tier: Member, Role: "dev", Runtime: Claude, Runtimes: []string{Claude, Codex}, Model: "opus",
		Models: map[string]string{Codex: "gpt-x"}, NodeIDs: []string{"n2", "n2"}}}
	Normalize(roles, looks)
	want := []store.RoleAgent{{ID: Claude, Runtime: Claude, Model: "opus", NodeIDs: []string{"n2"}, Enabled: true},
		{ID: Codex, Runtime: Codex, Model: "gpt-x", NodeIDs: []string{"n2"}, Enabled: true}}
	if !reflect.DeepEqual(roles[0].Agents, want) {
		t.Fatalf("agents %+v", roles[0].Agents)
	}
	// A snapshot from before agents reads the same through AgentList.
	old := store.Role{Runtime: Claude, Runtimes: []string{Claude, Codex}, Model: "opus", Models: map[string]string{Codex: "gpt-x"}, NodeIDs: []string{"n2"}}
	if !reflect.DeepEqual(old.AgentList(), want) || old.ModelFor("", Codex) != "gpt-x" {
		t.Fatalf("AgentList %+v", old.AgentList())
	}
}

// TestLegacyEdit: an old client editing runtime on a saved role rebuilds the agents; a client
// editing agents keeps them whatever legacy fields it sends.
func TestLegacyEdit(t *testing.T) {
	saved := Defaults(looks)[2]
	in := saved
	in.Runtime, in.Runtimes = Codex, nil
	if got := LegacyEdit(in, saved); got.Agents != nil {
		t.Fatalf("legacy edit kept agents %+v", got.Agents)
	}
	in = saved
	in.Agents = []store.RoleAgent{{ID: Claude, Runtime: Claude, Model: "sonnet", Enabled: true}}
	if got := LegacyEdit(in, saved); len(got.Agents) != 1 || got.Agents[0].Model != "sonnet" {
		t.Fatalf("agent edit lost %+v", got.Agents)
	}
	in = saved
	in.Models = nil // omitted by the JSON of an unchanged role
	if got := LegacyEdit(in, saved); got.Agents == nil {
		t.Fatal("unchanged role lost its agents")
	}
}

// TestAgentValidation: problems name the agent (roles[i].agents[j].field); every tier may pick every
// runtime (the lead's Codex agent passes); at least one enabled agent; isolation only refuses when no enabled agent is placeable.
func TestAgentValidation(t *testing.T) {
	roles := Defaults(looks)
	roles[1].Agents = append(roles[1].Agents, store.RoleAgent{Runtime: Codex, Enabled: false})
	roles = append(roles,
		agentRoleKey("dev2", store.RoleAgent{Runtime: Claude, Model: "a b", Enabled: true}, store.RoleAgent{Runtime: "gpt", NodeIDs: []string{"ghost"}, Enabled: true}),
		store.Role{Tier: Member, Role: "off", Agents: []store.RoleAgent{{Runtime: Claude}}},
		store.Role{Tier: Member, Role: "cx", Agents: []store.RoleAgent{{Runtime: Codex, NodeIDs: []string{"n1"}, Enabled: true}}},
		store.Role{Tier: Member, Role: "mix", Agents: []store.RoleAgent{{Runtime: Codex, NodeIDs: []string{"n1"}, Enabled: true},
			{Runtime: Claude, NodeIDs: []string{"n1"}, Enabled: true}}},
	)
	Normalize(roles, looks)
	got := problemPaths(Validate(roles, Context{Nodes: nodes(), Looks: looks}))
	want := "roles[3].agents[0].model roles[3].agents[1].runtime roles[3].agents[1].node_ids roles[4].agents roles[5].agents[0].node_ids"
	if got != want {
		t.Fatalf("problems\n got %s\nwant %s", got, want)
	}
	if w := Warnings(roles[6:], nodes()); len(w) != 1 || !strings.Contains(w[0].Message, "只会用其他 agent") {
		t.Fatalf("warnings %v", w)
	}
}

// TestNewAgentNeedsRunnableNode: a new agent (new role, new id, or a saved one with another runtime
// or other nodes) needs a candidate node that can run it; a saved, unchanged one does not.
func TestNewAgentNeedsRunnableNode(t *testing.T) {
	saved := agentRoleKey("qa", store.RoleAgent{ID: "claude", Runtime: Claude, NodeIDs: []string{"n3"}, Enabled: true})
	saved.ID = "r1"
	canRun := func(id, rt string) bool { return id == "n2" && rt == Claude } // n1 and n3 offline, n2 runs Claude only
	cases := []struct {
		name  string
		role  store.Role
		saved bool
		want  string
	}{
		{"new role, any node", agentRoleKey("qa", store.RoleAgent{Runtime: Claude, Enabled: true}), false, ""},
		{"new role, offline node", agentRoleKey("qa", store.RoleAgent{Runtime: Claude, NodeIDs: []string{"n1"}, Enabled: true}), false, "roles[3].agents[0].runtime"},
		{"new role, no node runs codex", agentRoleKey("qa", store.RoleAgent{Runtime: Codex, Enabled: true}), false, "roles[3].agents[0].runtime"},
		{"saved agent, node offline", saved, true, ""},
		{"saved agent moved to another runtime", agentRoleKey("qa", store.RoleAgent{ID: "claude", Runtime: Codex, NodeIDs: []string{"n3"}, Enabled: true}), true, "roles[3].agents[0].runtime"},
		{"saved agent with other nodes", agentRoleKey("qa", store.RoleAgent{ID: "claude", Runtime: Claude, NodeIDs: []string{"n3", "n1"}, Enabled: true}), true, "roles[3].agents[0].runtime"},
		{"new agent next to a saved one", agentRoleKey("qa", saved.Agents[0], store.RoleAgent{ID: "x", Runtime: Claude, NodeIDs: []string{"n1"}, Enabled: true}), true, "roles[3].agents[1].runtime"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			roles := append(Defaults(looks), tc.role)
			c := Context{Nodes: nodes(), Looks: looks, CanRun: canRun}
			if tc.saved {
				roles[3].ID = "r1"
				c.Saved = map[string]store.Role{"r1": saved}
			}
			Normalize(roles, looks)
			if got := problemPaths(Validate(roles, c)); got != tc.want {
				t.Fatalf("problems %q, want %q", got, tc.want)
			}
		})
	}
}

// TestAgentWarnings: deleted nodes are reported per enabled agent.
func TestAgentWarnings(t *testing.T) {
	r := agentRole(store.RoleAgent{ID: "a", Runtime: Claude, Model: "opus", NodeIDs: []string{"gone"}, Enabled: true},
		store.RoleAgent{ID: "b", Runtime: Claude, NodeIDs: []string{"n1"}, Enabled: true},
		store.RoleAgent{ID: "c", Runtime: Claude, NodeIDs: []string{"gone"}})
	w := Warnings([]store.Role{r}, nodes())
	if len(w) != 1 || !strings.Contains(w[0].Message, "Claude Code（opus）") || !strings.Contains(w[0].Message, "候选节点已删除") {
		t.Fatalf("warnings %v", w)
	}
}

// TestYAMLAgents: agents round-trip (custom ids, disabled entries, nodes by name); single-runtime
// roles keep the old format; the old types/models format still imports.
func TestYAMLAgents(t *testing.T) {
	roles := append(Defaults(looks), agentRoleKey("dev2",
		store.RoleAgent{Runtime: Claude, Model: "opus", NodeIDs: []string{"n1"}, Enabled: true},
		store.RoleAgent{ID: "fast", Runtime: Claude, Model: "sonnet", NodeIDs: []string{"n2"}, Enabled: true},
		store.RoleAgent{Runtime: Codex, Enabled: false},
	))
	Normalize(roles, looks)
	names := map[string]string{"n1": "rc-erio", "n2": "cvp"}
	text, err := ToYAML(roles, store.RoleDefaults{}, names)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(text, "agents:") != 1 || !strings.Contains(text, "id: fast") || !strings.Contains(text, "enabled: false") {
		t.Fatalf("yaml\n%s", text)
	}
	parsed, err := FromYAML(text, map[string]string{"rc-erio": "n1", "cvp": "n2"})
	if err != nil {
		t.Fatal(err)
	}
	Normalize(parsed.Roles, looks)
	for i := range roles {
		if !reflect.DeepEqual(parsed.Roles[i].Agents, roles[i].Agents) || parsed.Roles[i].Runtime != roles[i].Runtime ||
			strings.Join(parsed.Roles[i].NodeIDs, ",") != strings.Join(roles[i].NodeIDs, ",") {
			t.Fatalf("round trip %d\n got %+v\nwant %+v", i, parsed.Roles[i].Agents, roles[i].Agents)
		}
	}
	again, err := ToYAML(parsed.Roles, store.RoleDefaults{}, names)
	if err != nil || again != text {
		t.Fatalf("second export differs %v\n%s", err, again)
	}
	old := "members:\n  - role: dev\n    types: [claude_code, codex]\n    model: opus\n    models: {codex: gpt-x}\n    nodes: [cvp]\n"
	p, err := FromYAML(old, map[string]string{"cvp": "n2"})
	if err != nil {
		t.Fatal(err)
	}
	Normalize(p.Roles, looks)
	if a := p.Roles[0].Agents; len(a) != 2 || a[1].Runtime != Codex || a[1].Model != "gpt-x" || a[1].NodeIDs[0] != "n2" {
		t.Fatalf("old format %+v", a)
	}
}
