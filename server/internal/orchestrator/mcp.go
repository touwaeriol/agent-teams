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
// call without asking; a server whose sealed values do not open is left out (logged). The coordinator never gets any.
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
	applyMcpServers(open, servers)
	return nil
}

// applyMcpServers puts the servers into session.open; Claude's legacy block pre-approves the
// reading ones' tools (a daemon with agent_spec derives that from mcp_servers itself).
func applyMcpServers(open *protocol.SessionOpen, servers map[string]protocol.McpServer) {
	if len(servers) == 0 {
		return
	}
	open.McpServers = servers
	if open.Claude != nil {
		open.Claude.AllowedTools = mergeLists(open.Claude.AllowedTools, readingTools(servers))
	}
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
