package core

import (
	"context"
	"slices"

	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// LockProject takes the project row lock. Every event emit updates that row (the event seq), so all
// transactions lock in one order: thread (LockThread; several by id) → project → member and the
// rest. Whoever changes a thread's row locks it before this, and before its first event. Neither
// lock is held during network or file work.
func LockProject(ctx context.Context, tx *Tx, projectID string) error {
	return tx.Gorm(ctx).Exec(`SELECT 1 FROM at_projects WHERE id = ? FOR NO KEY UPDATE`, projectID).Error
}

// NodeCandidates are the nodes an employee may run on: its agent's configured nodes (any node
// when they were all deleted, or the employee's runtime has no agent in its spec any more), and
// for runtimes that need isolation (Codex…) only isolated nodes.
func NodeCandidates(e Employee, nodes []store.Node) []store.Node {
	a, _ := e.Agent()
	var picked []store.Node
	for _, n := range nodes {
		if len(a.NodeIDs) > 0 && !slices.Contains(a.NodeIDs, n.ID) {
			continue
		}
		if !runtimes.RunsOn(e.Runtime, n.Isolated, n.Isolation) {
			continue
		}
		picked = append(picked, n)
	}
	if len(picked) == 0 && len(a.NodeIDs) > 0 && !runtimes.Of(e.Runtime).NeedsIsolation {
		return nodes // configured nodes were deleted: fall back to any of the user's nodes
	}
	return picked
}

// StaleRoleModels are the user's coordinators and the leads of unfinished threads whose role copy
// (spec.model, spec.agents, spec.compact_at_tokens, spec.compact_focus) differs from the template of
// their tier (tier: coordinator or lead), rows locked. Their copy is otherwise not refreshed after
// creation; only the model, the agents (each with its model and effort) and the compaction settings
// follow the template (orchestrator.RolesSaved).
func StaleRoleModels(ctx context.Context, tx *Tx, userID string, r store.Role) ([]Employee, error) {
	var out []Employee
	err := employees(ctx, tx).Clauses(ForUpdate).
		Where("tier = ? AND (COALESCE(spec->>'model', '') <> ? OR COALESCE(spec->'agents', '[]'::jsonb) <> ?::jsonb"+
			" OR (spec->>'compact_at_tokens')::int IS DISTINCT FROM ?::int OR COALESCE(spec->>'compact_focus', '') <> ?)",
			r.Tier, r.Model, agentsJSON(r), r.CompactAtTokens, r.CompactFocus).
		Where("project_id IN (SELECT id FROM at_projects WHERE user_id = ?)", userID).
		Where("NOT COALESCE((spec->>'solo')::boolean, false)"). // a session's employee: a copy of a member role (SessionRole)
		Where("thread_id IS NULL OR thread_id IN (SELECT id FROM at_threads WHERE status NOT IN ('done', 'failed', 'archived'))").
		Order("id").Find(&out).Error
	return out, err
}

// SetSpecModel writes the template's model, agents and compaction settings into the employee's
// role copy (spec.model, spec.agents, spec.compact_at_tokens, spec.compact_focus).
func SetSpecModel(ctx context.Context, tx *Tx, employeeID string, r store.Role) error {
	return tx.Gorm(ctx).Exec(`UPDATE at_employees SET spec = jsonb_set(jsonb_set(spec, '{model}', to_jsonb(?::text)), '{agents}', ?::jsonb)
		|| jsonb_build_object('compact_at_tokens', ?::int, 'compact_focus', ?::text) WHERE id = ?`,
		r.Model, agentsJSON(r), r.CompactAtTokens, r.CompactFocus, employeeID).Error
}

func agentsJSON(r store.Role) string {
	list := r.Agents
	if list == nil {
		list = []store.RoleAgent{}
	}
	return string(jsonOf(list))
}
