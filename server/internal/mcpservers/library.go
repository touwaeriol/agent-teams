package mcpservers

import (
	"context"
	"encoding/json"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

const cols = `id, name, description, icon, transport, command, args, env, url, headers, sealed, read_only, created_at, updated_at`

// values are a server's env and header values, the part stored sealed.
type values struct {
	Env     map[string]string `json:"env,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

func (v values) empty() bool { return len(v.Env) == 0 && len(v.Headers) == 0 }

func scan(row interface{ Scan(...any) error }) (Server, error) {
	var s Server
	var args, env, headers []byte
	err := row.Scan(&s.ID, &s.Name, &s.Description, &s.Icon, &s.Transport, &s.Command, &args, &env, &s.URL, &headers, &s.sealed, &s.ReadOnly, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return s, err
	}
	s.Args = []string{}
	_ = json.Unmarshal(args, &s.Args)
	s.Env, s.Headers = masked(env), masked(headers)
	return s, nil
}

// masked turns the stored keys into the view's map (every value Masked).
func masked(raw []byte) map[string]string {
	keys := map[string]string{}
	_ = json.Unmarshal(raw, &keys)
	for k := range keys {
		keys[k] = Masked
	}
	return keys
}

// keysOf is what the env / headers columns store: the keys, values ”.
func keysOf(m map[string]string) []byte {
	out := make(map[string]string, len(m))
	for k := range m {
		out[k] = ""
	}
	raw, _ := json.Marshal(out)
	return raw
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

// Create adds a server (the draft is normalized and validated here); env and header values are
// sealed, so a server with any needs a ready vault.
func Create(ctx context.Context, db store.DB, v *credvault.Vault, userID string, d Draft) (Server, error) {
	if err := prepare(&d); err != nil {
		return Server{}, err
	}
	var n int
	if err := store.QueryRow(ctx, db, `SELECT count(*) FROM at_mcp_servers WHERE user_id = $1`, userID).Scan(&n); err != nil {
		return Server{}, err
	}
	if n >= MaxPerUser {
		return Server{}, problem(msg.K("最多 {n} 个 MCP 服务器"), "n", MaxPerUser)
	}
	id := store.NewID("mcp")
	sealed, err := seal(v, userID, id, values{Env: d.Env, Headers: d.Headers})
	if err != nil {
		return Server{}, err
	}
	s, err := scan(store.QueryRow(ctx, db, `INSERT INTO at_mcp_servers (id, user_id, name, description, icon, transport, command, args, env, url, headers, sealed, read_only)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING `+cols,
		id, userID, d.Name, d.Description, d.Icon, d.Transport, d.Command, argsOf(d.Args), keysOf(d.Env), d.URL, keysOf(d.Headers), sealed, d.ReadOnly))
	return s, duplicate(err, d.Name)
}

func prepare(d *Draft) error {
	Normalize(d)
	return Validate(*d)
}

func argsOf(args []string) []byte {
	if args == nil {
		args = []string{}
	}
	raw, _ := json.Marshal(args)
	return raw
}

func duplicate(err error, name string) error {
	if store.IsUnique(err) {
		return problem(msg.K("已经有叫 {name} 的 MCP 服务器了"), "name", name)
	}
	return err
}

// Update replaces a server; values sent as Masked keep the stored ones, and a rename follows into
// every role that ticked it. Call in a Tx.
func Update(ctx context.Context, db store.DB, v *credvault.Vault, userID, id string, d Draft) (Server, error) {
	if err := prepare(&d); err != nil {
		return Server{}, err
	}
	old, err := Get(ctx, db, userID, id)
	if err != nil {
		return Server{}, err
	}
	vals, err := keep(v, userID, old, values{Env: d.Env, Headers: d.Headers})
	if err != nil {
		return Server{}, err
	}
	sealed, err := seal(v, userID, id, vals)
	if err != nil {
		return Server{}, err
	}
	s, err := scan(store.QueryRow(ctx, db, `UPDATE at_mcp_servers SET name = $3, description = $4, icon = $5, transport = $6, command = $7, args = $8,
		env = $9, url = $10, headers = $11, sealed = $12, read_only = $13, updated_at = now() WHERE user_id = $1 AND id = $2 RETURNING `+cols,
		userID, id, d.Name, d.Description, d.Icon, d.Transport, d.Command, argsOf(d.Args), keysOf(vals.Env), d.URL, keysOf(vals.Headers), sealed, d.ReadOnly))
	if err != nil || old.Name == s.Name {
		return s, duplicate(err, d.Name)
	}
	_, err = store.Exec(ctx, db, `UPDATE at_roles SET mcp_servers = array_replace(mcp_servers, $2, $3)
		WHERE user_id = $1 AND $2 = ANY(mcp_servers)`, userID, old.Name, s.Name)
	return s, err
}

// keep fills the Masked values of next from the server's stored ones (a Masked key the server
// does not have is dropped).
func keep(v *credvault.Vault, userID string, old Server, next values) (values, error) {
	if !hasMasked(next.Env) && !hasMasked(next.Headers) {
		return next, nil
	}
	stored, err := old.open(v, userID)
	if err != nil {
		return next, err
	}
	return values{Env: merge(next.Env, stored.Env), Headers: merge(next.Headers, stored.Headers)}, nil
}

func hasMasked(m map[string]string) bool {
	for _, val := range m {
		if val == Masked {
			return true
		}
	}
	return false
}

func merge(next, stored map[string]string) map[string]string {
	out := make(map[string]string, len(next))
	for k, val := range next {
		if val != Masked {
			out[k] = val
		} else if s, ok := stored[k]; ok {
			out[k] = s
		}
	}
	return out
}

// seal is the sealed column for vals (nil when there are none).
func seal(v *credvault.Vault, userID, id string, vals values) ([]byte, error) {
	if vals.empty() {
		return nil, nil
	}
	if !v.Ready() {
		return nil, credvault.ErrNoKey
	}
	plain, _ := json.Marshal(vals)
	sealed, err := v.Seal(credvault.McpAAD(userID, id), plain)
	if err != nil {
		return nil, err
	}
	return json.Marshal(sealed)
}

// open is the server's stored env and header values.
func (s Server) open(v *credvault.Vault, userID string) (values, error) {
	var vals values
	if len(s.sealed) == 0 {
		return vals, nil
	}
	if !v.Ready() {
		return vals, credvault.ErrNoKey
	}
	var sealed credvault.Sealed
	if err := json.Unmarshal(s.sealed, &sealed); err != nil {
		return vals, err
	}
	plain, err := v.Open(credvault.McpAAD(userID, s.ID), sealed)
	if err != nil {
		return vals, err
	}
	return vals, json.Unmarshal(plain, &vals)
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

// Skipped is a ticked server a session does not get, and why (logged).
type Skipped struct {
	Name   string
	Reason string
}

// ForSession is what session.open.mcp_servers carries for a role's ticked servers: read-only
// sessions get only reading servers, and a server whose values do not open is skipped.
func ForSession(ctx context.Context, db store.DB, v *credvault.Vault, userID string, names []string, readOnly bool) (map[string]protocol.McpServer, []Skipped, error) {
	list, err := Named(ctx, db, userID, names)
	if err != nil || len(list) == 0 {
		return nil, nil, err
	}
	out := map[string]protocol.McpServer{}
	var skipped []Skipped
	for _, s := range list {
		if readOnly && !s.ReadOnly {
			skipped = append(skipped, Skipped{s.Name, "writing server, read-only session"})
			continue
		}
		vals, err := s.open(v, userID)
		if err != nil {
			skipped = append(skipped, Skipped{s.Name, "env / header values do not open: " + err.Error()})
			continue
		}
		out[s.Name] = s.session(vals)
	}
	return out, skipped, nil
}

func (s Server) session(vals values) protocol.McpServer {
	ro := s.ReadOnly
	srv := protocol.McpServer{Type: protocol.McpServerType(s.Transport), ReadOnly: &ro}
	if s.Transport == Stdio {
		cmd := s.Command
		srv.Command, srv.Args, srv.Env = &cmd, s.Args, vals.Env
		return srv
	}
	u := s.URL
	srv.URL, srv.Headers = &u, vals.Headers
	return srv
}
