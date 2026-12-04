package scheduler

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// TestWorking: with no work task moving, the note says what is under review or merging instead of
// "nobody works"; review gates are not work of their own.
func TestWorking(t *testing.T) {
	gate := core.Task{ID: "t3", Kind: "review", CreatedBy: "platform", Parent: "t1", Status: "pending"}
	cases := []struct {
		moving, tasks []core.Task
		want          string
	}{
		{nil, nil, "没有人在干活"},
		{nil, []core.Task{{ID: "t1", Status: "review"}, {ID: "t2", Status: "merging"}, gate}, "没有成员在干活，t1、t2 在审查或合并中"},
		{[]core.Task{{ID: "t4", Status: "pending"}}, nil, "没有人在干活（t4 等人领取）"},
		{[]core.Task{{ID: "t5", Status: "running", ClaimedBy: "dev-1"}}, nil, "只有 dev-1（t5）在干活"},
	}
	for _, c := range cases {
		if got := working(c.moving, c.tasks); got != c.want {
			t.Errorf("working = %q, want %q", got, c.want)
		}
	}
}
