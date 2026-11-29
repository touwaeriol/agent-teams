package store

import (
	"context"
	"slices"
)

// Role templates tick the servers their employees may reach (at_roles.servers, by name). A project
// takes them at creation and whenever the user applies them again (ApplyRoleServersAll), which
// overwrites the project's servers and grants; the project settings can still change one project.

// ServerTemplateRoles maps each server name to the role templates that tick it, in display order.
func (s *Store) ServerTemplateRoles(ctx context.Context, userID string) (map[string][]string, error) {
	roles, err := s.Roles(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, r := range roles {
		for _, name := range r.Servers {
			out[name] = append(out[name], r.Role)
		}
	}
	return out, nil
}

// SetServerTemplateRoles makes roles exactly the templates that tick one of the user's servers.
// Each must be a template that may reach servers (ServerGrantReason): ErrRoleNotGrantable
// otherwise. Projects are not changed.
func (s *Store) SetServerTemplateRoles(ctx context.Context, userID, serverID string, roles []string) error {
	roles = uniqueSorted(roles)
	return s.Tx(ctx, func(tx *Store) error {
		srv, err := tx.RemoteServer(ctx, userID, serverID)
		if err != nil {
			return err
		}
		templates, err := tx.Roles(ctx, userID)
		if err != nil {
			return err
		}
		if err := templatesGrantable(templates, roles); err != nil {
			return err
		}
		if _, err := Exec(ctx, tx.db, `UPDATE at_roles SET servers = array_remove(servers, $2), updated_at = now()
			 WHERE user_id = $1 AND project_id IS NULL AND $2 = ANY(servers) AND NOT (role = ANY($3))`,
			userID, srv.Name, TextArray(roles)); err != nil {
			return err
		}
		_, err = Exec(ctx, tx.db, `UPDATE at_roles SET servers = array_append(servers, $2), updated_at = now()
			 WHERE user_id = $1 AND project_id IS NULL AND NOT ($2 = ANY(servers)) AND role = ANY($3)`,
			userID, srv.Name, TextArray(roles))
		return err
	})
}

func templatesGrantable(templates []Role, roles []string) error {
	byRole := map[string]Role{}
	for _, r := range templates {
		byRole[r.Role] = r
	}
	for _, role := range roles {
		r, ok := byRole[role]
		if !ok {
			return roleNotGrantable(role, "")
		}
		if reason := ServerGrantReason(r.Tier, r.ReadOnly != nil && *r.ReadOnly, r.Gate); reason != "" {
			return roleNotGrantable(role, reason)
		}
	}
	return nil
}

// ApplyRoleServers makes the project's servers and grants exactly what the role templates tick, for
// the project's roles that may be granted servers (ProjectServerRoles). Revoked certificates are
// returned.
func (s *Store) ApplyRoleServers(ctx context.Context, userID, projectID string) ([]int64, error) {
	ticked, err := s.ServerTemplateRoles(ctx, userID)
	if err != nil {
		return nil, err
	}
	projectRoles, err := s.ProjectServerRoles(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	grantable := map[string]bool{}
	for _, r := range projectRoles {
		grantable[r.Role] = r.Reason == ""
	}
	servers, err := s.RemoteServers(ctx, userID)
	if err != nil {
		return nil, err
	}
	list := []ProjectServerSetting{}
	for _, srv := range servers {
		roles := slices.DeleteFunc(slices.Clone(ticked[srv.Name]), func(r string) bool { return !grantable[r] })
		if len(roles) > 0 {
			list = append(list, ProjectServerSetting{ServerID: srv.ID, Roles: roles})
		}
	}
	return s.SetProjectServers(ctx, userID, projectID, list)
}

// ApplyRoleServersAll runs ApplyRoleServers on every project of the user in one transaction and
// returns the project ids and the revoked certificates.
func (s *Store) ApplyRoleServersAll(ctx context.Context, userID string) ([]string, []int64, error) {
	var (
		ids     []string
		revoked []int64
	)
	err := s.Tx(ctx, func(tx *Store) error {
		if err := tx.g(ctx).Table("at_projects").Where("user_id = ?", userID).Order("id").Pluck("id", &ids).Error; err != nil {
			return err
		}
		for _, id := range ids {
			r, err := tx.ApplyRoleServers(ctx, userID, id)
			if err != nil {
				return err
			}
			revoked = append(revoked, r...)
		}
		return nil
	})
	return ids, revoked, err
}
