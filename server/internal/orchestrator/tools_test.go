package orchestrator

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// TestMissingTools: what session.open carried decides; a session from before that was kept goes by its
// report, and one whose runtime names no platform tool (or not our way) is never taken for outdated.
func TestMissingTools(t *testing.T) {
	coord := core.Employee{Tier: "coordinator"}
	specs, err := platformTools(coord)
	if err != nil || len(specs) < 2 {
		t.Fatal(err, len(specs))
	}
	var sent, reported []string
	for _, s := range specs {
		sent, reported = append(sent, s.Name), append(reported, platformTool+s.Name)
	}
	last := sent[len(sent)-1:]
	for name, c := range map[string]struct {
		sent, init, want []string
	}{
		"up to date":                   {sent, reported, nil},
		"sent but not reported":        {sent, reported[:1], nil},
		"opened before the tool":       {sent[:len(sent)-1], reported, last},
		"older session, all reported":  {nil, reported, nil},
		"older session, one missing":   {nil, append([]string{"Read"}, reported[:len(reported)-1]...), last},
		"nothing reported":             {nil, []string{}, nil},
		"names in another format":      {nil, sent, nil},
		"only the runtime's own tools": {nil, []string{"Read", "mcp__other__x"}, nil},
	} {
		init, _ := json.Marshal(map[string]any{"tools": c.init})
		got, err := missingTools(coord, openedTools(core.AgentSession{Init: init, Controls: core.SessionControls{Tools: c.sent}}))
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: missing %v (%v), want %v", name, got, err, c.want)
		}
	}
}
