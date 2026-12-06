package engine_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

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

// legacyStaff inserts the project members <role>-1..<n> on the team's node, as project staff was
// kept before members became definitions: history the views, mail and retired-tasks job still read.
func (tm *team) legacyStaff(t *testing.T, role string, n int) {
	t.Helper()
	ctx, pool := tm.w.ctx, tm.w.e.Core.Pool
	roles, err := tm.w.e.Orch.MemberRoles(ctx, pool, core.Thread{ProjectID: tm.projectID})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(roles, func(r store.Role) bool { return r.Role == role })
	if i < 0 {
		t.Fatalf("no role %s", role)
	}
	err = tm.w.e.Core.InTx(ctx, func(tx *core.Tx) error {
		for no := 1; no <= n; no++ {
			if _, err := core.InsertEmployee(ctx, tx, core.NewEmployee{ProjectID: tm.projectID, Name: fmt.Sprintf("%s-%d", role, no), Role: roles[i], InstanceNo: no}); err != nil {
				return err
			}
		}
		return tx.Gorm(ctx).Exec(`UPDATE at_employees SET node_id = (SELECT n.id FROM at_nodes n JOIN at_projects p ON p.user_id = n.user_id WHERE p.id = ? LIMIT 1)
			WHERE project_id = ? AND thread_id IS NULL AND tier = 'member'`, tm.projectID, tm.projectID).Error
	})
	if err != nil {
		t.Fatal(err)
	}
}
