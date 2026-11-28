package mcpservers

import (
	"context"
	"encoding/json"
	"sort"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/secrets"
	"github.com/touwaeriol/agent-teams/server/internal/store"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

const cols = `id, name, description, transport, command, args, env, url, headers, read_only, created_at, updated_at`

func secretRefs(vals ...string) []string { return secrets.Refs(vals...) }

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func scan(row interface{ Scan(...any) error }) (Server, error) {
	var s Server
	var args, env, headers []byte
	err := row.Scan(&s.ID, &s.Name, &s.Description, &s.Transport, &s.Command, &args, &env, &s.URL, &headers, &s.ReadOnly, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return s, err
	}
	s.Args, s.Env, s.Headers = []string{}, map[string]string{}, map[string]string{}
	_ = json.Unmarshal(args, &s.Args)
	_ = json.Unmarshal(env, &s.Env)
	_ = json.Unmarshal(headers, &s.Headers)
	return s, nil
}

func list(ctx context.Context, db store.DB, where string, args ...any) ([]Server, error) {
	rows, err := store.Query(ctx, db, `SELECT `+cols+` FROM at_mcp_servers WHERE `+where+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Server{}
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// List returns the user's servers by name.
func List(ctx context.Context, db store.DB, userID string) ([]Server, error) {
	return list(ctx, db, `user_id = $1`, userID)
}

// Named returns the user's servers among names (unknown names are left out).
func Named(ctx context.Context, db store.DB, userID string, names []string) ([]Server, error) {
	if len(names) == 0 {
		return []Server{}, nil
	}
	return list(ctx, db, `user_id = $1 AND name = ANY($2)`, userID, store.TextArray(names))
}

// Get loads one of the user's servers.
func Get(ctx context.Context, db store.DB, userID, id string) (Server, error) {
	s, err := scan(store.QueryRow(ctx, db, `SELECT `+cols+` FROM at_mcp_servers WHERE user_id = $1 AND id = $2`, userID, id))
	if store.IsNoRows(err) {
		return s, ErrNotFound
	}
	return s, err
}

func jsonOf(v any, empty string) []byte {
	raw, _ := json.Marshal(v)
	if string(raw) == "null" {
		return []byte(empty)
	}
	return raw
}

// Create adds a server (the draft is normalized and validated here).
func Create(ctx context.Context, db store.DB, userID string, d Draft) (Server, error) {
	Normalize(&d)
	if err := Validate(d); err != nil {
		return Server{}, err
	}
	var n int
	if err := store.QueryRow(ctx, db, `SELECT count(*) FROM at_mcp_servers WHERE user_id = $1`, userID).Scan(&n); err != nil {
		return Server{}, err
	}
	if n >= MaxPerUser {
		return Server{}, problem(msg.K("最多 {n} 个 MCP 服务器"), "n", MaxPerUser)
	}
	s, err := scan(store.QueryRow(ctx, db, `INSERT INTO at_mcp_servers (id, user_id, name, description, transport, command, args, env, url, headers, read_only)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING `+cols,
		store.NewID("mcp"), userID, d.Name, d.Description, d.Transport, d.Command, jsonOf(d.Args, "[]"), jsonOf(d.Env, "{}"), d.URL, jsonOf(d.Headers, "{}"), d.ReadOnly))
	return s, duplicate(err, d.Name)
}

func duplicate(err error, name string) error {
	if store.IsUnique(err) {
		return problem(msg.K("已经有叫 {name} 的 MCP 服务器了"), "name", name)
	}
	return err
}

// Update replaces a server; a rename follows into every role that ticked it. Call in a Tx.
func Update(ctx context.Context, db store.DB, userID, id string, d Draft) (Server, error) {
	Normalize(&d)
	if err := Validate(d); err != nil {
		return Server{}, err
	}
	old, err := Get(ctx, db, userID, id)
	if err != nil {
		return Server{}, err
	}
	s, err := scan(store.QueryRow(ctx, db, `UPDATE at_mcp_servers SET name = $3, description = $4, transport = $5, command = $6, args = $7, env = $8,
		url = $9, headers = $10, read_only = $11, updated_at = now() WHERE user_id = $1 AND id = $2 RETURNING `+cols,
		userID, id, d.Name, d.Description, d.Transport, d.Command, jsonOf(d.Args, "[]"), jsonOf(d.Env, "{}"), d.URL, jsonOf(d.Headers, "{}"), d.ReadOnly))
	if err != nil {
		return s, duplicate(err, d.Name)
	}
	if old.Name != s.Name {
		_, err = store.Exec(ctx, db, `UPDATE at_roles SET mcp_servers = array_replace(mcp_servers, $2, $3)
			WHERE user_id = $1 AND $2 = ANY(mcp_servers)`, userID, old.Name, s.Name)
	}
	return s, err
}

// Delete removes a server and takes it off every role. Call in a Tx.
func Delete(ctx context.Context, db store.DB, userID, id string) error {
	var name string
	err := store.QueryRow(ctx, db, `DELETE FROM at_mcp_servers WHERE user_id = $1 AND id = $2 RETURNING name`, userID, id).Scan(&name)
	if store.IsNoRows(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	_, err = store.Exec(ctx, db, `UPDATE at_roles SET mcp_servers = array_remove(mcp_servers, $2)
		WHERE user_id = $1 AND $2 = ANY(mcp_servers)`, userID, name)
	return err
}

// Skipped is a ticked server a session does not get, and why (shown to the user).
type Skipped struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// ForSession is what session.open.mcp_servers carries for a role's ticked servers: readOnly
// sessions get only reading servers; ${secret:NAME} is replaced, and a server whose secret is
// missing or does not open is skipped.
func ForSession(ctx context.Context, db store.DB, v *credvault.Vault, userID string, names []string, readOnly bool) (map[string]protocol.McpServer, []Skipped, error) {
	list, err := Named(ctx, db, userID, names)
	if err != nil || len(list) == 0 {
		return nil, nil, err
	}
	var refs []string
	for _, s := range list {
		refs = append(refs, s.SecretRefs()...)
	}
	vals := map[string]string{}
	if len(refs) > 0 && v.Ready() {
		if vals, err = secrets.Values(ctx, db, v, userID, refs); err != nil {
			return nil, nil, err
		}
	}
	out := map[string]protocol.McpServer{}
	var skipped []Skipped
	for _, s := range list {
		if readOnly && !s.ReadOnly {
			skipped = append(skipped, Skipped{s.Name, "可写的 MCP 服务器不给只读会话"})
			continue
		}
		srv, missing := s.session(vals)
		if len(missing) > 0 {
			skipped = append(skipped, Skipped{s.Name, "缺少密钥 " + missing[0]})
			continue
		}
		out[s.Name] = srv
	}
	return out, skipped, nil
}

func (s Server) session(vals map[string]string) (protocol.McpServer, []string) {
	var missing []string
	sub := func(v string) string {
		out, m := secrets.Expand(v, vals)
		missing = append(missing, m...)
		return out
	}
	subMap := func(m map[string]string) map[string]string {
		if len(m) == 0 {
			return nil
		}
		out := make(map[string]string, len(m))
		for k, v := range m {
			out[k] = sub(v)
		}
		return out
	}
	ro := s.ReadOnly
	srv := protocol.McpServer{Type: protocol.McpServerType(s.Transport), ReadOnly: &ro}
	if s.Transport == Stdio {
		cmd := sub(s.Command)
		srv.Command = &cmd
		for _, a := range s.Args {
			srv.Args = append(srv.Args, sub(a))
		}
		srv.Env = subMap(s.Env)
		return srv, missing
	}
	u := sub(s.URL)
	srv.URL = &u
	srv.Headers = subMap(s.Headers)
	return srv, missing
}
