package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/httpapi"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// expectSetMode waits for a session.set_mode to this session and returns its model.
func (a *fakeAgent) expectSetMode() string {
	a.t.Helper()
	ctx, cancel := a.w.waitCtx()
	defer cancel()
	f, err := a.node.Wait(ctx, protocol.TypeSessionSetMode, a.mine)
	if err != nil {
		a.t.Fatal(err)
	}
	var m protocol.SessionSetMode
	_ = f.Decode(&m)
	if m.Model == nil {
		return ""
	}
	return *m.Model
}

// TestModelListGone: there is no model list any more (each role and the project settings name
// their models by hand): GET /api/models, PUT /api/models/mine and PUT /api/admin/models are 404.
func TestModelListGone(t *testing.T) {
	tm := startTeam(t) // the first user is the administrator
	user := tm.w.signUp("plain-models@example.com")
	for _, c := range []*browser{user, tm.b} {
		for _, r := range []struct{ method, path string }{{"GET", "/api/models"}, {"PUT", "/api/models/mine"}, {"PUT", "/api/admin/models"}} {
			if code, _ := c.do(r.method, r.path, map[string]any{"models": []any{}}); code != 404 {
				t.Fatalf("%s %s = %d, want 404", r.method, r.path, code)
			}
		}
	}
}

// TestModelFallback: the lead's model falls back to its role and Opus 5.5 (the project's lead_pick
// only reaches new threads); the coordinator's from the project's coordinator_pick to its role and Opus 5.5.
func TestModelFallback(t *testing.T) {
	tm := startTeam(t)
	b := tm.b
	conv := "/api/conversations/" + tm.thread.ID + "/model"
	var coord struct {
		ConversationID string `json:"conversation_id"`
	}
	b.must(200, "GET", "/api/projects/"+tm.projectID+"/coordinator", nil, &coord)
	coordConv := "/api/conversations/" + coord.ConversationID + "/model"
	var cm, cc orchapi.ConversationModel
	b.must(200, "GET", conv, nil, &cm)
	if cm.Model != "claude-opus-5-5" || cm.Inherited != "claude-opus-5-5" || cm.Override != "" {
		t.Fatalf("nothing configured: %+v", cm)
	}
	for _, m := range cm.Members {
		if m.Model != "claude-opus-5-5" {
			t.Fatalf("members built in: %+v", cm.Members)
		}
	}
	b.must(200, "GET", coordConv, nil, &cc)
	if cc.Model != "claude-opus-5-5" {
		t.Fatalf("coordinator built in: %+v", cc)
	}

	// The role's model (the employees' copy of their role).
	if _, err := store.Exec(tm.w.ctx, tm.w.e.Core.Pool, `UPDATE at_employees SET spec = jsonb_set(spec - 'agents', '{model}', to_jsonb(tier || '-role-m'))
		WHERE project_id = $1`, tm.projectID); err != nil {
		t.Fatal(err)
	}
	b.must(200, "GET", conv, nil, &cm)
	b.must(200, "GET", coordConv, nil, &cc)
	if cm.Model != "lead-role-m" || cc.Model != "coordinator-role-m" {
		t.Fatalf("roles ahead of the built-in default: %+v %+v", cm, cc)
	}

	b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"thread_model": "claude-project-z", "coordinator_model": "claude-coord-z"}, nil)
	b.must(200, "GET", conv, nil, &cm)
	b.must(200, "GET", coordConv, nil, &cc)
	if cm.Model != "lead-role-m" || cc.Model != "claude-coord-z" || cc.Inherited != "claude-coord-z" || cc.Source != "project" || cm.Source != "auto" {
		t.Fatalf("project ahead of the roles: %+v %+v", cm, cc)
	}
	b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"thread_model": "", "coordinator_model": ""}, nil)
	if _, err := store.Exec(tm.w.ctx, tm.w.e.Core.Pool, `UPDATE at_employees SET spec = jsonb_set(spec - 'agents', '{model}', '""') WHERE project_id = $1`, tm.projectID); err != nil {
		t.Fatal(err)
	}
	b.must(200, "GET", conv, nil, &cm)
	b.must(200, "GET", coordConv, nil, &cc)
	if cm.Model != "claude-opus-5-5" || cc.Model != "claude-opus-5-5" {
		t.Fatalf("nothing set falls back to Opus 5.5: %+v %+v", cm, cc)
	}
}

// TestRoleModelReachesFixed: saving the coordinator and lead templates' model reaches the
// existing coordinator and the lead of the open thread (their role copy), the lead's live session
// gets session.set_mode, and GET /model shows it; clearing it goes back to the built-in default.
func TestRoleModelReachesFixed(t *testing.T) {
	tm := startTeam(t)
	b := tm.b
	conv := "/api/conversations/" + tm.thread.ID + "/model"
	var coord struct {
		ConversationID string `json:"conversation_id"`
	}
	b.must(200, "GET", "/api/projects/"+tm.projectID+"/coordinator", nil, &coord)
	coordConv := "/api/conversations/" + coord.ConversationID + "/model"
	setModels := func(coordModel, leadModel string) {
		t.Helper()
		var roles httpapi.RolesBody
		b.must(200, "GET", "/api/roles", nil, &roles)
		for i := range roles.Roles {
			switch roles.Roles[i].Tier {
			case "coordinator":
				roles.Roles[i].Model = coordModel
			case "lead":
				roles.Roles[i].Model = leadModel
			}
		}
		b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	}
	setModels("claude-coord-r", "claude-lead-r")
	if got := tm.lead.expectSetMode(); got != "claude-lead-r" {
		t.Fatalf("lead set_mode %q", got)
	}
	var cm orchapi.ConversationModel
	b.must(200, "GET", conv, nil, &cm)
	if cm.Model != "claude-lead-r" {
		t.Fatalf("lead model: %+v", cm)
	}
	b.must(200, "GET", coordConv, nil, &cm)
	if cm.Model != "claude-coord-r" {
		t.Fatalf("coordinator model: %+v", cm)
	}
	// The project setting still wins over the role.
	b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"coordinator_model": "claude-coord-p"}, nil)
	b.must(200, "GET", coordConv, nil, &cm)
	if cm.Model != "claude-coord-p" {
		t.Fatalf("project over role: %+v", cm)
	}
	b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"coordinator_model": ""}, nil)
	setModels("", "")
	if got := tm.lead.expectSetMode(); got != "claude-opus-5-5" {
		t.Fatalf("lead cleared set_mode %q", got)
	}
	b.must(200, "GET", conv, nil, &cm)
	if cm.Model != "claude-opus-5-5" {
		t.Fatalf("lead cleared: %+v", cm)
	}
	b.must(200, "GET", coordConv, nil, &cm)
	if cm.Model != "claude-opus-5-5" {
		t.Fatalf("coordinator cleared: %+v", cm)
	}
}

// TestCompactThresholdReachesSessions (#157): saving the lead template's threshold and focus
// reaches the open thread's lead (its role copy) without a set_mode; a member role without its own
// threshold opens with the user's default.
func TestCompactThresholdReachesSessions(t *testing.T) {
	tm := startTeam(t)
	b := tm.b
	var roles httpapi.RolesBody
	b.must(200, "GET", "/api/roles", nil, &roles)
	at := 300000
	for i := range roles.Roles {
		switch roles.Roles[i].Tier {
		case "lead":
			roles.Roles[i].CompactAtTokens, roles.Roles[i].CompactFocus = &at, "keep the plan"
		case "member":
			roles.Roles[i].CompactAtTokens = nil
		}
	}
	b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles, "defaults": map[string]any{"compact_at_tokens": 200000}}, nil)
	var spec string
	if err := store.QueryRow(context.Background(), tm.w.db.Pool, `SELECT spec::text FROM at_employees WHERE name = 'lead-1' AND project_id = $1`, tm.projectID).Scan(&spec); err != nil {
		t.Fatal(err)
	}
	var lead store.Role
	if err := json.Unmarshal([]byte(spec), &lead); err != nil || lead.CompactAtTokens == nil || *lead.CompactAtTokens != at || lead.CompactFocus != "keep the plan" {
		t.Fatalf("lead copy %s (%v)", spec, err)
	}
	tm.lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "do t2"})
	_, open := expectOpen(t, tm.w, tm.n, "a2")
	if open.Context == nil || open.Context.CompactAtTokens == nil || *open.Context.CompactAtTokens != 200000 || open.Context.LimitTokens != nil {
		t.Fatalf("member context %+v", open.Context)
	}
}

// TestModelCommand: /model in a thread (scope thread) changes the thread's members with the
// lead's runtime (none since sub-agents: a run's model is fixed by its spawn); the lead keeps its
// model and is listed as skipped. The coordinator chat has no thread scope (422); the lead scope
// switches the lead or coordinator (model_switch_test.go). A turn_ended model shows as the session's model.
func TestModelCommand(t *testing.T) {
	tm := startTeam(t)
	b := tm.b
	conv := "/api/conversations/" + tm.thread.ID + "/model"

	var res orchestrator.ModelResult
	b.must(200, "PUT", conv, map[string]any{"model": "claude-haiku-y", "scope": "thread"}, &res)
	// The run a1 is no thread member; the lead is left alone.
	if len(res.Applied) != 0 || len(res.Skipped) != 1 || res.Skipped[0] != "lead-1" {
		t.Fatalf("members only: %+v", res)
	}
	var cm orchapi.ConversationModel
	b.must(200, "GET", conv, nil, &cm)
	if cm.Scope != "thread" || cm.Model != "claude-opus-5-5" || cm.Override != "" || cm.Inherited != "claude-opus-5-5" || !cm.Live || len(cm.Members) != 1 ||
		cm.Members[0].Name != "lead-1" || cm.Members[0].Model != "claude-opus-5-5" || cm.Members[0].Override != "" {
		t.Fatalf("thread model: %+v", cm)
	}
	b.must(422, "PUT", conv, map[string]any{"model": "bad model", "scope": "thread"}, nil)
	b.must(200, "PUT", conv, map[string]any{"model": "", "scope": "thread"}, &res)
	if len(res.Applied) != 0 {
		t.Fatalf("cleared: %+v", res)
	}

	tm.lead.event("turn_ended", func(ev *protocol.SessionEvent) {
		m, sub, isErr, turns, ms := "claude-haiku-y", "success", false, 1, 10
		usage := json.RawMessage(`{"input_tokens":10,"output_tokens":5}`)
		ev.Model, ev.ResultSubtype, ev.IsError, ev.NumTurns, ev.DurationMS, ev.Usage = &m, &sub, &isErr, &turns, &ms, &usage
	})
	var cc orchapi.ComposerContext
	eventually(t, "turn model", func() bool {
		b.must(200, "GET", "/api/conversations/"+tm.thread.ID+"/context", nil, &cc)
		return cc.Session != nil && cc.Session.Model == "claude-haiku-y"
	})

	var coord struct {
		ConversationID string `json:"conversation_id"`
	}
	b.must(200, "GET", "/api/projects/"+tm.projectID+"/coordinator", nil, &coord)
	coordConv := "/api/conversations/" + coord.ConversationID + "/model"
	b.must(422, "PUT", coordConv, map[string]any{"model": "claude-sonnet-x", "scope": "thread"}, nil)
	b.must(200, "GET", coordConv, nil, &cm)
	if cm.Scope != "coordinator" || cm.Model != "claude-opus-5-5" || cm.Override != "" || cm.Inherited != "claude-opus-5-5" || len(cm.Members) != 0 {
		t.Fatalf("coordinator model: %+v", cm)
	}
	other := tm.w.signUp("other-model@example.com")
	if code, _ := other.do("PUT", conv, map[string]any{"model": "x", "scope": "thread"}); code != 404 {
		t.Fatalf("another user's conversation = %d", code)
	}
}

// TestCustomCommands: a role's prompt command is expanded on the server (arguments inserted
// literally) while the stored message keeps the typed text (shown here on the lead); passthrough commands go as typed;
// platform built-ins reach every role; names of platform commands, duplicates and passthrough
// for Codex roles are refused; the "/" list carries the hidden platform commands and the customs.
func TestCustomCommands(t *testing.T) {
	tm := startTeam(t)
	b := tm.b
	var roles httpapi.RolesBody
	b.must(200, "GET", "/api/roles", nil, &roles)
	lead := -1
	for i, r := range roles.Roles {
		if r.Tier == "lead" {
			lead = i
		}
	}
	roles.Roles[lead].HiddenCommands = []string{"usage", "memory"}
	roles.Roles[lead].Commands = []store.CustomCommand{
		{Name: "plan", Description: "先出计划", Mode: "prompt", Prompt: "先列出计划再动手。目标：{{args}}"},
		{Name: "compact", Mode: "passthrough"},
	}
	for i := range roles.Roles {
		if roles.Roles[i].Role == "dev" {
			roles.Roles[i].Commands = []store.CustomCommand{{Name: "check", Mode: "prompt", Prompt: "检查 {{args}}，只读不改"}}
		}
	}
	b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, &roles)

	for _, bad := range [][]store.CustomCommand{
		{{Name: "model", Mode: "prompt", Prompt: "x"}},
		{{Name: "a", Mode: "prompt", Prompt: "x"}, {Name: "a", Mode: "prompt", Prompt: "y"}},
		{{Name: "Bad Name", Mode: "prompt", Prompt: "x"}},
		{{Name: "go", Mode: "prompt", Prompt: ""}},
		{{Name: "go", Mode: "prompt", Prompt: "/compact"}},
	} {
		next := append([]store.Role{}, roles.Roles...)
		next[lead].Commands = bad
		b.must(422, "PUT", "/api/roles", map[string]any{"roles": next}, nil)
	}
	for _, runtime := range []string{"codex", "claude"} {
		member := append([]store.Role{}, roles.Roles...)
		for i := range member {
			if member[i].Tier == "member" {
				member[i].Runtime = runtime
				member[i].Commands = []store.CustomCommand{{Name: "review", Mode: "passthrough"}}
			}
		}
		b.must(422, "PUT", "/api/roles", map[string]any{"roles": member}, nil)
	}
	b.must(422, "PUT", "/api/admin/commands", map[string]any{"commands": []map[string]any{{"name": "status", "prompt": "x"}}}, nil)
	b.must(200, "PUT", "/api/admin/commands", map[string]any{"commands": []map[string]any{{"name": "tests", "description": "跑测试", "prompt": "跑一遍测试并汇报"}, {"name": "plan", "prompt": "被岗位覆盖"}}}, nil)

	var cmds orchapi.ComposerCommands
	b.must(200, "GET", "/api/conversations/"+tm.thread.ID+"/commands", nil, &cmds)
	if strings.Join(cmds.Hidden, ",") != "usage,memory" || len(cmds.Custom) != 3 || cmds.Custom[0].Name != "plan" || cmds.Custom[0].Source != "role" ||
		cmds.Custom[2].Name != "tests" || cmds.Custom[2].Source != "platform" {
		t.Fatalf("commands: %+v", cmds)
	}

	var msg core.MessageView
	b.must(202, "POST", "/api/conversations/"+tm.thread.ID+"/messages", map[string]any{"content": "/plan 登录页 {{args}} $1"}, &msg)
	send := tm.lead.expectSend("先列出计划")
	if send.Text != "先列出计划再动手。目标：登录页 {{args}} $1" {
		t.Fatalf("expanded: %q", send.Text)
	}
	cmd, _ := msg.Meta["command"].(map[string]any)
	if msg.Content != "/plan 登录页 {{args}} $1" || cmd["name"] != "plan" || cmd["mode"] != "prompt" {
		t.Fatalf("stored: %+v", msg)
	}
	b.must(202, "POST", "/api/conversations/"+tm.thread.ID+"/messages", map[string]any{"content": "/tests"}, nil)
	if s := tm.lead.expectSend("跑一遍测试"); s.Text != "跑一遍测试并汇报" {
		t.Fatalf("built-in: %q", s.Text)
	}
	b.must(202, "POST", "/api/conversations/"+tm.thread.ID+"/messages", map[string]any{"content": "/compact 留下结论"}, nil)
	if s := tm.lead.expectSend("/compact"); s.Text != "/compact 留下结论" {
		t.Fatalf("passthrough: %q", s.Text)
	}
	// A member role's prompt commands no longer reach anyone: runs get message_agent text as is.
	var builtin httpapi.CommandsBody
	other := tm.w.signUp("cmds-user@example.com")
	other.must(200, "GET", "/api/commands", nil, &builtin)
	if len(builtin.Commands) != 2 || len(builtin.Platform) != len(composer.PlatformCommands) {
		t.Fatalf("built-ins: %+v", builtin)
	}
	if code, _ := other.do("PUT", "/api/admin/commands", map[string]any{"commands": []any{}}); code != 403 {
		t.Fatalf("non-admin saved built-ins: %d", code)
	}
}
