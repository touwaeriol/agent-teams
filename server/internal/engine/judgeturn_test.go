package engine

import (
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
)

// TestJudgeTurn: cancelled and interrupted turns are cut; an error flag, an error subtype or a
// synthetic reply fails the turn; success, or no subtype at all (older daemons), ended normally.
func TestJudgeTurn(t *testing.T) {
	yes, no := true, false
	str := func(s string) *string { return &s }
	cases := []struct {
		name string
		ev   protocol.SessionEvent
		want turnVerdict
	}{
		{"success", protocol.SessionEvent{ResultSubtype: str("success"), IsError: &no, Model: str("claude-opus-5-5")}, turnDone},
		{"older daemon: no subtype", protocol.SessionEvent{}, turnDone},
		{"Antigravity cancelled", protocol.SessionEvent{ResultSubtype: str("cancelled")}, turnCut},
		{"Codex interrupted", protocol.SessionEvent{ResultSubtype: str("interrupted"), IsError: &no}, turnCut},
		{"Claude model error: success with is_error", protocol.SessionEvent{ResultSubtype: str("success"), IsError: &yes}, turnFailed},
		{"Claude error_during_execution", protocol.SessionEvent{ResultSubtype: str("error_during_execution"), IsError: &yes}, turnFailed},
		{"Codex failed", protocol.SessionEvent{ResultSubtype: str("failed"), IsError: &yes}, turnFailed},
		{"Antigravity error", protocol.SessionEvent{ResultSubtype: str("error"), IsError: &yes}, turnFailed},
		{"max turns without the flag", protocol.SessionEvent{ResultSubtype: str("error_max_turns")}, turnFailed},
		{"synthetic reply", protocol.SessionEvent{ResultSubtype: str("success"), IsError: &no, Model: str(syntheticModel)}, turnFailed},
	}
	for _, c := range cases {
		if got := judgeTurn(&c.ev); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}
