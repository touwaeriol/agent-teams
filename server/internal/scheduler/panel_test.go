package scheduler

import (
	"errors"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// TestGroupInPanel: a read error passes through (no index into an empty list), no panel passes,
// the latest panel branch names the refusal.
func TestGroupInPanel(t *testing.T) {
	boom := errors.New("boom")
	if err := groupInPanel("g1", nil, boom); err != boom {
		t.Fatalf("read error: %v", err)
	}
	if err := groupInPanel("g1", nil, nil); err != nil {
		t.Fatalf("no panel: %v", err)
	}
	ps := []core.Panel{{Branch: "panel/1/g1", State: core.PanelMerged}, {Branch: "panel/1/m2", State: core.PanelOpen}}
	if err := groupInPanel("g1", ps, nil); !errors.Is(err, ErrGroupRule) || !strings.Contains(err.Error(), "panel/1/m2") {
		t.Fatalf("latest panel: %v", err)
	}
}
