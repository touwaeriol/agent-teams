// Package mcpservers is the user's library of standalone MCP servers (at_mcp_servers,
// docs/v2/mcp-servers.md). Roles tick them by name (at_roles.mcp_servers); session open sends the
// ticked ones in session.open.mcp_servers. Env and header values are sealed and never returned.
package mcpservers

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/touwaeriol/agent-teams/server/internal/icon"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// Masked stands for a stored env or header value: views show it, and a draft that sends it back
// keeps the stored value.
const Masked = "••••••"

// Transports.
const (
	Stdio = "stdio"
	HTTP  = "http"
	SSE   = "sse"
)

// Limits.
const (
	MaxPerUser    = 50
	MaxPerRole    = 16
	MaxArgs       = 40
	MaxPairs      = 30
	MaxValueRunes = 4000
	MaxDescRunes  = 500
)

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	keyPattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,127}$`)
	// ErrNotFound is a server the user does not have.
	ErrNotFound = msg.Err("没有这个 MCP 服务器")
)

// Server is one MCP server of the user's library.
type Server struct {
	ID          string            `json:"id"`
	Name        string            `json:"name" doc:"Its tools show as mcp__<name>__<tool>"`
	Description string            `json:"description"`
	Icon        string            `json:"icon" doc:"'' (a letter tile) or a data: URL of a small image"`
	Transport   string            `json:"transport" enum:"stdio,http,sse"`
	Command     string            `json:"command" doc:"stdio: the program the node runs"`
	Args        []string          `json:"args"`
	Env         map[string]string `json:"env" doc:"stdio: environment; every value shows as ••••••"`
	URL         string            `json:"url" doc:"http / sse: the server's address"`
	Headers     map[string]string `json:"headers" doc:"http / sse: request headers; every value shows as ••••••"`
	ReadOnly    bool              `json:"read_only" doc:"Only reads: leads (read-only sessions) get only these, with their tools pre-approved"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
	sealed      []byte            // the env and header values, a credvault envelope (nil without any)
}

// Draft is what the user saves.
type Draft struct {
	Name        string            `json:"name" maxLength:"48"`
	Description string            `json:"description,omitempty" required:"false"`
	Icon        string            `json:"icon,omitempty" required:"false" maxLength:"360000"`
	Transport   string            `json:"transport" enum:"stdio,http,sse"`
	Command     string            `json:"command,omitempty" required:"false"`
	Args        []string          `json:"args,omitempty" required:"false"`
	Env         map[string]string `json:"env,omitempty" required:"false" doc:"Stored sealed; •••••• keeps the stored value"`
	URL         string            `json:"url,omitempty" required:"false"`
	Headers     map[string]string `json:"headers,omitempty" required:"false" doc:"Stored sealed; •••••• keeps the stored value"`
	ReadOnly    bool              `json:"read_only,omitempty" required:"false"`
}

// Problem is a draft the user has to fix.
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

// ValidName reports whether name may name a server (never platform or plugin_*, which the
// sessions already use).
func ValidName(name string) bool {
	return namePattern.MatchString(name) && name != "platform" && !strings.HasPrefix(name, "plugin_")
}

// Normalize trims the draft and drops the fields its transport does not use.
func Normalize(d *Draft) {
	d.Name = strings.TrimSpace(d.Name)
	d.Description = strings.TrimSpace(d.Description)
	d.Command = strings.TrimSpace(d.Command)
	d.URL = strings.TrimSpace(d.URL)
	if d.Transport == Stdio {
		d.URL, d.Headers = "", nil
		return
	}
	d.Command, d.Args, d.Env = "", nil, nil
}

// Validate checks a normalized draft.
func Validate(d Draft) error {
	checks := []func(Draft) error{checkName, checkIcon, checkTransport, checkPairs}
	for _, c := range checks {
		if err := c(d); err != nil {
			return err
		}
	}
	return nil
}

func checkName(d Draft) error {
	switch {
	case !ValidName(d.Name):
		return problem("名称只能用小写字母、数字、- 和 _，以字母或数字开头，最长 48 个字符，不能叫 platform 或以 plugin_ 开头")
	case utf8.RuneCountInString(d.Description) > MaxDescRunes:
		return problem("说明最长 {n} 个字", "n", MaxDescRunes)
	}
	return nil
}

func checkIcon(d Draft) error {
	if err := icon.Check(d.Icon); err != nil {
		return &Problem{msg.Of(err)}
	}
	return nil
}

func checkTransport(d Draft) error {
	switch d.Transport {
	case Stdio:
		if d.Command == "" {
			return problem("要填在节点上运行的命令")
		}
		if len(d.Args) > MaxArgs {
			return problem("参数最多 {n} 个", "n", MaxArgs)
		}
		return checkValues(append([]string{d.Command}, d.Args...))
	case HTTP, SSE:
		u, err := url.Parse(d.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return problem("网址要以 http:// 或 https:// 开头")
		}
		return nil
	}
	return problem("连接方式只能是 stdio、http 或 sse")
}

func checkPairs(d Draft) error {
	for label, m := range map[string]map[string]string{msg.K("环境变量"): d.Env, msg.K("请求头"): d.Headers} {
		if len(m) > MaxPairs {
			return problem("{what}最多 {n} 个", "what", msg.T(label), "n", MaxPairs)
		}
		for k, v := range m {
			if !keyPattern.MatchString(k) {
				return problem("{what}名 {name} 不合法", "what", msg.T(label), "name", k)
			}
			if err := checkValues([]string{v}); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkValues(vals []string) error {
	for _, v := range vals {
		if utf8.RuneCountInString(v) > MaxValueRunes || strings.ContainsRune(v, 0) {
			return problem("单个值最长 {n} 个字符", "n", MaxValueRunes)
		}
	}
	return nil
}
