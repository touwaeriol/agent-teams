package agentrun

import (
	"errors"
	"fmt"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// TestRequeueReason: the cause's reason is kept, with the note that the run reopens.
func TestRequeueReason(t *testing.T) {
	const plain = "没有可用节点，等节点恢复后重开"
	cases := []struct {
		name  string
		cause error
		want  string
	}{
		{"with a reason, wrapped", fmt.Errorf("send: %w", &orchestrator.NoNodeError{Reason: "没有可用的节点：n1：离线"}), "没有可用的节点：n1：离线。节点恢复后会重开"},
		{"no reason", &orchestrator.NoNodeError{}, plain},
		{"another error", errors.New("x"), plain},
	}
	for _, c := range cases {
		if got := requeueReason(c.cause); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
