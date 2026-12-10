package orchestrator

import (
	"context"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// RolesSaved brings the model and compaction settings of the user's coordinators and of the leads of unfinished threads in
// line with their template after the role templates changed (syncRoleModels). Members are only
// definitions: every spawn reads the current template.
func (o *Orchestrator) RolesSaved(ctx context.Context, userID string) error {
	return o.syncRoleModels(ctx, userID)
}

// syncRoleModels copies the coordinator and lead templates' model, agents and compaction settings
// into the role copy of the user's coordinators and of the leads of unfinished threads, and sends
// the resulting model to their live sessions (ApplyModel; the compaction settings apply from the
// next session). The coordinator and leads keep the copy they were created with except for these,
// which they cannot switch with /model and so must follow the role setting.
func (o *Orchestrator) syncRoleModels(ctx context.Context, userID string) error {
	list, err := o.userRoles(ctx, nil, userID) // before the transaction: the pool
	if err != nil {
		return err
	}
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		for _, r := range list {
			if !core.LeadTier(r.Tier) {
				continue
			}
			stale, err := core.StaleRoleModels(ctx, tx, userID, r)
			if err != nil {
				return err
			}
			for _, e := range stale {
				if err := core.SetSpecModel(ctx, tx, e.ID, r); err != nil {
					return err
				}
				p, err := o.project(ctx, tx, e.ProjectID)
				if err != nil {
					return err
				}
				before := core.Model(e, p)
				e.Spec.Model, e.Spec.Agents, e.Spec.CompactAtTokens, e.Spec.CompactFocus = r.Model, r.Agents, r.CompactAtTokens, r.CompactFocus
				if core.Model(e, p) == before {
					continue // only the compaction settings changed: the next session takes them
				}
				// The new model is saved either way: a session that misses it picks it up when it reopens.
				_, err = o.ApplyModel(ctx, tx, e, p)
				o.logErr("send role model to "+e.Name, err)
			}
		}
		return nil
	})
}
