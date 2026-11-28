package orchestrator

import (
	"context"
	"sort"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/mcpservers"
)

// addMcpServers puts the MCP servers ticked on the employee's role into session.open
// (docs/v2/mcp-servers.md): read-only sessions get only reading servers, whose tools Claude may
// call without asking; ${secret:NAME} is replaced, and a server whose secret is missing is left
// out (logged). The coordinator never gets any.
func (o *Orchestrator) addMcpServers(ctx context.Context, q core.DB, userID string, e core.Employee, open *protocol.SessionOpen) error {
	if e.Tier == "coordinator" {
		return nil
	}
	servers, skipped, err := mcpservers.ForSession(ctx, q, o.Vault, userID, e.Spec.McpServers, readOnly(e))
	if err != nil {
		return err
	}
	for _, s := range skipped {
		o.log.Warn("mcp server left out of session", "employee", e.ID, "server", s.Name, "reason", s.Reason)
	}
	if len(servers) == 0 {
		return nil
	}
	open.McpServers = servers
	if open.Claude != nil {
		open.Claude.AllowedTools = mergeLists(open.Claude.AllowedTools, readingTools(servers))
	}
	return nil
}

// readingTools pre-approves the tools of the reading servers (mcp__<name>__*).
func readingTools(servers map[string]protocol.McpServer) []string {
	var out []string
	for name, s := range servers {
		if s.ReadOnly != nil && *s.ReadOnly {
			out = append(out, "mcp__"+name+"__*")
		}
	}
	sort.Strings(out)
	return out
}
