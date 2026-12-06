package engine_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestMcpServersInSessions: MCP servers from my library, ticked on roles, reach session.open with
// their sealed env and header values opened. The lead (read-only) gets only reading servers,
// pre-approved for Claude; the member gets the writing one too; values never come back from the
// API; an unknown name on a role is refused.
func TestMcpServersInSessions(t *testing.T) {
	tm := startTeam(t)
	tm.b.must(201, "POST", "/api/mcp-servers", map[string]any{"name": "github", "transport": "http", "url": "https://api.example.com/mcp",
		"headers": map[string]string{"Authorization": "Bearer ghp_secret_value"}, "read_only": true}, nil)
	tm.b.must(201, "POST", "/api/mcp-servers", map[string]any{"name": "pg", "transport": "stdio", "command": "npx", "args": []string{"pg-mcp"},
		"env": map[string]string{"DATABASE_URL": "postgres://dev:pw@db/app"}}, nil)
	tm.b.must(201, "POST", "/api/mcp-servers", map[string]any{"name": "wiki", "transport": "http", "url": "https://wiki.example.com/mcp", "read_only": true}, nil)
	tm.b.must(422, "POST", "/api/mcp-servers", map[string]any{"name": "platform", "transport": "http", "url": "https://x.io"}, nil)

	var listing map[string]any
	tm.b.must(200, "GET", "/api/mcp-servers", nil, &listing)
	if raw := fmt.Sprint(listing); strings.Contains(raw, "ghp_secret_value") || strings.Contains(raw, "pw@db") || !strings.Contains(raw, "Authorization") {
		t.Fatalf("listing %v", raw)
	}

	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		if roles.Roles[i].Tier != "coordinator" {
			roles.Roles[i].McpServers = []string{"github", "pg", "wiki"}
		}
	}
	bad := slices.Clone(roles.Roles)
	for i := range bad {
		if bad[i].Tier == "member" {
			bad[i].McpServers = []string{"nope"}
		}
	}
	tm.b.must(422, "PUT", "/api/roles", map[string]any{"roles": bad}, nil)
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)

	var th core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "Mcp", "brief": "go"}, &th)
	lead, open := expectOpen(t, tm.w, tm.n, fmt.Sprintf("lead-%d", th.No))
	if len(open.McpServers) != 2 || open.McpServers["github"].Headers["Authorization"] != "Bearer ghp_secret_value" {
		t.Fatalf("lead servers %+v", open.McpServers)
	}
	if !slices.Contains(open.Claude.AllowedTools, "mcp__github__*") {
		t.Fatalf("lead allowed tools %v", open.Claude.AllowedTools)
	}
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "todo"}}})
	lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "check the schema"})
	dev := openWith(t, tm, `"DATABASE_URL"`)
	if len(dev.McpServers) != 3 || dev.McpServers["pg"].Env["DATABASE_URL"] != "postgres://dev:pw@db/app" {
		t.Fatalf("dev servers %+v", dev.McpServers)
	}
}

// openWith waits for a run's session.open whose body contains needle.
func openWith(t *testing.T, tm *team, needle string) protocol.SessionOpen {
	t.Helper()
	ctx, cancel := tm.w.waitCtx()
	defer cancel()
	f, err := tm.n.Wait(ctx, protocol.TypeSessionOpen, func(f nodetest.Frame) bool {
		return strings.Contains(string(f.Body), `"name":"a`) && strings.Contains(string(f.Body), needle)
	})
	if err != nil {
		t.Fatal(err)
	}
	var open protocol.SessionOpen
	if err := f.Decode(&open); err != nil {
		t.Fatal(err)
	}
	return open
}

// TestPlatformOnlyKeepsRoleTools: a platform-only coordinator with MCP servers and skills on its
// role gets them in session.open, and its session reporting their tools (mcp__<name>__…, Skill)
// passes the tool check and is released.
func TestPlatformOnlyKeepsRoleTools(t *testing.T) {
	tm := startTeam(t)
	tm.b.must(201, "POST", "/api/mcp-servers", map[string]any{"name": "pg", "transport": "stdio", "command": "npx", "args": []string{"pg-mcp"}}, nil)
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		if roles.Roles[i].Tier == "coordinator" {
			roles.Roles[i].McpServers, roles.Roles[i].Skills = []string{"pg"}, []string{"docs"}
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	var coord struct {
		ConversationID string `json:"conversation_id"`
	}
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/coordinator", nil, &coord)
	tm.b.must(202, "POST", "/api/conversations/"+coord.ConversationID+"/messages", map[string]any{"content": "查一下库"}, nil)
	_, open := expectOpen(t, tm.w, tm.n, "coordinator") // waits for session.release: the tool check passed
	if _, ok := open.McpServers["pg"]; !ok || len(open.Skills) != 1 {
		t.Fatalf("coordinator servers %v skills %d", open.McpServers, len(open.Skills))
	}
}
