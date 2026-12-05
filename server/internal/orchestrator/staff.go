package orchestrator

import (
	"context"
	"errors"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// EnsureStaff brings the project's members (shared by every thread) in line with the owner's
// role templates and nodes (core.EnsureStaff), and closes the sessions of the retired ones.
// Opening a thread and saving the role templates call it; it is idempotent.
func (o *Orchestrator) EnsureStaff(ctx context.Context, tx *core.Tx, projectID string) error {
	owner, err := core.ProjectOwner(ctx, tx, projectID)
	if err != nil {
		return err
	}
	roles, err := o.userRoles(ctx, tx, owner)
	if err != nil {
		return err
	}
	nodes, err := o.store.On(tx).ListNodes(ctx, owner)
	if err != nil {
		return err
	}
	if err := core.EnsureStaff(ctx, tx, projectID, core.Staffing{Roles: roles, Nodes: nodes, Hair: o.hairFor}); err != nil {
		return err
	}
	return o.closeRetired(ctx, tx, projectID)
}

// closeRetired closes the live sessions of the project's deactivated members.
func (o *Orchestrator) closeRetired(ctx context.Context, tx *core.Tx, projectID string) error {
	var retired []core.Employee
	if err := tx.Gorm(ctx).Where("project_id = ? AND thread_id IS NULL AND tier = 'member' AND NOT active", projectID).
		Find(&retired).Error; err != nil {
		return err
	}
	for _, e := range retired {
		if err := o.closeIdle(ctx, tx, e); err != nil {
			return err
		}
	}
	return nil
}

func (o *Orchestrator) closeIdle(ctx context.Context, tx *core.Tx, e core.Employee) error {
	s, err := core.LiveSession(ctx, tx, e.ID)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return o.closeAll(ctx, tx, []core.AgentSession{s}, "employee_removed")
}

// RolesSaved re-staffs the user's projects that have members after the role templates changed
// (a project without members gets them when its next thread opens), and brings the model of the
// coordinators and of the leads of unfinished threads in line with their template (syncRoleModels).
func (o *Orchestrator) RolesSaved(ctx context.Context, userID string) error {
	if err := o.syncRoleModels(ctx, userID); err != nil {
		return err
	}
	projects, err := core.StaffedProjects(ctx, o.core.Pool, userID)
	if err != nil {
		return err
	}
	for _, id := range projects {
		if err := o.core.InTx(ctx, func(tx *core.Tx) error { return o.EnsureStaff(ctx, tx, id) }); err != nil {
			return err
		}
	}
	return nil
}

// syncRoleModels copies the coordinator and lead templates' model and agents into the role copy (spec.model, spec.agents)
// of the user's coordinators and of the leads of unfinished threads, and sends the resulting model
// to their live sessions (ApplyModel). Members get their whole copy refreshed by EnsureStaff; the
// coordinator and leads keep the copy they were created with except for the model, which they
// cannot switch with /model and so must follow the role setting.
func (o *Orchestrator) syncRoleModels(ctx context.Context, userID string) error {
	list, err := o.userRoles(ctx, nil, userID) // before the transaction: the pool
	if err != nil {
		return err
	}
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		for _, r := range list {
			if !core.FixedModel(r.Tier) {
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
				e.Spec.Model, e.Spec.Agents = r.Model, r.Agents
				p, err := o.project(ctx, tx, e.ProjectID)
				if err != nil {
					return err
				}
				// The new model is saved either way: a session that misses it picks it up when it reopens.
				_, err = o.ApplyModel(ctx, tx, e, p)
				o.logErr("send role model to "+e.Name, err)
			}
		}
		return nil
	})
}
