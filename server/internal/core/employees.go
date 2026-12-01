package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func employees(ctx context.Context, q DB) *gorm.DB { return q.Gorm(ctx).Model(&Employee{}) }

// EmployeeByID loads an employee.
func EmployeeByID(ctx context.Context, q DB, id string) (Employee, error) {
	return take[Employee](employees(ctx, q).Where("id = ?", id))
}

// TryLockEmployee loads an employee FOR UPDATE SKIP LOCKED (ErrNotFound when another
// transaction holds it).
func TryLockEmployee(ctx context.Context, tx *Tx, id string) (Employee, error) {
	return take[Employee](employees(ctx, tx).Clauses(SkipLocked).Where("id = ?", id))
}

// EmployeeByName finds an employee of a thread (threadID nil = the project coordinator scope).
// Inside a thread the thread's own employees (lead, legacy members) come first, then the
// project member of that name (shared-members.md §3).
func EmployeeByName(ctx context.Context, q DB, projectID string, threadID *string, name string) (Employee, error) {
	e, err := take[Employee](employees(ctx, q).Where("project_id = ? AND COALESCE(thread_id, '') = COALESCE(?, '') AND name = ?",
		projectID, threadID, name))
	if threadID == nil || !errors.Is(err, ErrNotFound) {
		return e, err
	}
	return ProjectMemberByName(ctx, q, projectID, name)
}

// ProjectMemberByName finds a project member (thread_id NULL) by name.
func ProjectMemberByName(ctx context.Context, q DB, projectID, name string) (Employee, error) {
	return take[Employee](employees(ctx, q).Where("project_id = ? AND thread_id IS NULL AND tier = 'member' AND name = ?",
		projectID, name))
}

// Coordinator returns the project's coordinator employee.
func Coordinator(ctx context.Context, q DB, projectID string) (Employee, error) {
	return take[Employee](employees(ctx, q).Where("project_id = ? AND thread_id IS NULL AND tier = 'coordinator'", projectID))
}

// Lead returns a thread's lead.
func Lead(ctx context.Context, q DB, threadID string) (Employee, error) {
	return take[Employee](employees(ctx, q).Where("thread_id = ? AND tier = 'lead'", threadID))
}

// ThreadEmployees lists the employees whose rows belong to a thread: its lead and the members
// created with it before members became project staff.
func ThreadEmployees(ctx context.Context, q DB, threadID string) ([]Employee, error) {
	return find[Employee](employees(ctx, q).Where("thread_id = ? AND active", threadID).Order(participantOrder))
}

const participantOrder = "CASE tier WHEN 'lead' THEN 0 ELSE 1 END, role, instance_no"

// ThreadParticipants are the people of a thread: its own employees (lead, legacy members) and
// the project members that have or had a task there, work there now or opened a session there.
// A project member whose name a legacy member of the thread holds is that legacy member there.
func ThreadParticipants(ctx context.Context, q DB, threadID string) ([]Employee, error) {
	return find[Employee](employees(ctx, q).Where(participantOf("@t"), sql.Named("t", threadID)).Order(participantOrder))
}

// participantOf (SQL on at_employees) keeps the participants of thread t (an SQL expression).
func participantOf(t string) string {
	return `at_employees.active AND (at_employees.thread_id = ` + t + ` OR (at_employees.thread_id IS NULL
		AND at_employees.tier = 'member' AND at_employees.project_id = (SELECT project_id FROM at_threads WHERE id = ` + t + `)
		AND NOT EXISTS (SELECT 1 FROM at_employees l WHERE l.thread_id = ` + t + ` AND l.name = at_employees.name)
		AND (at_employees.current_thread_id = ` + t + `
			OR EXISTS (SELECT 1 FROM at_tasks x WHERE x.thread_id = ` + t + ` AND x.claimed_by = at_employees.name)
			OR EXISTS (SELECT 1 FROM at_agent_sessions a WHERE a.employee_id = at_employees.id AND a.thread_id = ` + t + `))))`
}

// ThreadWorkers are the members that worked in a thread, active or not (cleanup removes their
// branches and checkouts there): the thread's own legacy members and the project members that
// claimed a task there, opened a session there or work there now. A task claimed under a name a
// legacy member of the thread holds is that legacy member's.
func ThreadWorkers(ctx context.Context, q DB, threadID string) ([]Employee, error) {
	return find[Employee](employees(ctx, q).Where(`tier = 'member' AND (thread_id = @t OR (thread_id IS NULL
		AND project_id = (SELECT project_id FROM at_threads WHERE id = @t)
		AND (current_thread_id = @t
			OR EXISTS (SELECT 1 FROM at_agent_sessions a WHERE a.employee_id = at_employees.id AND a.thread_id = @t)
			OR (name IN (SELECT DISTINCT x.claimed_by FROM at_tasks x WHERE x.thread_id = @t)
				AND NOT EXISTS (SELECT 1 FROM at_employees l WHERE l.thread_id = @t AND l.name = at_employees.name)))))`,
		sql.Named("t", threadID)).Order(participantOrder))
}

// ThreadTeam is who a thread's lead works with: the thread's own employees and the project's
// active members of the roles the thread uses (OnlyRoles); a legacy member of the thread hides
// the project member of the same name.
func ThreadTeam(ctx context.Context, q DB, t Thread) ([]Employee, error) {
	g := employees(ctx, q).Where(`active AND (thread_id = @t OR (thread_id IS NULL AND tier = 'member' AND project_id = @p
		AND NOT EXISTS (SELECT 1 FROM at_employees l WHERE l.thread_id = @t AND l.name = at_employees.name)))`,
		sql.Named("t", t.ID), sql.Named("p", t.ProjectID))
	if len(t.OnlyRoles) > 0 {
		g = g.Where("thread_id IS NOT NULL OR role IN ?", t.OnlyRoles)
	}
	return find[Employee](g.Order(participantOrder))
}

// ProjectMembers lists a project's active members (staff shared by every thread).
func ProjectMembers(ctx context.Context, q DB, projectID string) ([]Employee, error) {
	return find[Employee](employees(ctx, q).Where("project_id = ? AND thread_id IS NULL AND tier = 'member' AND active", projectID).
		Order("role, instance_no"))
}

// ProjectEmployees lists every active employee of a project.
func ProjectEmployees(ctx context.Context, q DB, projectID string) ([]Employee, error) {
	return find[Employee](employees(ctx, q).Where("project_id = ? AND active", projectID).Order("created_at"))
}

// NewEmployee is what InsertEmployee stores.
type NewEmployee struct {
	ProjectID  string
	ThreadID   *string
	Name       string
	Role       store.Role
	InstanceNo int
	Look       store.Look
}

// InsertEmployee creates an employee from a role template snapshot.
func InsertEmployee(ctx context.Context, tx *Tx, n NewEmployee) (Employee, error) {
	id := NewID("em")
	err := tx.Gorm(ctx).Table("at_employees").Create(map[string]any{"id": id, "project_id": n.ProjectID,
		"thread_id": n.ThreadID, "name": n.Name, "tier": n.Role.Tier, "role": n.Role.Role,
		"role_id": gorm.Expr("(SELECT id FROM at_roles WHERE id = ?)", nilIfEmpty(n.Role.ID)), "runtime": runtimeOf(n.Role),
		"agent_id": agentOf(n.Role), "instance_no": n.InstanceNo, "look": jsonOf(n.Look), "spec": jsonOf(n.Role)}).Error
	if err != nil {
		return Employee{}, err
	}
	return EmployeeByID(ctx, tx, id)
}

func jsonOf(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func runtimeOf(r store.Role) string {
	if r.Runtime == "" {
		return runtimes.Default().ID
	}
	return r.Runtime
}

// agentOf is the agent a new employee of the role starts on: the first enabled one of its runtime.
func agentOf(r store.Role) string {
	a, _ := r.Agent("", runtimeOf(r))
	return a.ID
}

// InstantiateThread creates the thread's lead (lead-<no>) from the roles snapshot; members are
// project staff (EnsureStaff), not created per thread.
func InstantiateThread(ctx context.Context, tx *Tx, t Thread, hair func(i int) *string) ([]Employee, error) {
	for _, r := range t.RolesSnapshot {
		if r.Tier != "lead" {
			continue
		}
		e, err := InsertEmployee(ctx, tx, NewEmployee{ProjectID: t.ProjectID, ThreadID: &t.ID, Name: fmt.Sprintf("lead-%d", t.No),
			Role: r, InstanceNo: 1, Look: withHair(r.Look, hair, 0)})
		if err != nil {
			return nil, err
		}
		return []Employee{e}, nil
	}
	return nil, nil
}

// withHair gives a look without its own hair colour the palette's i-th one.
func withHair(look store.Look, hair func(i int) *string, i int) store.Look {
	if look.Hair == nil && hair != nil {
		look.Hair = hair(i)
	}
	return look
}

// SetSpecNodes sets the employee's candidate nodes (spec.node_ids).
func SetSpecNodes(ctx context.Context, tx *Tx, employeeID string, nodeIDs []string) error {
	return Changed(tx.Gorm(ctx).Exec(`UPDATE at_employees SET spec = jsonb_set(COALESCE(spec, '{}'::jsonb), '{node_ids}', to_jsonb(?::text[]))
		WHERE id = ?`, store.TextArray(nodeIDs), employeeID))
}

// SetLocal marks a session's employee as working in a local folder (spec.local) and pins it to
// nodeIDs when given.
func SetLocal(ctx context.Context, tx *Tx, employeeID string, nodeIDs []string) error {
	set := `jsonb_set(COALESCE(spec, '{}'::jsonb), '{local}', 'true'::jsonb)`
	if len(nodeIDs) > 0 {
		return Changed(tx.Gorm(ctx).Exec(`UPDATE at_employees SET spec = jsonb_set(`+set+`, '{node_ids}', to_jsonb(?::text[])) WHERE id = ?`,
			store.TextArray(nodeIDs), employeeID))
	}
	return Changed(tx.Gorm(ctx).Exec(`UPDATE at_employees SET spec = `+set+` WHERE id = ?`, employeeID))
}

// SetEmployeeNode records the node the employee's sessions run on.
func SetEmployeeNode(ctx context.Context, tx *Tx, employeeID string, nodeID *string) error {
	return Changed(tx.Gorm(ctx).Table("at_employees").Where("id = ?", employeeID).Update("node_id", nodeID))
}

// SetCurrentThread records the thread a project member works in now (nil: none).
func SetCurrentThread(ctx context.Context, tx *Tx, employeeID string, threadID *string) error {
	return tx.Gorm(ctx).Table("at_employees").Where("id = ?", employeeID).Update("current_thread_id", threadID).Error
}

// LeaveThread clears the current thread of the project members working in a thread that ended.
func LeaveThread(ctx context.Context, tx *Tx, threadID string) error {
	return tx.Gorm(ctx).Table("at_employees").Where("current_thread_id = ?", threadID).Update("current_thread_id", nil).Error
}

// briefCols renders employees (alias e, joined by briefJoins) as EmployeeBrief rows. thread_no
// is the employee's own thread (lead, legacy member) or, for a project member, the thread of its
// claimed / running task, else its current thread; busy_elsewhere compares that task's thread
// with thread (SQL: the thread the list is for; NULL: never). Of the role copy it reads only what
// the agent and model need (briefModel).
func briefCols(thread string) string {
	return `SELECT e.id, e.name, e.tier, e.role, COALESCE(e.spec->>'title', ''), e.runtime, e.agent_id, e.model,
	jsonb_strip_nulls(jsonb_build_object('agents', e.spec->'agents', 'runtime', e.spec->'runtime', 'runtimes', e.spec->'runtimes',
		'models', e.spec->'models', 'model', e.spec->'model', 'solo', e.spec->'solo')),
	pj.coordinator_model, pj.thread_model, pj.thread_codex_model, t.no,
	COALESCE((e.spec->>'sort')::int, 0), e.instance_no,
	n.id, n.name, e.look, st.state, st.substate, st.bubble, st.bubble_kind, st.task_id, st.task_kind, st.since, st.seq,
	COALESCE(cur.thread_id <> ` + thread + `, false), (e.thread_id IS NULL AND e.tier = 'member')`
}

const briefJoins = ` JOIN at_projects pj ON pj.id = e.project_id LEFT JOIN at_threads o ON o.id = e.thread_id
	LEFT JOIN LATERAL (SELECT x.thread_id FROM at_tasks x JOIN at_threads xt ON xt.id = x.thread_id
		WHERE e.thread_id IS NULL AND e.tier = 'member' AND xt.project_id = e.project_id AND x.claimed_by = e.name
		AND x.status IN ('claimed','running') AND xt.status NOT IN ('done','failed','archived') AND ` + staffOwned + `
		ORDER BY x.claimed_at DESC LIMIT 1) cur ON true
	LEFT JOIN at_threads t ON t.id = COALESCE(e.thread_id, cur.thread_id, e.current_thread_id)
		AND (e.thread_id IS NOT NULL OR t.status NOT IN ('done','failed','archived'))
	LEFT JOIN at_nodes n ON n.id = e.node_id LEFT JOIN at_employee_status st ON st.employee_id = e.id`

// briefSelect lists employees with $1 the thread busy_elsewhere compares with.
var briefSelect = briefCols("$1::text") + ` FROM at_employees e` + briefJoins

const briefOrder = `(e.thread_id IS NULL AND e.tier = 'member'), o.no NULLS FIRST,
	CASE e.tier WHEN 'coordinator' THEN 0 WHEN 'lead' THEN 1 ELSE 2 END, e.role, e.instance_no`

// EmployeeBriefs lists employees of a project (threadID nil = all, else that thread's
// participants, marked busy_elsewhere when their current task is in another thread) with
// status and node. The project-wide list leaves out the employees of ended threads (their lead
// and pre-shared-members per-thread members): they can never work again.
func (s *Store) EmployeeBriefs(ctx context.Context, q DB, projectID string, threadID *string) ([]EmployeeBrief, error) {
	if threadID != nil {
		m, err := s.threadBriefs(ctx, q, []string{*threadID})
		return orEmpty(m[*threadID]), err
	}
	rows, err := store.Query(ctx, q, briefSelect+` WHERE e.project_id = $2 AND e.active
		AND (o.id IS NULL OR o.status NOT IN ('done','failed','archived')) ORDER BY `+briefOrder, nil, projectID)
	return collect(rows, err, s.scanBrief)
}

// threadBriefs lists the participants (ThreadParticipants) of threads as briefs, by thread id
// (one query for all).
func (s *Store) threadBriefs(ctx context.Context, q DB, threadIDs []string) (map[string][]EmployeeBrief, error) {
	rows, err := store.Query(ctx, q, `WITH p AS (SELECT th.id AS tid, at_employees.id AS eid
		FROM at_threads th JOIN at_employees ON at_employees.project_id = th.project_id AND `+participantOf("th.id")+`
		WHERE th.id = ANY($1))
		`+briefCols("p.tid")+`, p.tid FROM p JOIN at_employees e ON e.id = p.eid`+briefJoins+`
		ORDER BY p.tid, `+briefOrder, threadIDs)
	type row struct {
		tid string
		b   EmployeeBrief
	}
	got, err := collect(rows, err, func(r Scanner) (row, error) {
		var x row
		var err error
		x.b, err = s.scanBrief(withTail{r, &x.tid})
		return x, err
	})
	out := map[string][]EmployeeBrief{}
	for _, x := range got {
		out[x.tid] = append(out[x.tid], x.b)
	}
	return out, err
}

// withTail scans one more column after the ones the caller asks for.
type withTail struct {
	Scanner
	tail any
}

func (w withTail) Scan(dest ...any) error { return w.Scanner.Scan(append(dest, w.tail)...) }

// EmployeeBriefOf renders one employee.
func (s *Store) EmployeeBriefOf(ctx context.Context, q DB, employeeID string) (EmployeeBrief, error) {
	row := store.QueryRow(ctx, q, briefSelect+` WHERE e.id = $2`, nil, employeeID)
	b, err := s.scanBrief(row)
	return b, MapErr(err)
}

func (s *Store) scanBrief(r Scanner) (EmployeeBrief, error) {
	var b EmployeeBrief
	var nodeID, nodeName, state, sub, bubble, bk, taskID, taskKind *string
	var since *time.Time
	var seq *int64
	var e Employee
	var p store.Project
	err := r.Scan(&b.ID, &b.Name, &b.Tier, &b.Role, &b.Title, &b.Runtime, &b.AgentID, &e.Model, &e.Spec,
		&p.CoordinatorModel, &p.ThreadModel, &p.ThreadCodexModel, &b.ThreadNo, &b.Sort, &b.Instance, &nodeID, &nodeName, &b.Look,
		&state, &sub, &bubble, &bk, &taskID, &taskKind, &since, &seq, &b.BusyElsewhere, &b.Staff)
	if err != nil {
		return b, err
	}
	e.Tier, e.Runtime, e.AgentID = b.Tier, b.Runtime, b.AgentID
	b.AgentID, b.Model = briefModel(e, p)
	if nodeID != nil {
		b.Node = &NodeRef{ID: *nodeID, Name: deref(nodeName), Online: s.Online(*nodeID)}
	}
	if state != nil {
		b.Status = &EmployeeStatusView{State: *state, Substate: deref(sub), Bubble: deref(bubble), BubbleKind: deref(bk),
			TaskID: deref(taskID), TaskKind: deref(taskKind), Tier: b.Tier, Role: b.Role, Since: *since, Seq: *seq}
	}
	return b, nil
}

// briefModel is the agent (Employee.Agent; "" when its runtime has none enabled any more) and
// the model (Model) the employee runs.
func briefModel(e Employee, p store.Project) (string, string) {
	a, _ := e.Agent()
	return a.ID, Model(e, p)
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
