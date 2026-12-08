package orchestrator

import (
	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// FeatureSessionCompact is the hello feature of daemons that run session.compact (shared-members.md
// §5.3). Their context_usage needs no check: a daemon without it reports no context, so only the
// task count clears.
const FeatureSessionCompact = "session_compact"

// wireCloseReason is the session.close reason the node is sent.
func wireCloseReason(reason string) string {
	switch reason {
	case CloseRuntimeError:
		return string(protocol.SessionCloseReasonNodeMove) // the protocol has no runtime_error
	case CloseModelSwitch:
		return string(protocol.SessionCloseReasonEmployeeRemoved) // nor model_switch: the session ends for good
	}
	return reason
}

// sessionContext is session.open's context: the role's limit, in-task percentage and focus, and
// the window the employee's last session of the runtime reported (window_tokens: Codex caps the
// limit at it, and without a limit both runtimes take the percentage of it).
func sessionContext(r store.Role, window *int) *protocol.SessionOpenContext {
	if r.ContextLimit == nil && r.CompactInTaskPct == nil && r.CompactFocus == "" {
		return nil
	}
	c := &protocol.SessionOpenContext{LimitTokens: r.ContextLimit, InTaskPct: r.CompactInTaskPct, WindowTokens: window}
	if r.CompactFocus != "" {
		c.Focus = &r.CompactFocus
	}
	return c
}
