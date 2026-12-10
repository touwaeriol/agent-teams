package roles

import (
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Bounds of an auto-compaction threshold (tokens, #157): a session starts with 15–25K of prompt and
// tools and Claude's compaction window is at least 100K, so a lower one leaves no room for work.
const (
	MinCompactAt = 100000
	MaxCompactAt = 10000000
)

// MaxFocus is how long compact_focus may be (characters).
const MaxFocus = 2000

// DevFocus is what a writing member's compaction keeps by default (shared-members.md §5.2).
const DevFocus = "保留当前任务 id、分支、改过的文件、做过的决定、还没做完的事和已知的坑"

// normalizeContext gives a new writing member without any setting the default focus.
func normalizeContext(r *store.Role) {
	if r.ID == "" && r.Tier == Member && (r.ReadOnly == nil || !*r.ReadOnly) && r.CompactAtTokens == nil && r.CompactFocus == "" {
		r.CompactFocus = DevFocus
	}
}

func badCompactAt(v *int) bool { return v != nil && (*v < MinCompactAt || *v > MaxCompactAt) }

var compactAtText = msg.T("自动压缩阈值在 100000 到 10000000 token 之间")

func contextChecks(r *store.Role) []check {
	return []check{
		{"compact_at_tokens", badCompactAt(r.CompactAtTokens), compactAtText},
		{"compact_focus", len([]rune(r.CompactFocus)) > MaxFocus, msg.T("压缩重点最多 2000 字")},
	}
}

// ValidateDefaults checks the user's role defaults (PUT /api/roles defaults).
func ValidateDefaults(d store.RoleDefaults) []Problem {
	if !badCompactAt(d.CompactAtTokens) {
		return nil
	}
	t := compactAtText
	return []Problem{{Path: "defaults.compact_at_tokens", Message: t.String(), Text: &t}}
}

func ptr[T any](v T) *T { return &v }

// yamlContext is a role's context: block in the YAML view. The retired keys of older exports are
// read and ignored.
type yamlContext struct {
	CompactAtTokens *int   `yaml:"compact_at_tokens,omitempty"`
	Focus           string `yaml:"focus,omitempty"`
	Limit           *int   `yaml:"limit,omitempty"`
	BetweenPct      *int   `yaml:"compact_between_pct,omitempty"`
	InTaskPct       *int   `yaml:"compact_in_task_pct,omitempty"`
	ClearAfter      *int   `yaml:"clear_after_tasks,omitempty"`
}

func contextFromYAML(y *yamlContext, r *store.Role) {
	if y != nil {
		r.CompactAtTokens, r.CompactFocus = y.CompactAtTokens, y.Focus
	}
}

// contextToYAML is nil for a role without settings.
func contextToYAML(r store.Role) *yamlContext {
	if r.CompactAtTokens == nil && r.CompactFocus == "" {
		return nil
	}
	return &yamlContext{CompactAtTokens: r.CompactAtTokens, Focus: r.CompactFocus}
}
