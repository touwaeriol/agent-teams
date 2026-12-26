package core

import (
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// viewWorld adds to staffWorld the rows a ThreadView reads: a coordinator conversation for the
// source messages, and node n1 reporting its root.
func newViewWorld(t *testing.T) *staffWorld {
	w := newStaffWorld(t)
	w.hire(member("dev"), 2)
	w.exec(`UPDATE at_nodes SET last_hello = '{"root":"/srv/agent"}' WHERE id = 'n1';
INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('cv', 'u1', 'c', 'p1', 'coordinator')`)
	return w
}

// openThread creates and instantiates a thread from n (project p1, user u1, a lead).
func (w *staffWorld) openThread(n NewThread) Thread {
	w.t.Helper()
	n.ProjectID, n.UserID = "p1", "u1"
	if n.Roles == nil {
		n.Roles = []store.Role{lead()}
	}
	var th Thread
	w.tx(func(tx *Tx) error {
		var err error
		if th, err = CreateThread(w.ctx, tx, n); err != nil {
			return err
		}
		_, err = InstantiateThread(w.ctx, tx, th, nil)
		return err
	})
	th, err := ThreadByID(w.ctx, w.s.Pool, th.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	return th
}

// sourceMessage stores a user's message in the coordinator chat with two attachments, the
// second one expired.
func (w *staffWorld) sourceMessage(id int64) *int64 {
	w.t.Helper()
	a1, a2 := fmt.Sprintf("att%d_ok", id), fmt.Sprintf("att%d_gone", id)
	w.exec(`INSERT INTO at_attachments (id, user_id, project_id, name, content_type, size, state) VALUES
		($1, 'u1', 'p1', 'a.png', 'image/png', 1, 'ready'), ($2, 'u1', 'p1', 'b.png', 'image/png', 2, 'expired')`, a1, a2)
	w.exec(`INSERT INTO at_messages (id, conversation_id, role, content, meta) VALUES ($1, 'cv', 'user', 'do it',
		jsonb_build_object('attachments', jsonb_build_array(
			jsonb_build_object('id', $2::text, 'name', 'a.png', 'content_type', 'image/png', 'size', 1),
			jsonb_build_object('id', $3::text, 'name', 'b.png', 'content_type', 'image/png', 'size', 2))))`, id, a1, a2)
	return &id
}

// richThreads builds threads in every state a ThreadView distinguishes.
func richThreads(w *staffWorld) []Thread {
	solo := lead()
	solo.Solo = true
	a := w.openThread(NewThread{Title: "A", Brief: "brief", SourceMessageID: w.sourceMessage(1001)})
	b := w.openThread(NewThread{Title: "B", Brief: "forwarded", ForwardedBrief: true})
	c := w.openThread(NewThread{Title: "C sub", ParentID: &a.ID, Brief: "x"}) // no source message
	d := w.openThread(NewThread{Title: "D solo", Brief: "hi", Roles: []store.Role{solo}})
	e := w.openThread(NewThread{Title: "E queued"})
	w.openThread(NewThread{Title: "F queued"})
	g := w.openThread(NewThread{Title: "G bare"})
	w.exec(`UPDATE at_threads SET status = 'running' WHERE id IN ($1, $2, $3)`, a.ID, c.ID, d.ID)
	w.exec(`UPDATE at_threads SET status = 'review', merge_error = 'checks failed' WHERE id = $1`, b.ID)
	w.exec(`UPDATE at_threads SET status = 'done' WHERE id = $1`, g.ID)
	// Members: dev-1 runs in a (busy elsewhere seen from b, where its task is done); dev-2 has a
	// pending task in b and a session in c; a legacy dev-2 of b hides the project member there.
	w.task(a, "dev-1", "running")
	w.task(b, "dev-1", "done")
	w.task(b, "dev-2", "pending")
	w.task(a, "", "cancelled")
	w.exec(`INSERT INTO at_employees (id, project_id, thread_id, name, tier, role, runtime, spec)
		SELECT 'em_legacy', project_id, $1, name, tier, role, runtime, spec FROM at_employees
		WHERE project_id = 'p1' AND thread_id IS NULL AND name = 'dev-2'`, b.ID)
	w.exec(`INSERT INTO at_agent_sessions (id, employee_id, thread_id, node_id, runtime, cwd, state, opened_at)
		SELECT 's_dev2', id, $1, 'n3', 'claude', 'w', 'closed', now() - interval '1 hour' FROM at_employees WHERE name = 'dev-2' AND thread_id IS NULL`, c.ID)
	w.exec(`INSERT INTO at_agent_sessions (id, employee_id, thread_id, node_id, runtime, cwd, state, opened_at, context_used, context_max)
		SELECT x.id, e.id, $1, 'n1', 'claude', 'ws/d', x.state, now() - x.age, 100, 200 FROM at_employees e,
		(VALUES ('s_d_old', 'closed', interval '2 hours'), ('s_d_new', 'idle', interval '1 minute')) AS x(id, state, age)
		WHERE e.thread_id = $1 AND e.tier = 'lead'`, d.ID)
	w.exec(`INSERT INTO at_main_tasks (id, thread_id, pos, title, status) VALUES ('m1', $1, 1, 'one', 'done'), ('m2', $1, 2, 'two', 'doing')`, a.ID)
	w.exec(`INSERT INTO at_questions (conversation_id, id, project_id, thread_id, asker, audience, kind, text, status) VALUES
		($1, 'q1', 'p1', $1, 'lead', 'user', 'question', 'x', 'open'), ($1, 'q2', 'p1', $1, 'lead', 'user', 'approval', 'x', 'open'),
		($1, 'q3', 'p1', $1, 'lead', 'user', 'question', 'x', 'answered'), ($2, 'q1', 'p1', $2, 'lead', 'user', 'question', 'x', 'open')`, a.ID, b.ID)
	w.exec(`INSERT INTO at_deliverables (id, project_id, thread_id, kind, title, detail, created_at, updated_at) VALUES
		('dl_1', 'p1', $1, 'doc', 'one', '{}', now() - interval '3 hours', now() - interval '3 hours'),
		('dl_2', 'p1', $1, 'doc', 'two', '{}', now() - interval '2 hours', now() + interval '1 hour'),
		('dl_3', 'p1', $1, 'image', 'shot', '{"hosted":"true","render":"image"}', now(), now()),
		('dl_4', 'p1', $2, 'design', 'b', '{}', now(), now())`, a.ID, b.ID)
	w.exec(`INSERT INTO at_usage (id, session_id, project_id, thread_id, turn_id, cost_usd) VALUES
		(1, 's_dev2', 'p1', $1, 't1', 0.25), (2, 's_dev2', 'p1', $1, 't2', 0.5), (3, 's_d_new', 'p1', $2, 't3', 1)`, a.ID, d.ID)
	w.exec(`INSERT INTO at_messages (id, conversation_id, role, content, created_at) VALUES
		(2001, $1, 'leader', 'first', now() - interval '5 hours'), (2002, $1, 'user', 'hey', now() - interval '4 hours'),
		(2003, $1, 'leader', 'latest', now() + interval '2 hours'), (2004, $2, 'user', 'only', now() + interval '3 hours')`, a.ID, e.ID)
	w.exec(`INSERT INTO at_thread_repos (thread_id, repo, base_branch) VALUES ($1, 'o/b', 'main'), ($1, 'o/a', 'develop')`, a.ID)
	all, err := Threads(w.ctx, w.s.Pool, "p1", nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return all
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestThreadViewsOfMatchesPerThread: the batch renders every thread exactly as the per-thread
// implementation it replaced, and ThreadViewOf agrees with both.
func TestThreadViewsOfMatchesPerThread(t *testing.T) {
	w := newViewWorld(t)
	ts := richThreads(w)
	got, err := w.s.ThreadViewsOf(w.ctx, w.s.Pool, ts)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(ts) {
		t.Fatalf("%d views for %d threads", len(got), len(ts))
	}
	for i, th := range ts {
		want, err := w.s.legacyThreadViewOf(w.ctx, w.s.Pool, th)
		if err != nil {
			t.Fatal(err)
		}
		if g, w := asJSON(t, got[i]), asJSON(t, want); g != w {
			t.Fatalf("thread %s:\nbatch %s\nper-thread %s", th.Title, g, w)
		}
		one, err := w.s.ThreadViewOf(w.ctx, w.s.Pool, th)
		if err != nil {
			t.Fatal(err)
		}
		if asJSON(t, one) != asJSON(t, want) {
			t.Fatalf("ThreadViewOf %s differs", th.Title)
		}
	}
	for _, v := range got { // PhaseOf reads it
		if v.Delivery.Value == "" || v.Delivery.Source == "" {
			t.Fatalf("%s: delivery not filled: %+v", v.Title, v.Delivery)
		}
	}
	// The fixture reaches what it is for.
	byTitle := map[string]ThreadView{}
	for _, v := range got {
		byTitle[v.Title] = v
	}
	a, b, d, f := byTitle["A"], byTitle["B"], byTitle["D solo"], byTitle["F queued"]
	switch {
	case len(a.Members) < 2 || len(a.MainTasks) != 2 || a.Counts.Waiting != 2 || len(a.Repos) != 2 || a.CostUSDEst == nil:
		t.Fatalf("A %+v", a)
	case a.LeadLast == nil || a.LeadLast.Text != "latest" || a.LatestDeliverable == nil || a.LatestDeliverable.ID != "dl_2":
		t.Fatalf("A lead/deliverable %+v %+v", a.LeadLast, a.LatestDeliverable)
	case a.Dispatch == nil || a.Dispatch.Source == nil || len(a.Dispatch.Source.Attachments) != 2 || !a.Dispatch.Source.Attachments[1].Expired:
		t.Fatalf("A dispatch %+v", a.Dispatch)
	case byTitle["C sub"].ParentNo == nil || byTitle["C sub"].Dispatch == nil || byTitle["C sub"].Dispatch.Source != nil:
		t.Fatalf("C %+v", byTitle["C sub"])
	case b.Counts.Waiting != 2 || b.Dispatch != nil:
		t.Fatalf("B %+v", b)
	case d.Session == nil || d.Session.Cwd != "/srv/agent/ws/d" || d.Session.State != "idle":
		t.Fatalf("D session %+v", d.Session)
	case f.QueuePosition == nil || *f.QueuePosition != 1:
		t.Fatalf("F queue %v", f.QueuePosition)
	}
	busy := false
	for _, m := range b.Members {
		busy = busy || m.BusyElsewhere
	}
	if !busy {
		t.Fatalf("no member of B is busy elsewhere: %+v", b.Members)
	}
	if empty, err := w.s.ThreadViewsOf(w.ctx, w.s.Pool, nil); err != nil || len(empty) != 0 {
		t.Fatalf("no threads: %v %v", empty, err)
	}
}

// queryCounter counts the statements run on the world's pool; the returned func runs fn and
// returns how many it ran.
func queryCounter(w *staffWorld) func(fn func()) int {
	w.t.Helper()
	var n atomic.Int64
	cb := w.s.Pool.Gorm(w.ctx).Callback()
	inc := func(*gorm.DB) { n.Add(1) }
	for _, err := range []error{cb.Query().Before("gorm:query").Register("test:count", inc),
		cb.Row().Before("gorm:row").Register("test:count", inc), cb.Raw().Before("gorm:raw").Register("test:count", inc)} {
		if err != nil {
			w.t.Fatal(err)
		}
	}
	return func(fn func()) int {
		before := n.Load()
		fn()
		return int(n.Load() - before)
	}
}

// TestThreadViewsOfQueryCount: the batch runs as many statements for 20 threads as for one,
// each thread having everything that costs a query (parent, source message with attachments,
// queued, deliverable, cost, messages, plan, repos); the per-thread one grows with the count.
func TestThreadViewsOfQueryCount(t *testing.T) {
	w := newViewWorld(t)
	parent := w.openThread(NewThread{Title: "parent"})
	var ts []Thread
	for i := 0; i < 50; i++ {
		th := w.openThread(NewThread{Title: fmt.Sprint("t", i), ParentID: &parent.ID, Brief: "b", SourceMessageID: w.sourceMessage(int64(3000 + i))})
		w.exec(`INSERT INTO at_messages (conversation_id, role, content) VALUES ($1, 'leader', 'hi')`, th.ID)
		w.exec(`INSERT INTO at_main_tasks (id, thread_id, pos, title) VALUES ($2, $1, 1, 'x')`, th.ID, fmt.Sprint("m", i))
		w.exec(`INSERT INTO at_deliverables (id, project_id, thread_id, kind, title) VALUES ($2, 'p1', $1, 'doc', 'd')`, th.ID, fmt.Sprint("dl", i))
		w.exec(`INSERT INTO at_thread_repos (thread_id, repo) VALUES ($1, 'o/r')`, th.ID)
		ts = append(ts, th)
	}
	w.task(ts[0], "dev-1", "running")
	countQueries := queryCounter(w)
	batch := func(n int) int {
		return countQueries(func() {
			if _, err := w.s.ThreadViewsOf(w.ctx, w.s.Pool, ts[:n]); err != nil {
				t.Fatal(err)
			}
		})
	}
	perThread := func(n int) int {
		return countQueries(func() {
			for _, th := range ts[:n] {
				if _, err := w.s.legacyThreadViewOf(w.ctx, w.s.Pool, th); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	one := batch(1)
	for _, n := range []int{1, 10, 20, 50} {
		got := batch(n)
		t.Logf("threads %d: batch %d statements, per-thread %d", n, got, perThread(n))
		if got != one {
			t.Fatalf("%d threads ran %d statements, one ran %d", n, got, one)
		}
	}
	if perThread(10) <= one {
		t.Fatalf("the per-thread reference should grow: %d vs %d", perThread(10), one)
	}
}

// TestThreadNosOf: one lookup for many items; nil and unknown threads read as no number.
func TestThreadNosOf(t *testing.T) {
	w := newViewWorld(t)
	a, b := w.openThread(NewThread{Title: "A"}), w.openThread(NewThread{Title: "B"})
	items := []*string{&a.ID, nil, &b.ID, ptr("gone"), &a.ID}
	countQueries := queryCounter(w)
	var noOf func(*string) *int
	if n := countQueries(func() {
		var err error
		if noOf, err = ThreadNosOf(w.ctx, w.s.Pool, items, func(id *string) *string { return id }); err != nil {
			t.Fatal(err)
		}
	}); n != 1 {
		t.Fatalf("%d statements", n)
	}
	var got []any
	for _, it := range items {
		if no := noOf(it); no != nil {
			got = append(got, *no)
		} else {
			got = append(got, nil)
		}
	}
	if fmt.Sprint(got) != fmt.Sprint([]any{a.No, nil, b.No, nil, a.No}) {
		t.Fatalf("numbers %v", got)
	}
}

func ptr[T any](v T) *T { return &v }
