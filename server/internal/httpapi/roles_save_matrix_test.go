package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The Team page saves the whole set with PUT /api/roles. These tests lock what it may send: every
// edit it offers on the coordinator, the lead and members saves and reads back as sent, an
// unchanged GET body saves unchanged, and invalid input is 422 with field paths roles[i].… so the
// page can put each error on its role's card.

// roleTeam is a user with the default team plus the reviewer preset (coordinator, lead, dev,
// reviewer), an MCP server "fs", a remote server "web" and a node "box" that isolates (Codex and
// Antigravity need one).
type roleTeam struct {
	c     *client
	node  string
	roles []store.Role
}

func newRoleTeam(t *testing.T, h *harness, email string) roleTeam {
	t.Helper()
	c, _ := h.signUp(email)
	c.must(201, "POST", "/api/mcp-servers", map[string]any{"name": "fs", "transport": "http", "url": "https://mcp.example.com"}, nil)
	c.must(201, "POST", "/api/servers", passwordServer("web", "203.0.113.10", 22, "x"), nil)
	var n createdNode
	c.must(201, "POST", "/api/nodes", map[string]string{"name": "box"}, &n)
	if _, err := store.Exec(context.Background(), h.db.Pool, `UPDATE at_nodes SET isolation = 'agent_user' WHERE id = $1`, n.Node.ID); err != nil {
		t.Fatal(err)
	}
	h.nodes.online[n.Node.ID] = true
	var body RolesBody
	c.must(200, "GET", "/api/roles", nil, &body)
	var presets struct{ Roles []store.Role }
	c.must(200, "GET", "/api/roles/presets", nil, &presets)
	i := slices.IndexFunc(presets.Roles, func(r store.Role) bool { return r.Role == "reviewer" })
	c.must(200, "PUT", "/api/roles", map[string]any{"roles": append(body.Roles, presets.Roles[i])}, &body)
	if got := roleKeys(body.Roles); !slices.Equal(got, []string{"coordinator", "lead", "dev", "reviewer"}) {
		t.Fatalf("team %v", got)
	}
	return roleTeam{c: c, node: n.Node.ID, roles: body.Roles}
}

func roleKeys(list []store.Role) []string {
	out := make([]string, len(list))
	for i, r := range list {
		out[i] = r.Role
	}
	return out
}

// deepCopy round-trips v through JSON, the way the page's draft is a copy of the GET body.
func deepCopy[T any](t *testing.T, v T) T {
	t.Helper()
	var out T
	b, _ := json.Marshal(v)
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func jsonEqual(t *testing.T, a, b any) bool {
	t.Helper()
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

// getRolesRaw is GET /api/roles' roles as the page holds them (plain JSON objects).
func getRolesRaw(t *testing.T, c *client) []map[string]any {
	t.Helper()
	var raw struct {
		Roles []map[string]any `json:"roles"`
	}
	c.must(200, "GET", "/api/roles", nil, &raw)
	return raw.Roles
}

func ip(v int) *int { return &v }

// TestSaveRolesEditMatrix: each edit the Team page offers saves, reads back as sent from GET, and
// saving the read-back body again changes nothing (no field drifts between GET and PUT).
func TestSaveRolesEditMatrix(t *testing.T) {
	h := newHarness(t)
	type ctx struct {
		node string
		base []store.Role
	}
	cases := []struct {
		name  string
		edit  func(c ctx, r []store.Role) []store.Role
		check func(t *testing.T, c ctx, got []store.Role)
	}{
		{"texts and effort on every tier", func(_ ctx, r []store.Role) []store.Role {
			for i := range r {
				r[i].Title, r[i].Description = fmt.Sprintf("标题%d", i), fmt.Sprintf("说明 %d\n第二行", i)
				r[i].Instructions, r[i].Effort = fmt.Sprintf("你是第 %d 个岗位。", i), []string{"low", "medium", "high", "max"}[i]
			}
			return r
		}, func(t *testing.T, _ ctx, got []store.Role) {
			for i, r := range got {
				if r.Title != fmt.Sprintf("标题%d", i) || r.Description != fmt.Sprintf("说明 %d\n第二行", i) ||
					r.Instructions != fmt.Sprintf("你是第 %d 个岗位。", i) || r.Effort != []string{"low", "medium", "high", "max"}[i] {
					t.Errorf("%s: %+v", r.Role, r)
				}
			}
		}},
		{"max_turns positive and null", func(_ ctx, r []store.Role) []store.Role {
			r[0].MaxTurns, r[1].MaxTurns, r[2].MaxTurns, r[3].MaxTurns = ip(1), ip(50), nil, ip(500)
			return r
		}, func(t *testing.T, _ ctx, got []store.Role) {
			want := []*int{ip(1), ip(50), nil, ip(500)}
			for i, r := range got {
				if !reflect.DeepEqual(r.MaxTurns, want[i]) {
					t.Errorf("%s max_turns %v", r.Role, r.MaxTurns)
				}
			}
		}},
		{"compact_at_tokens at the bounds, off the grid and null (inherit)", func(_ ctx, r []store.Role) []store.Role {
			r[0].CompactAtTokens, r[1].CompactAtTokens, r[2].CompactAtTokens, r[3].CompactAtTokens = ip(100000), ip(10000000), ip(256001), nil
			r[2].CompactFocus, r[1].CompactFocus = "保留分支名", "保留讨论串进度"
			return r
		}, func(t *testing.T, _ ctx, got []store.Role) {
			want := []*int{ip(100000), ip(10000000), ip(256001), nil}
			for i, r := range got {
				if !reflect.DeepEqual(r.CompactAtTokens, want[i]) {
					t.Errorf("%s compact_at_tokens %v", r.Role, r.CompactAtTokens)
				}
			}
			if got[2].CompactFocus != "保留分支名" || got[1].CompactFocus != "保留讨论串进度" {
				t.Errorf("focus %q %q", got[2].CompactFocus, got[1].CompactFocus)
			}
		}},
		{"agent effort per agent, empty inherits the role's", func(c ctx, r []store.Role) []store.Role {
			r[2].Effort = "medium"
			r[2].Agents = []store.RoleAgent{
				{ID: "claude", Runtime: "claude", NodeIDs: []string{}, Enabled: true, Effort: "max"},
				{ID: "claude-2", Runtime: "claude", Model: "claude-sonnet-5-5", NodeIDs: []string{}, Enabled: true},
				{ID: "antigravity", Runtime: "antigravity", NodeIDs: []string{c.node}, Enabled: true, Effort: " xhigh "},
			}
			return r
		}, func(t *testing.T, _ ctx, got []store.Role) {
			d := got[2]
			if d.Effort != "medium" || len(d.Agents) != 3 || d.Agents[0].Effort != "max" || d.Agents[1].Effort != "" || d.Agents[2].Effort != "xhigh" {
				t.Errorf("efforts %+v", d.Agents)
			}
		}},
		{"agents: runtimes, models, nodes, several and one off", func(c ctx, r []store.Role) []store.Role {
			r[0].Agents = []store.RoleAgent{{ID: "antigravity", Runtime: "antigravity", Model: "gemini-3-pro", NodeIDs: []string{}, Enabled: true}}
			r[1].Agents = []store.RoleAgent{{ID: "codex", Runtime: "codex", Model: "gpt-5.1-codex", NodeIDs: []string{c.node}, Enabled: true}}
			r[2].Agents = []store.RoleAgent{
				{ID: "claude", Runtime: "claude", Model: "claude-opus-5-5", NodeIDs: []string{}, Enabled: true},
				{ID: "codex", Runtime: "codex", Model: "", NodeIDs: []string{c.node}, Enabled: true},
				{ID: "claude-2", Runtime: "claude", Model: "claude-sonnet-5-5", NodeIDs: []string{}, Enabled: false},
			}
			r[3].Agents = append(r[3].Agents, store.RoleAgent{Runtime: "antigravity", Enabled: false}) // new entry without id
			return r
		}, func(t *testing.T, c ctx, got []store.Role) {
			if a := got[0].Agents; len(a) != 1 || a[0].Runtime != "antigravity" || a[0].Model != "gemini-3-pro" || got[0].Runtime != "antigravity" {
				t.Errorf("coordinator %+v", got[0].Agents)
			}
			if a := got[1].Agents; len(a) != 1 || a[0].Runtime != "codex" || !slices.Equal(a[0].NodeIDs, []string{c.node}) || got[1].Model != "gpt-5.1-codex" {
				t.Errorf("lead %+v", got[1].Agents)
			}
			d := got[2]
			if len(d.Agents) != 3 || d.Agents[2].Enabled || d.Agents[2].ID != "claude-2" || d.Agents[2].Model != "claude-sonnet-5-5" ||
				!slices.Equal(d.Runtimes, []string{"claude", "codex"}) || d.Model != "claude-opus-5-5" || len(d.NodeIDs) != 0 {
				t.Errorf("dev %+v", d)
			}
			if a := got[3].Agents; len(a) != 2 || a[1].ID != "antigravity" || a[1].Enabled || got[3].Runtime != "claude" {
				t.Errorf("reviewer %+v", a)
			}
		}},
		{"skills, MCP servers and servers set and cleared", func(_ ctx, r []store.Role) []store.Role {
			for i := range r {
				r[i].Skills, r[i].McpServers, r[i].Servers = []string{"docs", "design"}, []string{"fs"}, []string{"web"}
			}
			r[3].Skills, r[3].McpServers, r[3].Servers = []string{}, []string{}, []string{}
			return r
		}, func(t *testing.T, _ ctx, got []store.Role) {
			for _, r := range got[:3] {
				if !slices.Equal(r.Skills, []string{"docs", "design"}) || !slices.Equal(r.McpServers, []string{"fs"}) || !slices.Equal(r.Servers, []string{"web"}) {
					t.Errorf("%s %v %v %v", r.Role, r.Skills, r.McpServers, r.Servers)
				}
			}
			if v := got[3]; len(v.Skills)+len(v.McpServers)+len(v.Servers) != 0 {
				t.Errorf("reviewer not cleared %+v", v)
			}
		}},
		{"builtin_tools all, allow, deny", func(_ ctx, r []store.Role) []store.Role {
			r[0].BuiltinTools = store.BuiltinTools{Mode: store.BuiltinAll, Tools: []string{}}
			r[1].BuiltinTools = store.BuiltinTools{Mode: store.BuiltinAllow, Tools: []string{"Read", "Grep"}}
			r[2].BuiltinTools = store.BuiltinTools{Mode: store.BuiltinDeny, Tools: []string{"WebFetch", " WebSearch "}}
			r[3].BuiltinTools = store.BuiltinTools{Mode: store.BuiltinAllow, Tools: []string{}}
			return r
		}, func(t *testing.T, _ ctx, got []store.Role) {
			want := []store.BuiltinTools{{Mode: "all", Tools: []string{}}, {Mode: "allow", Tools: []string{"Read", "Grep"}},
				{Mode: "deny", Tools: []string{"WebFetch", "WebSearch"}}, {Mode: "allow", Tools: []string{}}}
			for i, r := range got {
				if !reflect.DeepEqual(r.BuiltinTools, want[i]) {
					t.Errorf("%s builtin %+v", r.Role, r.BuiltinTools)
				}
			}
		}},
		{"permission, profile switches, delegation, sandbox, tool lists, task kinds", func(_ ctx, r []store.Role) []store.Role {
			for i := range r {
				r[i].PermissionMode = []string{store.PermAsk, store.PermBypass}[i%2]
				r[i].ReadOnly, r[i].PlatformOnly = new(!*r[i].ReadOnly), new(!*r[i].PlatformOnly)
				r[i].CanDelegate = !r[i].CanDelegate
				r[i].Sandbox = []string{"", "read-only", "workspace-write", "danger-full-access"}[i]
				r[i].AllowedTools, r[i].DisallowedTools = []string{"Bash(git:*)"}, []string{"WebFetch"}
				r[i].TaskKinds = []string{"design", "doc"}
			}
			return r
		}, func(t *testing.T, c ctx, got []store.Role) {
			for i, r := range got {
				b := c.base[i]
				if r.PermissionMode != []string{store.PermAsk, store.PermBypass}[i%2] || *r.ReadOnly == *b.ReadOnly || *r.PlatformOnly == *b.PlatformOnly ||
					r.CanDelegate == b.CanDelegate || r.Sandbox != []string{"", "read-only", "workspace-write", "danger-full-access"}[i] ||
					!slices.Equal(r.AllowedTools, []string{"Bash(git:*)"}) || !slices.Equal(r.DisallowedTools, []string{"WebFetch"}) ||
					!slices.Equal(r.TaskKinds, []string{"design", "doc"}) {
					t.Errorf("%s %+v", r.Role, r)
				}
			}
		}},
		{"look", func(_ ctx, r []store.Role) []store.Role {
			r[1].Look = store.Look{Color: "#123abc", Outfit: "suit", Accessory: "cap"}
			return r
		}, func(t *testing.T, _ ctx, got []store.Role) {
			if l := got[1].Look; l.Color != "#123abc" || l.Outfit != "suit" || l.Accessory != "cap" {
				t.Errorf("look %+v", l)
			}
		}},
		{"reorder members", func(_ ctx, r []store.Role) []store.Role {
			return []store.Role{r[0], r[1], r[3], r[2]}
		}, func(t *testing.T, c ctx, got []store.Role) {
			ids := []string{c.base[0].ID, c.base[1].ID, c.base[3].ID, c.base[2].ID}
			for i, r := range got {
				if r.ID != ids[i] || r.Sort != i {
					t.Errorf("position %d: %s sort %d", i, r.Role, r.Sort)
				}
			}
		}},
		{"add members, rename, delete a member", func(_ ctx, r []store.Role) []store.Role {
			r[2].Role, r[2].Title = "backend", "后端"
			blank := store.Role{Tier: "member", Role: "qa", Title: "测试", Runtime: "claude", ReadOnly: new(false)}
			agentsOnly := store.Role{Tier: "member", Role: "ops", Title: "运维", Runtime: "claude", // stale legacy runtime: agents win
				Agents: []store.RoleAgent{{Runtime: "codex", Enabled: true}}, CompactAtTokens: ip(256000)}
			return append(r[:3], blank, agentsOnly) // reviewer deleted
		}, func(t *testing.T, c ctx, got []store.Role) {
			if !slices.Equal(roleKeys(got), []string{"coordinator", "lead", "backend", "qa", "ops"}) || got[2].ID != c.base[2].ID {
				t.Fatalf("keys %v", roleKeys(got))
			}
			qa, ops := got[3], got[4]
			if qa.ID == "" || qa.Look.Outfit == "" || qa.CompactAtTokens != nil || qa.CompactFocus == "" || len(qa.Agents) != 1 || qa.Agents[0].ID != "claude" {
				t.Errorf("qa defaults %+v", qa)
			}
			if ops.Runtime != "codex" || ops.Agents[0].ID != "codex" || *ops.CompactAtTokens != 256000 {
				t.Errorf("ops %+v", ops)
			}
		}},
	}
	team := newRoleTeam(t, h, "a@example.com")
	start := deepCopy(t, team.roles)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var base RolesBody
			team.c.must(200, "PUT", "/api/roles", map[string]any{"roles": start}, &base)
			cx := ctx{node: team.node, base: deepCopy(t, base.Roles)}
			var put RolesBody
			team.c.must(200, "PUT", "/api/roles", map[string]any{"roles": tc.edit(cx, deepCopy(t, base.Roles))}, &put)
			var got RolesBody
			team.c.must(200, "GET", "/api/roles", nil, &got)
			if !jsonEqual(t, put.Roles, got.Roles) {
				t.Fatalf("PUT response differs from GET\nput %+v\nget %+v", put.Roles, got.Roles)
			}
			tc.check(t, cx, got.Roles)
			assertResaveUnchanged(t, team.c)
		})
	}
}

// assertResaveUnchanged: PUT of the GET body as the page holds it is 200 and changes nothing.
func assertResaveUnchanged(t *testing.T, c *client) {
	t.Helper()
	before := getRolesRaw(t, c)
	var out struct {
		Roles []map[string]any `json:"roles"`
	}
	c.must(200, "PUT", "/api/roles", map[string]any{"roles": before}, &out)
	after := getRolesRaw(t, c)
	for _, got := range [][]map[string]any{out.Roles, after} {
		if d := rolesDiff(before, got); d != "" {
			t.Fatalf("resave drifted: %s", d)
		}
	}
}

// rolesDiff names the first role field that differs between two GET bodies ("" when equal).
func rolesDiff(a, b []map[string]any) string {
	if len(a) != len(b) {
		return fmt.Sprintf("%d roles, then %d", len(a), len(b))
	}
	for i := range a {
		for _, k := range slices.Sorted(maps.Keys(mergedKeys(a[i], b[i]))) {
			if !reflect.DeepEqual(a[i][k], b[i][k]) {
				return fmt.Sprintf("roles[%d].%s: %v, then %v", i, k, a[i][k], b[i][k])
			}
		}
	}
	return ""
}

func mergedKeys(a, b map[string]any) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// TestSaveRolesRoundTrip: the GET body saved unchanged is 200 and identical, for the defaults and
// for a new user's first save; it carries no retired headcount (#127).
func TestSaveRolesRoundTrip(t *testing.T) {
	h := newHarness(t)
	team := newRoleTeam(t, h, "a@example.com")
	for _, r := range getRolesRaw(t, team.c) {
		for _, gone := range []string{"count", "max_count", "max_role_count"} {
			if _, ok := r[gone]; ok {
				t.Fatalf("%s has %s", r["role"], gone)
			}
		}
	}
	assertResaveUnchanged(t, team.c)
	fresh, _ := h.signUp("b@example.com")
	assertResaveUnchanged(t, fresh)
}

// TestSaveRolesInvalidPaths: invalid sets are 422 and every problem is a field whose path starts
// with roles[i] (the role's index in the sent list; "roles" for set-wide problems), so the page can
// show it on that role's card. Nothing is saved.
func TestSaveRolesInvalidPaths(t *testing.T) {
	h := newHarness(t)
	team := newRoleTeam(t, h, "a@example.com")
	set := func(i int, field string, v any) func([]map[string]any) []map[string]any {
		return func(r []map[string]any) []map[string]any { r[i][field] = v; return r }
	}
	cases := []struct {
		name string
		edit func([]map[string]any) []map[string]any
		path string
	}{
		{"no coordinator", func(r []map[string]any) []map[string]any { return r[1:] }, "roles"},
		{"no lead", func(r []map[string]any) []map[string]any { return slices.Delete(r, 1, 2) }, "roles"},
		{"two leads", set(2, "tier", "lead"), "roles"},
		{"unknown tier", set(2, "tier", "boss"), "roles[2].tier"},
		{"duplicate key", set(3, "role", "dev"), "roles[3].role"},
		{"bad key", set(2, "role", "Dev!"), "roles[2].role"},
		{"key too long", set(2, "role", "abcdefghijklmnopqrstuvwxy"), "roles[2].role"},
		{"compact_at_tokens below 100000", set(2, "compact_at_tokens", 99999), "roles[2].compact_at_tokens"},
		{"compact_at_tokens above 10000000", set(0, "compact_at_tokens", 10000001), "roles[0].compact_at_tokens"},
		{"compact_at_tokens not an integer", set(2, "compact_at_tokens", 150000.5), "roles[2].compact_at_tokens"},
		{"agent effort unknown", func(r []map[string]any) []map[string]any {
			r[2]["agents"].([]any)[0].(map[string]any)["effort"] = "huge"
			return r
		}, "roles[2].agents[0].effort"},
		{"agent effort on codex", func(r []map[string]any) []map[string]any {
			r[1]["agents"] = []any{map[string]any{"runtime": "codex", "enabled": true, "effort": "high"}}
			return r
		}, "roles[1].agents[0].effort"},
		{"max_turns 0", set(1, "max_turns", 0), "roles[1].max_turns"},
		{"max_turns negative", set(2, "max_turns", -3), "roles[2].max_turns"},
		{"model id", func(r []map[string]any) []map[string]any {
			r[2]["agents"].([]any)[0].(map[string]any)["model"] = "bad model"
			return r
		}, "roles[2].agents[0].model"},
		{"every agent off", func(r []map[string]any) []map[string]any {
			r[3]["agents"].([]any)[0].(map[string]any)["enabled"] = false
			return r
		}, "roles[3].agents"},
		{"unknown runtime", func(r []map[string]any) []map[string]any {
			r[0]["agents"].([]any)[0].(map[string]any)["runtime"] = "gpt"
			return r
		}, "roles[0].agents[0].runtime"},
		{"unknown node", func(r []map[string]any) []map[string]any {
			r[2]["agents"].([]any)[0].(map[string]any)["node_ids"] = []string{"nope"}
			return r
		}, "roles[2].agents[0].node_ids"},
		{"unknown skill", set(2, "skills", []string{"nope"}), "roles[2].skills"},
		{"unknown MCP server", set(1, "mcp_servers", []string{"nope"}), "roles[1].mcp_servers"},
		{"unknown server", set(0, "servers", []string{"nope"}), "roles[0].servers"},
		{"builtin mode", set(2, "builtin_tools", map[string]any{"mode": "some", "tools": []string{}}), "roles[2].builtin_tools.mode"},
		{"empty builtin tool", set(2, "builtin_tools", map[string]any{"mode": "allow", "tools": []string{"Read", " "}}), "roles[2].builtin_tools.tools[1]"},
		{"permission mode", set(3, "permission_mode", "auto"), "roles[3].permission_mode"},
		{"sandbox", set(2, "sandbox", "open"), "roles[2].sandbox"},
		{"look color", set(2, "look", map[string]any{"color": "blue", "outfit": "tee", "accessory": "none", "hair": nil}), "roles[2].look.color"},
		{"unknown field", set(2, "headcount", 3), "roles[2].headcount"},
	}
	before := getRolesRaw(t, team.c)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := team.c.do("PUT", "/api/roles", map[string]any{"roles": tc.edit(deepCopy(t, before))})
			if r.Status != 422 {
				t.Fatalf("status %d %s", r.Status, r.Body)
			}
			e := r.apiError(t)
			if e.Code != "validation" || !slices.ContainsFunc(e.Fields, func(f FieldError) bool { return f.Path == tc.path && f.Message != "" }) {
				t.Fatalf("want field %s, got %s", tc.path, r.Body)
			}
		})
	}
	if after := getRolesRaw(t, team.c); !reflect.DeepEqual(before, after) {
		t.Fatal("a refused save changed the roles")
	}
	// The retired headcount of older pages is still accepted and dropped (#127).
	withCount := deepCopy(t, before)
	withCount[2]["count"] = 3
	team.c.must(200, "PUT", "/api/roles", map[string]any{"roles": withCount}, nil)
	if after := getRolesRaw(t, team.c); !reflect.DeepEqual(before, after) {
		t.Fatal("count changed the roles")
	}
}

// TestSaveRolesDefaults: the user's default threshold (#157) saves with PUT /api/roles defaults and
// the YAML defaults: block, an omitted one stays, null clears it, out-of-range values are 422 at
// defaults.compact_at_tokens; GET carries the observed context windows (none yet: {}); the retired
// session settings older clients still send are accepted and dropped.
func TestSaveRolesDefaults(t *testing.T) {
	h := newHarness(t)
	team := newRoleTeam(t, h, "a@example.com")
	var body RolesBody
	team.c.must(200, "GET", "/api/roles", nil, &body)
	if body.Defaults.CompactAtTokens != nil || body.ContextWindows == nil || len(body.ContextWindows) != 0 {
		t.Fatalf("fresh defaults %+v windows %v", body.Defaults, body.ContextWindows)
	}
	put := func(defaults any) int {
		in := map[string]any{"roles": getRolesRaw(t, team.c)}
		if defaults != "omit" {
			in["defaults"] = defaults
		}
		return team.c.do("PUT", "/api/roles", in).Status
	}
	steps := []struct {
		name     string
		defaults any
		status   int
		want     *int
	}{
		{"set", map[string]any{"compact_at_tokens": 300000}, 200, ip(300000)},
		{"omitted keeps", "omit", 200, ip(300000)},
		{"below the minimum", map[string]any{"compact_at_tokens": 99999}, 422, ip(300000)},
		{"above the maximum", map[string]any{"compact_at_tokens": 10000001}, 422, ip(300000)},
		{"maximum", map[string]any{"compact_at_tokens": 10000000}, 200, ip(10000000)},
		{"null clears", map[string]any{"compact_at_tokens": nil}, 200, nil},
	}
	for _, s := range steps {
		if got := put(s.defaults); got != s.status {
			t.Fatalf("%s: status %d", s.name, got)
		}
		team.c.must(200, "GET", "/api/roles", nil, &body)
		if !reflect.DeepEqual(body.Defaults.CompactAtTokens, s.want) {
			t.Fatalf("%s: defaults %v", s.name, body.Defaults.CompactAtTokens)
		}
	}
	r := team.c.do("PUT", "/api/roles", map[string]any{"roles": getRolesRaw(t, team.c), "defaults": map[string]any{"compact_at_tokens": 5}})
	if e := r.apiError(t); !slices.ContainsFunc(e.Fields, func(f FieldError) bool { return f.Path == "defaults.compact_at_tokens" }) {
		t.Fatalf("fields %+v", e.Fields)
	}

	old := getRolesRaw(t, team.c)
	for _, k := range []string{"context_limit", "compact_between_pct", "compact_in_task_pct", "clear_after_tasks"} {
		old[2][k] = 80
	}
	team.c.must(200, "PUT", "/api/roles", map[string]any{"roles": old}, nil)
	for _, k := range []string{"context_limit", "compact_between_pct", "compact_in_task_pct", "clear_after_tasks"} {
		if _, ok := getRolesRaw(t, team.c)[2][k]; ok {
			t.Fatalf("retired %s came back", k)
		}
	}

	var y struct{ YAML string }
	team.c.must(200, "GET", "/api/roles/yaml", nil, &y)
	team.c.must(200, "PUT", "/api/roles/yaml", map[string]string{"yaml": "defaults:\n  compact_at_tokens: 400000\n" + y.YAML}, &body)
	if body.Defaults.CompactAtTokens == nil || *body.Defaults.CompactAtTokens != 400000 {
		t.Fatalf("yaml defaults %v", body.Defaults.CompactAtTokens)
	}
	team.c.must(200, "GET", "/api/roles/yaml", nil, &y)
	if !strings.Contains(y.YAML, "defaults:\n  compact_at_tokens: 400000") {
		t.Fatalf("yaml export:\n%s", y.YAML)
	}
}
