package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// staffWorld is a migrated database with a user, a project and three nodes (n2 isolated).
type staffWorld struct {
	t     *testing.T
	ctx   context.Context
	s     *Store
	nodes []store.Node
}

func newStaffWorld(t *testing.T) *staffWorld {
	t.Helper()
	ctx := context.Background()
	pool, err := store.OpenPool(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	w := &staffWorld{t: t, ctx: ctx, s: New(pool, nil),
		nodes: []store.Node{{ID: "n1"}, {ID: "n2", Isolated: true}, {ID: "n3"}}}
	w.exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'one', 'h1'), ('n2', 'u1', 'two', 'h2'), ('n3', 'u1', 'three', 'h3')`)
	return w
}

func (w *staffWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := store.Exec(w.ctx, w.s.Pool, sql, args...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *staffWorld) tx(fn func(tx *Tx) error) {
	w.t.Helper()
	if err := w.s.InTx(w.ctx, fn); err != nil {
		w.t.Fatal(err)
	}
}

// hire inserts project members <role>-1..<count> (thread_id NULL), as project staff was kept
// before members became definitions; the rows stay as history the views still read.
func (w *staffWorld) hire(r store.Role, count int) {
	w.t.Helper()
	w.tx(func(tx *Tx) error {
		for n := 1; n <= count; n++ {
			if _, err := InsertEmployee(w.ctx, tx, NewEmployee{ProjectID: "p1", Name: fmt.Sprintf("%s-%d", r.Role, n), Role: r, InstanceNo: n}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (w *staffWorld) thread(title string) Thread {
	w.t.Helper()
	var t Thread
	w.tx(func(tx *Tx) error {
		var err error
		t, err = CreateThread(w.ctx, tx, NewThread{ProjectID: "p1", UserID: "u1", Title: title, Roles: []store.Role{lead()}})
		if err != nil {
			return err
		}
		_, err = InstantiateThread(w.ctx, tx, t, nil)
		return err
	})
	return t
}

// task records a task from before sub-agents (history the views still read).
func (w *staffWorld) task(t Thread, who, status string) {
	w.t.Helper()
	w.exec(`INSERT INTO at_tasks (conversation_id, id, thread_id, assignee, role, instruction, depends_on, status, claimed_by)
		VALUES ($1, 't' || (SELECT count(*) + 1 FROM at_tasks WHERE conversation_id = $1), $1, 'dev', 'dev', 'x', '[]', $2, $3)`, t.ID, status, who)
}

func member(role string) store.Role {
	return store.Role{Tier: "member", Role: role, Title: role, Runtime: "claude"}
}

func lead() store.Role {
	return store.Role{Tier: "lead", Role: "lead", Title: "组长", Runtime: "claude"}
}

func (w *staffWorld) legacy(th Thread, name string) Employee {
	w.t.Helper()
	var e Employee
	w.tx(func(tx *Tx) error {
		var err error
		e, err = InsertEmployee(w.ctx, tx, NewEmployee{ProjectID: "p1", ThreadID: &th.ID, Name: name, Role: member("dev"), InstanceNo: 2})
		return err
	})
	return e
}

// TestInstantiateThreadLeadOnly: a thread gets only its lead, whatever the snapshot lists.
func TestInstantiateThreadLeadOnly(t *testing.T) {
	w := newStaffWorld(t)
	var made []Employee
	w.tx(func(tx *Tx) error {
		th, err := CreateThread(w.ctx, tx, NewThread{ProjectID: "p1", UserID: "u1", Title: "x",
			Roles: []store.Role{lead(), member("dev")}, OnlyRoles: []string{"dev"}})
		if err != nil {
			return err
		}
		made, err = InstantiateThread(w.ctx, tx, th, nil)
		return err
	})
	if len(made) != 1 || made[0].Name != "lead-1" || made[0].Tier != "lead" {
		t.Fatalf("made %+v", made)
	}
	th, err := ThreadByNo(w.ctx, w.s.Pool, "p1", 1)
	if err != nil || !slices.Equal(th.OnlyRoles, []string{"dev"}) {
		t.Fatalf("only_roles %v %v", th.OnlyRoles, err)
	}
	all := w.thread("y")
	if all.OnlyRoles == nil || len(all.OnlyRoles) != 0 {
		t.Fatalf("no only_roles: %#v", all.OnlyRoles)
	}
	var raw *string
	if err := w.s.Pool.Gorm(w.ctx).Raw(`SELECT only_roles::text FROM at_threads WHERE id = ?`, all.ID).Scan(&raw).Error; err != nil || raw != nil {
		t.Fatalf("only_roles stored %v %v", raw, err)
	}
}

// TestEmployeeByNamePrefersThreadOwn: inside a thread with a legacy dev-1 the name means that
// member; in another thread (or a thread without one) it means the project's dev-1.
func TestEmployeeByNamePrefersThreadOwn(t *testing.T) {
	w := newStaffWorld(t)
	w.hire(member("dev"), 1)
	a, b := w.thread("a"), w.thread("b")
	old := w.legacy(a, "dev-1")
	got, err := EmployeeByName(w.ctx, w.s.Pool, "p1", &a.ID, "dev-1")
	if err != nil || got.ID != old.ID {
		t.Fatalf("in a: %+v %v", got, err)
	}
	got, err = EmployeeByName(w.ctx, w.s.Pool, "p1", &b.ID, "dev-1")
	if err != nil || got.ThreadID != nil || got.Name != "dev-1" {
		t.Fatalf("in b: %+v %v", got, err)
	}
	if lead, err := EmployeeByName(w.ctx, w.s.Pool, "p1", &b.ID, "lead-2"); err != nil || lead.Tier != "lead" {
		t.Fatalf("lead: %+v %v", lead, err)
	}
	if _, err := EmployeeByName(w.ctx, w.s.Pool, "p1", &b.ID, "lead-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another thread's lead: %v", err)
	}
	if _, err := EmployeeByName(w.ctx, w.s.Pool, "p1", nil, "dev-1"); err != nil {
		t.Fatalf("project scope: %v", err)
	}
}

// TestThreadParticipants: the lead, legacy members and the project members that had a task
// there or opened a session there; a project member hidden by a legacy member
// of its name is not one of them.
func TestThreadParticipants(t *testing.T) {
	w := newStaffWorld(t)
	w.hire(member("dev"), 4)
	w.hire(member("reviewer"), 1)
	a, b := w.thread("a"), w.thread("b")
	w.task(b, "dev-1", "done")
	rev, _ := ProjectMemberByName(w.ctx, w.s.Pool, "p1", "reviewer-1")
	w.tx(func(tx *Tx) error {
		_, err := InsertSession(w.ctx, tx, NewSession{EmployeeID: rev.ID, NodeID: "n1", Runtime: "claude", Cwd: "x", ThreadID: &b.ID})
		return err
	})
	w.legacy(a, "dev-3")
	w.task(a, "dev-3", "running")
	if got := names(t, w, b.ID); got != "lead-2 dev-1 reviewer-1" {
		t.Fatalf("participants of b: %s", got)
	}
	if got := names(t, w, a.ID); got != "lead-1 dev-3" {
		t.Fatalf("participants of a: %s", got)
	}
	team, err := ThreadTeam(w.ctx, w.s.Pool, Thread{ID: a.ID, ProjectID: "p1", OnlyRoles: []string{"dev"}})
	if err != nil || len(team) != 5 { // lead-1, legacy dev-3, project dev-1, dev-2, dev-4
		t.Fatalf("team of a: %v %v", team, err)
	}
}

// TestThreadWorkers: cleanup covers the members that worked in a thread, retired ones too
// (claimed a task, opened a session there), and its legacy members, but not its lead nor a
// project member hidden by a legacy member of its name.
func TestThreadWorkers(t *testing.T) {
	w := newStaffWorld(t)
	w.hire(member("dev"), 4)
	a, b := w.thread("a"), w.thread("b")
	w.task(a, "dev-1", "done")
	w.task(b, "dev-2", "running")
	dev4, _ := ProjectMemberByName(w.ctx, w.s.Pool, "p1", "dev-4")
	w.tx(func(tx *Tx) error {
		_, err := InsertSession(w.ctx, tx, NewSession{EmployeeID: dev4.ID, NodeID: "n1", Runtime: "claude", Cwd: "x", ThreadID: &a.ID})
		return err
	})
	w.legacy(a, "dev-3")
	w.task(a, "dev-3", "done")
	w.exec(`UPDATE at_employees SET active = false WHERE name = 'dev-4'`) // dev-4 retired; it still worked in a
	list, err := ThreadWorkers(w.ctx, w.s.Pool, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(list))
	for i, e := range list {
		got[i] = fmt.Sprintf("%s:%v:%v", e.Name, e.ThreadID != nil, e.Active)
	}
	sort.Strings(got)
	if strings.Join(got, " ") != "dev-1:false:true dev-3:true:true dev-4:false:false" {
		t.Fatalf("workers of a: %v", got)
	}
}

func names(t *testing.T, w *staffWorld, threadID string) string {
	t.Helper()
	list, err := ThreadParticipants(w.ctx, w.s.Pool, threadID)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = e.Name
	}
	sort.SliceStable(out[1:], func(i, j int) bool { return out[1+i] < out[1+j] })
	return strings.Join(out, " ")
}

// TestEmployeeBriefsProjectWide: the office list leaves out the employees of ended threads (their
// lead and legacy per-thread members) and marks only project members as staff (headcount).
func TestEmployeeBriefsProjectWide(t *testing.T) {
	w := newStaffWorld(t)
	w.hire(member("dev"), 2)
	a, b := w.thread("a"), w.thread("b")
	w.legacy(a, "dev-1")
	w.legacy(b, "dev-1")
	if _, err := store.Exec(w.ctx, w.s.Pool, `UPDATE at_threads SET status = 'done' WHERE id = $1`, b.ID); err != nil {
		t.Fatal(err)
	}
	briefs, err := w.s.EmployeeBriefs(w.ctx, w.s.Pool, "p1", nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range briefs {
		got = append(got, fmt.Sprintf("%s:%v", e.Name, e.Staff))
	}
	if strings.Join(got, " ") != "lead-1:false dev-1:false dev-1:true dev-2:true" {
		t.Fatalf("project-wide briefs: %v", got)
	}
}

// TestEmployeeBriefModel: a brief names the agent and model the employee runs (Model): its
// agent's model, under /model (the project's picks are not a member's); a copy from before roles had several
// runtimes runs the employee's runtime.
func TestEmployeeBriefModel(t *testing.T) {
	w := newStaffWorld(t)
	dev := member("dev")
	dev.Agents = []store.RoleAgent{{ID: "claude", Runtime: "claude", Model: "opus", Enabled: true}, {ID: "fast", Runtime: "claude", Model: "sonnet", Enabled: true}}
	w.hire(dev, 1)
	brief := func() string {
		t.Helper()
		e, err := ProjectMemberByName(w.ctx, w.s.Pool, "p1", "dev-1")
		if err != nil {
			t.Fatal(err)
		}
		b, err := w.s.EmployeeBriefOf(w.ctx, w.s.Pool, e.ID)
		if err != nil {
			t.Fatal(err)
		}
		return b.AgentID + " " + b.Model
	}
	steps := []struct{ sql, want string }{
		{`UPDATE at_employees SET agent_id = 'fast' WHERE name = 'dev-1'`, "fast sonnet"},
		{`UPDATE at_projects SET lead_pick = '{"agent":"fast","model":"proj"}' WHERE id = 'p1'`, "fast sonnet"}, // no project model for members (#151)
		{`UPDATE at_employees SET model = 'picked' WHERE name = 'dev-1'`, "fast picked"},
		{`UPDATE at_employees SET runtime = 'codex', model = '', agent_id = '', spec = spec - 'agents' - 'runtimes' - 'runtime' WHERE name = 'dev-1'`, "codex "},
	}
	for _, s := range steps {
		w.exec(s.sql)
		if got := brief(); got != s.want {
			t.Fatalf("after %s: %q, want %q", s.sql, got, s.want)
		}
	}
}
