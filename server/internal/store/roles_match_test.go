package store

import (
	"slices"
	"testing"
)

// TestMatchAgents: an agent binding matches an id first, then the first agent of a runtime; a model
// keeps the agents whose runtime can run it (#93).
func TestMatchAgents(t *testing.T) {
	list := []RoleAgent{{ID: "claude", Runtime: "claude"}, {ID: "codex-1", Runtime: "codex"}, {ID: "codex", Runtime: "claude"},
		{ID: "codex-2", Runtime: "codex"}}
	ids := func(as []RoleAgent) []string {
		var out []string
		for _, a := range as {
			out = append(out, a.ID)
		}
		return out
	}
	cases := []struct {
		agent, model string
		want         []string
	}{
		{"", "", []string{"claude", "codex-1", "codex", "codex-2"}},
		{"codex-2", "", []string{"codex-2"}},
		{"codex", "", []string{"codex"}}, // an id wins over a runtime of that name
		{"claude", "", []string{"claude"}},
		{"antigravity", "", nil},
		{"", "gpt-5.5", []string{"codex-1", "codex-2"}},
		{"codex-1", "claude-opus-5-5", nil},
	}
	for _, c := range cases {
		if got := ids(MatchAgents(list, c.agent, c.model)); !slices.Equal(got, c.want) {
			t.Errorf("%q/%q: %v, want %v", c.agent, c.model, got, c.want)
		}
	}
}
