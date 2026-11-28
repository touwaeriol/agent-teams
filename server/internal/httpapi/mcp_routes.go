package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/mcpservers"
	"github.com/touwaeriol/agent-teams/server/internal/secrets"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// McpServerView is one MCP server of my library with the roles that bring it and the secrets
// it names that I have not set.
type McpServerView struct {
	mcpservers.Server
	Roles          []string `json:"roles" doc:"Keys of my roles that tick it"`
	MissingSecrets []string `json:"missing_secrets" doc:"Secrets its settings name that I have not set: the server is left out of sessions until they are"`
}

// McpServersBody is GET /api/mcp-servers.
type McpServersBody struct {
	Servers []McpServerView `json:"servers"`
}

// SecretView is one of my secrets, without its value.
type SecretView struct {
	Name      string   `json:"name"`
	Set       bool     `json:"set" doc:"False: an MCP server names it but no value is stored yet"`
	UpdatedAt *string  `json:"updated_at,omitempty" required:"false"`
	UsedBy    []string `json:"used_by" doc:"MCP servers whose settings name it"`
}

// SecretsBody is GET /api/secrets.
type SecretsBody struct {
	Secrets []SecretView `json:"secrets"`
	Ready   bool         `json:"ready" doc:"False: the console has no AGENT_TEAMS_SECRET_KEYS, so secrets cannot be stored"`
}

type mcpServersOutput struct{ Body McpServersBody }
type mcpServerOutput struct{ Body McpServerView }
type mcpDraftInput struct{ Body mcpservers.Draft }
type mcpIDInput struct {
	ID string `path:"id" maxLength:"64"`
}
type mcpUpdateInput struct {
	ID   string `path:"id" maxLength:"64"`
	Body mcpservers.Draft
}
type secretsOutput struct{ Body SecretsBody }
type secretNameInput struct {
	Name string `path:"name" maxLength:"64"`
}
type secretPutInput struct {
	Name string `path:"name" maxLength:"64"`
	Body struct {
		Value string `json:"value" maxLength:"16384" doc:"Stored sealed; never returned"`
	}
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
	huma.Register(api, huma.Operation{Tags: tags, OperationID: "list-secrets", Method: "GET", Path: "/api/secrets",
		Summary: "My secrets (names only) and the ones my MCP servers name but I have not set"}, s.listSecrets)
	huma.Register(api, huma.Operation{Tags: tags, OperationID: "put-secret", Method: "PUT", Path: "/api/secrets/{name}", DefaultStatus: http.StatusNoContent,
		Summary: "Set or replace a secret's value"}, s.putSecret)
	huma.Register(api, huma.Operation{Tags: tags, OperationID: "delete-secret", Method: "DELETE", Path: "/api/secrets/{name}", DefaultStatus: http.StatusNoContent,
		Summary: "Delete a secret"}, s.deleteSecret)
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

func (s *Server) mcpViews(ctx context.Context, userID string, list []mcpservers.Server) ([]McpServerView, error) {
	have, err := secretNames(ctx, s.store.Pool, userID)
	if err != nil {
		return nil, err
	}
	rows, err := store.Query(ctx, s.store.Pool, `SELECT role, mcp_servers FROM at_roles WHERE user_id = $1 AND project_id IS NULL ORDER BY sort`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byServer := map[string][]string{}
	for rows.Next() {
		var role string
		var picks store.TextArray
		if err := rows.Scan(&role, &picks); err != nil {
			return nil, err
		}
		for _, name := range picks {
			byServer[name] = append(byServer[name], role)
		}
	}
	out := make([]McpServerView, 0, len(list))
	for _, m := range list {
		v := McpServerView{Server: m, Roles: nonNilStrings(byServer[m.Name]), MissingSecrets: []string{}}
		for _, ref := range m.SecretRefs() {
			if !have[ref] {
				v.MissingSecrets = append(v.MissingSecrets, ref)
			}
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func secretNames(ctx context.Context, db store.DB, userID string) (map[string]bool, error) {
	list, err := secrets.List(ctx, db, userID)
	out := map[string]bool{}
	for _, sec := range list {
		out[sec.Name] = true
	}
	return out, err
}

func (s *Server) listMcpServers(ctx context.Context, _ *struct{}) (*mcpServersOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	list, err := mcpservers.List(ctx, s.store.Pool, p.User.ID)
	if err != nil {
		return nil, err
	}
	views, err := s.mcpViews(ctx, p.User.ID, list)
	return &mcpServersOutput{Body: McpServersBody{Servers: views}}, err
}

func (s *Server) oneMcpView(ctx context.Context, userID string, m mcpservers.Server) (*mcpServerOutput, error) {
	views, err := s.mcpViews(ctx, userID, []mcpservers.Server{m})
	if err != nil {
		return nil, err
	}
	return &mcpServerOutput{Body: views[0]}, nil
}

func (s *Server) createMcpServer(ctx context.Context, in *mcpDraftInput) (*mcpServerOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	m, err := mcpservers.Create(ctx, s.store.Pool, p.User.ID, in.Body)
	if err != nil {
		return nil, mcpError(err)
	}
	s.audit(ctx, p.User.ID, "mcp_server_create", "mcp_server", m.ID, map[string]string{"name": m.Name})
	return s.oneMcpView(ctx, p.User.ID, m)
}

func (s *Server) updateMcpServer(ctx context.Context, in *mcpUpdateInput) (*mcpServerOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	var m mcpservers.Server
	err = s.store.Tx(ctx, func(tx *store.Store) error {
		var err error
		m, err = mcpservers.Update(ctx, tx.Pool, p.User.ID, in.ID, in.Body)
		return err
	})
	if err != nil {
		return nil, mcpError(err)
	}
	return s.oneMcpView(ctx, p.User.ID, m)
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
		return fail(http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, secrets.ErrNotFound):
		return fail(http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, credvault.ErrNoKey):
		return fail(http.StatusServiceUnavailable, "unavailable", "服务没有配置 AGENT_TEAMS_SECRET_KEYS，不能保存密钥")
	case mcpservers.IsProblem(err), secrets.IsProblem(err):
		return fail(http.StatusUnprocessableEntity, "validation", err.Error())
	}
	return err
}

func (s *Server) listSecrets(ctx context.Context, _ *struct{}) (*secretsOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	stored, err := secrets.List(ctx, s.store.Pool, p.User.ID)
	if err != nil {
		return nil, err
	}
	servers, err := mcpservers.List(ctx, s.store.Pool, p.User.ID)
	if err != nil {
		return nil, err
	}
	return &secretsOutput{Body: SecretsBody{Secrets: secretViews(stored, servers), Ready: s.vault.Ready()}}, nil
}

// secretViews lists the stored secrets, then the names servers use that are not stored.
func secretViews(stored []secrets.Secret, servers []mcpservers.Server) []SecretView {
	usedBy := map[string][]string{}
	var order []string
	for _, m := range servers {
		for _, ref := range m.SecretRefs() {
			if _, seen := usedBy[ref]; !seen {
				order = append(order, ref)
			}
			usedBy[ref] = append(usedBy[ref], m.Name)
		}
	}
	out := []SecretView{}
	set := map[string]bool{}
	for _, sec := range stored {
		at := sec.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z")
		out = append(out, SecretView{Name: sec.Name, Set: true, UpdatedAt: &at, UsedBy: nonNilStrings(usedBy[sec.Name])})
		set[sec.Name] = true
	}
	for _, name := range order {
		if !set[name] {
			out = append(out, SecretView{Name: name, UsedBy: usedBy[name]})
		}
	}
	return out
}

func (s *Server) putSecret(ctx context.Context, in *secretPutInput) (*struct{}, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := secrets.Put(ctx, s.store.Pool, s.vault, p.User.ID, in.Name, in.Body.Value); err != nil {
		return nil, mcpError(err)
	}
	s.audit(ctx, p.User.ID, "secret_put", "secret", in.Name, nil)
	return nil, nil
}

func (s *Server) deleteSecret(ctx context.Context, in *secretNameInput) (*struct{}, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := secrets.Delete(ctx, s.store.Pool, p.User.ID, in.Name); err != nil {
		return nil, mcpError(err)
	}
	s.audit(ctx, p.User.ID, "secret_delete", "secret", in.Name, nil)
	return nil, nil
}
