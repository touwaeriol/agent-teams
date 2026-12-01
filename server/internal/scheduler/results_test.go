package scheduler

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// TestHasCommits: a task read back from the database has a non-nil empty Pushed; a legacy record
// with only a head sha still has commits to merge.
func TestHasCommits(t *testing.T) {
	cases := []struct {
		task core.Task
		want bool
	}{
		{core.Task{Pushed: map[string]string{}}, false},
		{core.Task{}, false},
		{core.Task{Pushed: map[string]string{}, HeadSHA: "abc"}, true},
		{core.Task{Pushed: map[string]string{"o/r": "abc"}, HeadSHA: "abc"}, true},
	}
	for i, c := range cases {
		if got := hasCommits(c.task); got != c.want {
			t.Errorf("case %d: hasCommits = %v, want %v", i, got, c.want)
		}
	}
}
