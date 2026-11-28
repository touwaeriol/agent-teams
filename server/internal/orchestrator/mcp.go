package orchestrator

import (
	"context"
	"sort"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/mcpservers"
	"github.com/touwaeriol/agent-teams/server/internal/secrets"
)

// addMcpServers puts the MCP servers ticked on the employee's role into session.open
// (docs/v2/mcp-servers.md): read-only sessions get only reading servers, whose tools Claude may
// call without asking; ${secret:NAME} is replaced, and a server whose secret is missing is left
// out (logged). The coordinator never gets any. Plugin MCP servers may name secrets too.
func (o *Orchestrator) addMcpServers(ctx context.Context, q core.DB, userID string, e core.Employee, open *protocol.SessionOpen) error {
	if e.Tier == "coordinator" {
		return nil
	}
	if err := o.expandPluginSecrets(ctx, q, userID, open); err != nil {
		return err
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

// expandPluginSecrets replaces ${secret:NAME} in the plugins' MCP server settings; a name the user
// has not set stays as written.
func (o *Orchestrator) expandPluginSecrets(ctx context.Context, q core.DB, userID string, open *protocol.SessionOpen) error {
	var refs []string
	for _, b := range open.Plugins {
		for _, s := range b.McpServers {
			refs = append(refs, secrets.Refs(pluginValues(s)...)...)
		}
	}
	if len(refs) == 0 || !o.Vault.Ready() {
		return nil
	}
	vals, err := secrets.Values(ctx, q, o.Vault, userID, refs)
	if err != nil {
		return err
	}
	for i := range open.Plugins {
		for k, s := range open.Plugins[i].McpServers {
			open.Plugins[i].McpServers[k] = expandPlugin(s, vals)
		}
	}
	return nil
}

func pluginValues(s protocol.PluginMcpServer) []string {
	out := append([]string{}, s.Args...)
	for _, p := range []*string{s.Command, s.URL} {
		if p != nil {
			out = append(out, *p)
		}
	}
	for _, v := range s.Env {
		out = append(out, v)
	}
	for _, v := range s.Headers {
		out = append(out, v)
	}
	return out
}

func expandPlugin(s protocol.PluginMcpServer, vals map[string]string) protocol.PluginMcpServer {
	sub := func(v string) string { out, _ := secrets.Expand(v, vals); return out }
	for i, a := range s.Args {
		s.Args[i] = sub(a)
	}
	for _, p := range []**string{&s.Command, &s.URL} {
		if *p != nil {
			v := sub(**p)
			*p = &v
		}
	}
	for k, v := range s.Env {
		s.Env[k] = sub(v)
	}
	for k, v := range s.Headers {
		s.Headers[k] = sub(v)
	}
	return s
}
