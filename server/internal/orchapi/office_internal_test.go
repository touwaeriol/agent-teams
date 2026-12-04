package orchapi

import "testing"

// TestUpstreamState: a locked card names where each unfinished dependency stands.
func TestUpstreamState(t *testing.T) {
	cases := []struct {
		status      string
		gate, merge bool
		want        string
	}{
		{"", false, false, "missing"},
		{"pending", false, false, "pending"},
		{"claimed", false, false, "running"},
		{"running", false, false, "running"},
		{"review", true, false, "reviewing"},
		{"review", false, false, "awaiting_merge"},
		{"decision", true, false, "deciding"},
		{"merging", false, false, "merging"},
		{"blocked", false, true, "merge_failed"},
		{"blocked", false, false, "blocked"},
		{"failed", false, false, "failed"},
	}
	for _, c := range cases {
		if got := upstreamState(c.status, c.gate, c.merge); got != c.want {
			t.Errorf("upstreamState(%q, %v, %v) = %q, want %q", c.status, c.gate, c.merge, got, c.want)
		}
	}
}
