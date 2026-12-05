package core

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Staffing is what EnsureStaff works from: the owner's role templates and nodes, and the hair
// palette new members draw from (by instance number).
type Staffing struct {
	Roles []store.Role
	Nodes []store.Node
	Hair  func(i int) *string
}

// EnsureStaff makes the project's members (thread_id NULL, shared by every thread) match the
// member templates' counts (shared-members.md §2): <role>-<n> rows are created or re-activated
// with the template's current snapshot, members beyond the counts are deactivated, and members
// without a node get a home node. Idempotent; it locks the project row so concurrent calls run
// one after another.
func EnsureStaff(ctx context.Context, tx *Tx, projectID string, s Staffing) error {
	if err := LockProject(ctx, tx, projectID); err != nil {
		return err
	}
	staff, err := staffByName(ctx, tx, projectID)
	if err != nil {
		return err
	}
	want := map[string]bool{}
	for _, r := range s.Roles {
		for n := 1; r.Tier == "member" && n <= staffCount(r); n++ {
			name := fmt.Sprintf("%s-%d", r.Role, n)
			want[name] = true
			if err := keepMember(ctx, tx, projectID, staff[name], r, n, s.Hair); err != nil {
				return err
			}
		}
	}
	if err := retireSurplus(ctx, tx, staff, want); err != nil {
		return err
	}
	return placeHomeless(ctx, tx, projectID, s.Nodes)
}

// LockProject takes the project row lock. Every event emit updates that row (the event seq), so
// a transaction that changes members or tasks takes it first: rows are then always locked
// project → member → task, and a claim pass, re-staffing and deliveries cannot deadlock.
func LockProject(ctx context.Context, tx *Tx, projectID string) error {
	return tx.Gorm(ctx).Exec(`SELECT 1 FROM at_projects WHERE id = ? FOR UPDATE`, projectID).Error
}

// StaffedProjects lists the user's projects that have project members.
func StaffedProjects(ctx context.Context, q DB, userID string) ([]string, error) {
	var ids []string
	err := q.Gorm(ctx).Raw(`SELECT DISTINCT e.project_id FROM at_employees e JOIN at_projects p ON p.id = e.project_id
		WHERE p.user_id = ? AND e.thread_id IS NULL AND e.tier = 'member' ORDER BY 1`, userID).Scan(&ids).Error
	return ids, err
}

func staffCount(r store.Role) int {
	return max(r.Count, 1)
}

// staffByName loads every project member, active or not.
func staffByName(ctx context.Context, q DB, projectID string) (map[string]Employee, error) {
	list, err := find[Employee](employees(ctx, q).Where("project_id = ? AND thread_id IS NULL AND tier = 'member'", projectID))
	out := make(map[string]Employee, len(list))
	for _, e := range list {
		out[e.Name] = e
	}
	return out, err
}

// keepMember creates <role>-<n>, or refreshes an existing one from the template and activates
// it (only when something changed: no row lock for an unchanged member); a member whose runtime
// is no longer one of the role's goes to the role's first runtime and loses its node (so it gets
// a fitting one) and its /model pick (an id of the old runtime).
func keepMember(ctx context.Context, tx *Tx, projectID string, e Employee, r store.Role, n int, hair func(int) *string) error {
	if e.ID == "" {
		_, err := InsertEmployee(ctx, tx, NewEmployee{ProjectID: projectID, Name: fmt.Sprintf("%s-%d", r.Role, n), Role: r,
			InstanceNo: n, Look: withHair(r.Look, hair, n-1)})
		return err
	}
	if upToDate(e, r) {
		return nil
	}
	set := map[string]any{"active": true, "spec": jsonOf(r),
		"role_id": gorm.Expr("(SELECT id FROM at_roles WHERE id = ?)", nilIfEmpty(r.ID))}
	if !slices.Contains(r.RuntimeList(), e.Runtime) {
		set["runtime"], set["agent_id"], set["node_id"], set["model"] = runtimeOf(r), agentOf(r), nil, ""
	}
	return tx.Gorm(ctx).Table("at_employees").Where("id = ?", e.ID).Updates(set).Error
}

// upToDate reports whether a member already is active with the template's snapshot.
func upToDate(e Employee, r store.Role) bool {
	return e.Active && slices.Contains(r.RuntimeList(), e.Runtime) && deref(e.RoleID) == r.ID && bytes.Equal(jsonOf(e.Spec), jsonOf(r))
}

// retireSurplus deactivates the active members the templates no longer count.
func retireSurplus(ctx context.Context, tx *Tx, staff map[string]Employee, want map[string]bool) error {
	var surplus []string
	for name, e := range staff {
		if e.Active && !want[name] {
			surplus = append(surplus, e.ID)
		}
	}
	if len(surplus) == 0 {
		return nil
	}
	return tx.Gorm(ctx).Table("at_employees").Where("id IN ?", surplus).Update("active", false).Error
}

// placeHomeless gives every active member without a node a home node, spreading members over
// the nodes and members of one role over different nodes.
func placeHomeless(ctx context.Context, tx *Tx, projectID string, nodes []store.Node) error {
	members, err := ProjectMembers(ctx, tx, projectID)
	if err != nil {
		return err
	}
	load := newNodeLoad(members)
	for _, e := range members {
		if e.NodeID != nil {
			continue
		}
		home := load.pick(e, NodeCandidates(e, nodes))
		if home == nil {
			continue
		}
		if err := tx.Gorm(ctx).Table("at_employees").Where("id = ?", e.ID).Update("node_id", home.ID).Error; err != nil {
			return err
		}
		load.add(home.ID, e.Role)
	}
	return nil
}

// nodeLoad counts the members homed on each node, in total and per role.
type nodeLoad struct {
	total  map[string]int
	byRole map[string]int // node + "/" + role
}

func newNodeLoad(members []Employee) nodeLoad {
	l := nodeLoad{total: map[string]int{}, byRole: map[string]int{}}
	for _, e := range members {
		if e.NodeID != nil {
			l.add(*e.NodeID, e.Role)
		}
	}
	return l
}

func (l nodeLoad) add(nodeID, role string) {
	l.total[nodeID]++
	l.byRole[nodeID+"/"+role]++
}

// pick is the candidate with the fewest members of e's role, then the fewest members, then the
// earliest in the list (nil without candidates).
func (l nodeLoad) pick(e Employee, cands []store.Node) *store.Node {
	if len(cands) == 0 {
		return nil
	}
	best := slices.MinFunc(cands, func(a, b store.Node) int {
		if d := l.byRole[a.ID+"/"+e.Role] - l.byRole[b.ID+"/"+e.Role]; d != 0 {
			return d
		}
		return l.total[a.ID] - l.total[b.ID]
	})
	return &best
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
// (spec.model, spec.agents) differs from the template of their tier (tier: coordinator or lead),
// rows locked. Unlike members (keepMember), their copy is otherwise not refreshed after creation;
// only the model and the agents (each with its model) follow the template (orchestrator.RolesSaved).
func StaleRoleModels(ctx context.Context, tx *Tx, userID string, r store.Role) ([]Employee, error) {
	var out []Employee
	err := employees(ctx, tx).Clauses(ForUpdate).
		Where("tier = ? AND (COALESCE(spec->>'model', '') <> ? OR COALESCE(spec->'agents', '[]'::jsonb) <> ?::jsonb)", r.Tier, r.Model, agentsJSON(r)).
		Where("project_id IN (SELECT id FROM at_projects WHERE user_id = ?)", userID).
		Where("NOT COALESCE((spec->>'solo')::boolean, false)"). // a session's employee: a copy of a member role (SessionRole)
		Where("thread_id IS NULL OR thread_id IN (SELECT id FROM at_threads WHERE status NOT IN ('done', 'failed', 'archived'))").
		Order("id").Find(&out).Error
	return out, err
}

// SetSpecModel writes the template's model and agents into the employee's role copy (spec.model,
// spec.agents).
func SetSpecModel(ctx context.Context, tx *Tx, employeeID string, r store.Role) error {
	return tx.Gorm(ctx).Exec(`UPDATE at_employees SET spec = jsonb_set(jsonb_set(spec, '{model}', to_jsonb(?::text)), '{agents}', ?::jsonb) WHERE id = ?`,
		r.Model, agentsJSON(r), employeeID).Error
}

func agentsJSON(r store.Role) string {
	list := r.Agents
	if list == nil {
		list = []store.RoleAgent{}
	}
	return string(jsonOf(list))
}
