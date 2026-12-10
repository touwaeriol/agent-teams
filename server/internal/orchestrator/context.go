package orchestrator

import (
	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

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

// sessionContext is session.open's context: the auto-compaction threshold (the role's, else the
// user's default; neither = the runtime's default, nothing sent) and the role's focus.
func sessionContext(r store.Role, defaults store.RoleDefaults) *protocol.SessionOpenContext {
	at := r.CompactAtTokens
	if at == nil {
		at = defaults.CompactAtTokens
	}
	if at == nil && r.CompactFocus == "" {
		return nil
	}
	c := &protocol.SessionOpenContext{CompactAtTokens: at}
	if r.CompactFocus != "" {
		c.Focus = &r.CompactFocus
	}
	return c
}
