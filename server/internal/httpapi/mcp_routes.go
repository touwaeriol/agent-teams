package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/mcpservers"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// McpServersBody is GET /api/mcp-servers.
type McpServersBody struct {
	Servers []mcpservers.Server `json:"servers"`
	Ready   bool                `json:"ready" doc:"False: the console has no AGENT_TEAMS_SECRET_KEYS, so servers with env or header values cannot be saved"`
}

type mcpServersOutput struct{ Body McpServersBody }
type mcpServerOutput struct{ Body mcpservers.Server }
type mcpDraftInput struct{ Body mcpservers.Draft }
type mcpIDInput struct {
	ID string `path:"id" maxLength:"64"`
}
type mcpUpdateInput struct {
	ID   string `path:"id" maxLength:"64"`
	Body mcpservers.Draft
}

func (s *Server) registerMcpServers(api huma.API) {
	tags := []string{"team"}
	huma.Register(api, huma.Operation{Tags: tags, OperationID: "list-mcp-servers", Method: "GET", Path: "/api/mcp-servers", Summary: "My MCP servers"}, s.listMcpServers)
	huma.Register(api, huma.Operation{Tags: tags, OperationID: "create-mcp-server", Method: "POST", Path: "/api/mcp-servers", DefaultStatus: http.StatusCreated,
		Summary: "Add an MCP server to my library (roles tick it to bring it)"}, s.createMcpServer)
	huma.Register(api, huma.Operation{Tags: tags, OperationID: "update-mcp-server", Method: "PUT", Path: "/api/mcp-servers/{id}",
		Summary: "Replace an MCP server; a rename follows into the roles"}, s.updateMcpServer)
	huma.Register(api, huma.Operation{Tags: tags, OperationID: "delete-mcp-server", Method: "DELETE", Path: "/api/mcp-servers/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Delete an MCP server and take it off every role"}, s.deleteMcpServer)
}

// mcpChoices maps my MCP server names to whether each only reads (role validation).
func (s *Server) mcpChoices(ctx context.Context, userID string) (map[string]bool, error) {
	list, err := mcpservers.List(ctx, s.store.Pool, userID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(list))
	for _, m := range list {
		out[m.Name] = m.ReadOnly
	}
	return out, nil
}

func (s *Server) listMcpServers(ctx context.Context, _ *struct{}) (*mcpServersOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	list, err := mcpservers.List(ctx, s.store.Pool, p.User.ID)
	return &mcpServersOutput{Body: McpServersBody{Servers: list, Ready: s.vault.Ready()}}, err
}

func (s *Server) createMcpServer(ctx context.Context, in *mcpDraftInput) (*mcpServerOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	m, err := mcpservers.Create(ctx, s.store.Pool, s.vault, p.User.ID, in.Body)
	if err != nil {
		return nil, mcpError(err)
	}
	s.audit(ctx, p.User.ID, "mcp_server_create", "mcp_server", m.ID, map[string]string{"name": m.Name})
	return &mcpServerOutput{Body: m}, nil
}

func (s *Server) updateMcpServer(ctx context.Context, in *mcpUpdateInput) (*mcpServerOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	var m mcpservers.Server
	err = s.store.Tx(ctx, func(tx *store.Store) error {
		var err error
		m, err = mcpservers.Update(ctx, tx.Pool, s.vault, p.User.ID, in.ID, in.Body)
		return err
	})
	if err != nil {
		return nil, mcpError(err)
	}
	s.audit(ctx, p.User.ID, "mcp_server_update", "mcp_server", m.ID, map[string]string{"name": m.Name})
	return &mcpServerOutput{Body: m}, nil
}

func (s *Server) deleteMcpServer(ctx context.Context, in *mcpIDInput) (*struct{}, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(tx *store.Store) error { return mcpservers.Delete(ctx, tx.Pool, p.User.ID, in.ID) })
	if err != nil {
		return nil, mcpError(err)
	}
	s.audit(ctx, p.User.ID, "mcp_server_delete", "mcp_server", in.ID, nil)
	return nil, nil
}

func mcpError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, mcpservers.ErrNotFound):
		return failErr(http.StatusNotFound, "not_found", err)
	case errors.Is(err, credvault.ErrNoKey):
		return fail(http.StatusServiceUnavailable, "unavailable", "服务没有配置 AGENT_TEAMS_SECRET_KEYS，不能保存环境变量和请求头的值")
	case mcpservers.IsProblem(err):
		return failErr(http.StatusUnprocessableEntity, "validation", err)
	}
	return err
}
