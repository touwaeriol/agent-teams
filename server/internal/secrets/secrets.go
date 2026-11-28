// Package secrets keeps a user's named secrets (at_secrets, docs/v2/mcp-servers.md): tokens and
// passwords that MCP server settings name as ${secret:NAME}. Values are sealed with credvault and
// never leave the console except inside the session.open that needs them.
package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/store"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// Limits.
const (
	MaxPerUser    = 100
	MaxValueBytes = 16 << 10
)

var (
	namePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	refPattern  = regexp.MustCompile(`\$\{secret:([A-Z][A-Z0-9_]{0,63})\}`)
	// ErrNotFound is a secret the user does not have.
	ErrNotFound = msg.Err("没有这个密钥")
)

// Secret is a stored secret without its value.
type Secret struct {
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Problem is a value the user has to fix.
type Problem struct{ text msg.Text }

func (p *Problem) Error() string { return p.text.String() }

// Msg is the translatable message (msg.Of).
func (p *Problem) Msg() msg.Text { return p.text }

// IsProblem reports whether err is a validation failure.
func IsProblem(err error) bool {
	var p *Problem
	return errors.As(err, &p)
}

func problem(key string, kv ...any) error { return &Problem{msg.T(key, kv...)} }

// ValidName reports whether name is a secret name (upper-case letters, digits, underscores).
func ValidName(name string) bool { return namePattern.MatchString(name) }

// Refs lists the secret names a value refers to as ${secret:NAME}, in order, once each.
func Refs(values ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range values {
		for _, m := range refPattern.FindAllStringSubmatch(v, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, m[1])
			}
		}
	}
	return out
}

// Expand replaces every ${secret:NAME} in v with its value; missing lists names vals lacks (left as is).
func Expand(v string, vals map[string]string) (out string, missing []string) {
	out = refPattern.ReplaceAllStringFunc(v, func(ref string) string {
		name := refPattern.FindStringSubmatch(ref)[1]
		val, ok := vals[name]
		if !ok {
			missing = append(missing, name)
			return ref
		}
		return val
	})
	return out, missing
}

// List returns the user's secrets by name.
func List(ctx context.Context, db store.DB, userID string) ([]Secret, error) {
	rows, err := store.Query(ctx, db, `SELECT name, updated_at FROM at_secrets WHERE user_id = $1 ORDER BY name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Secret{}
	for rows.Next() {
		var s Secret
		if err := rows.Scan(&s.Name, &s.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Put creates or replaces a secret's value.
func Put(ctx context.Context, db store.DB, v *credvault.Vault, userID, name, value string) (Secret, error) {
	if !v.Ready() {
		return Secret{}, credvault.ErrNoKey
	}
	if err := check(name, value); err != nil {
		return Secret{}, err
	}
	var n int
	if err := store.QueryRow(ctx, db, `SELECT count(*) FROM at_secrets WHERE user_id = $1 AND name <> $2`, userID, name).Scan(&n); err != nil {
		return Secret{}, err
	}
	if n >= MaxPerUser {
		return Secret{}, problem("最多 {n} 个密钥", "n", MaxPerUser)
	}
	sealed, err := v.Seal(credvault.SecretAAD(userID, name), []byte(value))
	if err != nil {
		return Secret{}, err
	}
	raw, _ := json.Marshal(sealed)
	s := Secret{Name: name}
	err = store.QueryRow(ctx, db, `INSERT INTO at_secrets (id, user_id, name, sealed) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, name) DO UPDATE SET sealed = EXCLUDED.sealed, updated_at = now()
		RETURNING updated_at`, store.NewID("sec"), userID, name, raw).Scan(&s.UpdatedAt)
	return s, err
}

func check(name, value string) error {
	switch {
	case !ValidName(name):
		return problem("密钥名只能用大写字母、数字和下划线，以字母开头，最长 64 个字符")
	case value == "":
		return problem("密钥的值不能为空")
	case len(value) > MaxValueBytes:
		return problem("密钥的值最长 {n} KB", "n", MaxValueBytes>>10)
	case !utf8.ValidString(value):
		return problem("密钥的值必须是文本")
	}
	return nil
}

// Delete removes a secret.
func Delete(ctx context.Context, db store.DB, userID, name string) error {
	tag, err := store.Exec(ctx, db, `DELETE FROM at_secrets WHERE user_id = $1 AND name = $2`, userID, name)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Values opens the named secrets the user has (names without a secret are left out).
func Values(ctx context.Context, db store.DB, v *credvault.Vault, userID string, names []string) (map[string]string, error) {
	out := map[string]string{}
	if len(names) == 0 {
		return out, nil
	}
	rows, err := store.Query(ctx, db, `SELECT name, sealed FROM at_secrets WHERE user_id = $1 AND name = ANY($2)`, userID, store.TextArray(names))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var raw []byte
		if err := rows.Scan(&name, &raw); err != nil {
			return nil, err
		}
		val, err := open(v, userID, name, raw)
		if err != nil {
			return nil, fmt.Errorf("secret %s: %w", name, err)
		}
		out[name] = val
	}
	return out, rows.Err()
}

func open(v *credvault.Vault, userID, name string, raw []byte) (string, error) {
	var sealed credvault.Sealed
	if err := json.Unmarshal(raw, &sealed); err != nil {
		return "", err
	}
	plain, err := v.Open(credvault.SecretAAD(userID, name), sealed)
	return string(plain), err
}
