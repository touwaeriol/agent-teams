package engine_test

import (
	"encoding/json"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// setRoleCount changes how many members a role template counts (the project's staff).
func (tm *team) setRoleCount(t *testing.T, role string, n int) {
	t.Helper()
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		if roles.Roles[i].Role == role {
			roles.Roles[i].Count = n
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
}

// sql runs a statement on the test database.
func (tm *team) sql(t *testing.T, stmt string, args ...any) {
	t.Helper()
	if _, err := store.Exec(tm.w.ctx, tm.w.e.Core.Pool, stmt, args...); err != nil {
		t.Fatal(err)
	}
}

// count runs a COUNT query against the test database.
func (tm *team) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Raw(sql, args...).Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// office reads the project's office snapshot.
func (tm *team) office(t *testing.T) orchapi.OfficeSnapshot {
	t.Helper()
	var office orchapi.OfficeSnapshot
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/office", nil, &office)
	return office
}

// turnEnded reports a turn end with the context the session uses.
func (a *fakeAgent) turnEnded(used, max int) {
	a.event("turn_ended", func(e *protocol.SessionEvent) {
		sub, isErr, turns, ms := "success", false, 1, 10
		usage := json.RawMessage(`{}`)
		e.ResultSubtype, e.IsError, e.NumTurns, e.DurationMS, e.Usage = &sub, &isErr, &turns, &ms, &usage
		e.Context = &protocol.ContextUsage{UsedTokens: used, MaxTokens: max}
	})
}

// handIn has a run's session report summary and end its turn: the run is delivered.
func handIn(a *fakeAgent, summary string) {
	a.mustCall("report_result", map[string]any{"summary": summary})
	a.turnEnded(0, 1)
}

// spawned is the handle spawn_agent answered.
func spawned(t *testing.T, res protocol.ToolResult) string {
	t.Helper()
	var out protocol.SpawnAgentResult
	if res.Structured == nil || json.Unmarshal(*res.Structured, &out) != nil {
		t.Fatalf("spawn_agent result %+v", res)
	}
	return string(out.Handle)
}

// planDone has the lead mark startTeam's plan step done (nothing ticks it by itself).
func planDone(lead *fakeAgent) {
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "done"}}})
}
