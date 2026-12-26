package engine_test

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func (tm *team) batch(t *testing.T, action string, ids ...string) orchapi.ThreadBatchResult {
	t.Helper()
	var out orchapi.ThreadBatchResult
	tm.b.must(200, "POST", "/api/projects/"+tm.projectID+"/threads/batch", map[string]any{"action": action, "ids": ids}, &out)
	if out.Done == nil || out.Skipped == nil {
		t.Fatalf("%s: a null list in %+v", action, out)
	}
	return out
}

// newThreads opens n threads in the project.
func (tm *team) newThreads(t *testing.T, n int) []core.ThreadView {
	t.Helper()
	out := make([]core.ThreadView, n)
	for i := range out {
		tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": fmt.Sprint("批量", i), "brief": "b"}, &out[i])
	}
	return out
}

// subthread opens a subthread of the team's thread.
func (tm *team) subthread(t *testing.T, title string) core.Thread {
	t.Helper()
	tm.lead.mustCall("open_subthread", map[string]any{"title": title, "brief": "x"})
	var no int
	if err := store.QueryRow(tm.w.ctx, tm.w.e.Core.Pool, `SELECT max(no) FROM at_threads WHERE project_id = $1`, tm.projectID).Scan(&no); err != nil {
		t.Fatal(err)
	}
	th, err := core.ThreadByNo(tm.w.ctx, tm.w.e.Core.Pool, tm.projectID, no)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func (tm *team) statusOf(t *testing.T, id string) string {
	t.Helper()
	th, err := core.ThreadByID(tm.w.ctx, tm.w.e.Core.Pool, id)
	if err != nil {
		t.Fatal(err)
	}
	return th.Status
}

func doneIDs(r orchapi.ThreadBatchResult) []string {
	ids := make([]string, len(r.Done))
	for i, d := range r.Done {
		ids[i] = d.ID
	}
	slices.Sort(ids)
	return ids
}

func viewIDs(vs []core.ThreadView) []string {
	ids := make([]string, len(vs))
	for i, v := range vs {
		ids[i] = v.ID
	}
	slices.Sort(ids)
	return ids
}

func skippedAs(r orchapi.ThreadBatchResult, id string) string {
	for _, s := range r.Skipped {
		if s.ID == id && s.Reason != "" {
			return s.Code
		}
	}
	return ""
}

// told are the messages of a conversation with this text.
func (tm *team) told(t *testing.T, conv, part string) []string {
	t.Helper()
	var out []string
	for _, m := range threadMessages(t, tm, conv) {
		if strings.Contains(m.Content, part) {
			out = append(out, m.Content)
		}
	}
	return out
}

// TestBatchActions: each action changes the threads it applies to once, however often they are named,
// skips the ones that are so already, audits each like the single route, and undoing takes done as it is.
func TestBatchActions(t *testing.T) {
	tm := startTeam(t)
	ids := viewIDs(tm.newThreads(t, 2))
	for _, c := range []struct{ action, audit, status string }{
		{"pin", "thread_pin", "running"}, {"unpin", "thread_unpin", "running"},
		{"complete", "thread_complete", "done"}, {"reopen", "thread_reopen", "running"},
		{"complete", "thread_complete", "done"}, {"archive", "thread_archive", "archived"}, {"unarchive", "thread_unarchive", "done"},
	} {
		audits := func() int { return tm.count(t, `SELECT count(*) FROM at_audit_log WHERE action = $1`, c.audit) }
		before := audits()
		r := tm.batch(t, c.action, ids[0], ids[1], ids[0])
		if !slices.Equal(doneIDs(r), ids) || len(r.Skipped) != 0 {
			t.Fatalf("%s: %+v", c.action, r)
		}
		if r.Done[0].No == 0 || tm.statusOf(t, ids[0]) != c.status || audits() != before+2 {
			t.Fatalf("%s: no %d, status %s, %d audits", c.action, r.Done[0].No, tm.statusOf(t, ids[0]), audits()-before)
		}
		pinned := tm.count(t, `SELECT count(*) FROM at_threads WHERE pinned_at IS NOT NULL`)
		if want := map[string]int{"pin": 2}[c.action]; pinned != want {
			t.Fatalf("%s: %d pinned", c.action, pinned)
		}
		r = tm.batch(t, c.action, ids...)
		if len(r.Done) != 0 || skippedAs(r, ids[0]) != "unchanged" || skippedAs(r, ids[1]) != "unchanged" {
			t.Fatalf("%s again: %+v", c.action, r)
		}
	}
	for _, body := range []map[string]any{{"action": "delete", "ids": ids}, {"action": "pin", "ids": []string{}}, {"action": "pin", "ids": nil}, {"action": "pin", "ids": make([]string, 201)}} {
		tm.b.must(422, "POST", "/api/projects/"+tm.projectID+"/threads/batch", body, nil)
	}
}

// TestBatchSkips: a refused thread keeps the code of the single route and leaves the others alone; one of
// another project or user reads the same as one that does not exist, and is not touched.
func TestBatchSkips(t *testing.T) {
	tm := startTeam(t)
	ths := tm.newThreads(t, 3)
	ok, inReview, archived := ths[0].ID, ths[1].ID, ths[2].ID
	tm.exec(t, `INSERT INTO at_thread_repos (thread_id, repo, base_branch, pr_number, pr_state) VALUES ($1, 'o/r', 'main', 7, 'open')`, inReview)
	tm.exec(t, `UPDATE at_threads SET status = 'review', pr_state = 'open', pr_number = 7 WHERE id = $1`, inReview)
	tm.batch(t, "archive", archived)

	var other struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "other"}, &other)
	var elsewhere, theirs core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+other.ID+"/threads", map[string]any{"title": "E", "brief": "b"}, &elsewhere)
	stranger := tm.w.signUp("stranger-batch@example.com")
	var foreign struct{ ID string }
	stranger.must(201, "POST", "/api/projects", map[string]any{"name": "theirs"}, &foreign)
	stranger.must(201, "POST", "/api/projects/"+foreign.ID+"/threads", map[string]any{"title": "S", "brief": "b"}, &theirs)

	r := tm.batch(t, "complete", inReview, "nope", elsewhere.ID, theirs.ID, archived, ok)
	if !slices.Equal(doneIDs(r), []string{ok}) || skippedAs(r, inReview) != "pr_awaiting" || skippedAs(r, archived) != "thread_not_active" {
		t.Fatalf("complete %+v", r)
	}
	for _, s := range r.Skipped {
		if hidden := s.ID != inReview && s.ID != archived; hidden && (s.Code != "not_found" || s.No != 0) || !hidden && s.No == 0 {
			t.Errorf("skipped %+v", s)
		}
	}
	if r = tm.batch(t, "reopen", archived); skippedAs(r, archived) != "thread_archived" {
		t.Fatalf("reopen an archived one %+v", r)
	}
	if tm.statusOf(t, elsewhere.ID) == "done" || tm.statusOf(t, theirs.ID) == "done" {
		t.Fatal("a thread outside the project was completed")
	}
	stranger.must(404, "POST", "/api/projects/"+tm.projectID+"/threads/batch", map[string]any{"action": "archive", "ids": []string{ok}}, nil)
}

// TestBatchArchiveTakesSubthreads: archiving a parent reports the subthreads it took along (not the one
// archived before), whether they are named too or not, and unarchiving what was done brings them all back.
func TestBatchArchiveTakesSubthreads(t *testing.T) {
	tm := startTeam(t)
	parent, a, b, before := tm.thread.ID, tm.subthread(t, "甲").ID, tm.subthread(t, "乙").ID, tm.subthread(t, "丙").ID
	tm.batch(t, "complete", b)
	tm.batch(t, "archive", before)
	want := []string{parent, a, b}
	slices.Sort(want)
	for _, ids := range [][]string{{parent}, {parent, a}, {a, parent, b}} {
		r := tm.batch(t, "archive", ids...)
		if !slices.Equal(doneIDs(r), want) || len(r.Skipped) != 0 {
			t.Fatalf("archive %v: %+v, want %v", ids, r, want)
		}
		r = tm.batch(t, "unarchive", doneIDs(r)...)
		if !slices.Equal(doneIDs(r), want) || len(r.Skipped) != 0 {
			t.Fatalf("undo %+v", r)
		}
		for id, status := range map[string]string{parent: "paused", a: "paused", b: "done", before: "archived"} {
			if got := tm.statusOf(t, id); got != status {
				t.Fatalf("after the undo %s is %s, want %s", id, got, status)
			}
		}
	}
}

// TestBatchTellsOnce: five threads completed at once are one message to the coordinator, naming each; one
// alone reads as before; subthreads go to their parent's lead, also as one; archiving tells nobody.
func TestBatchTellsOnce(t *testing.T) {
	tm := startTeam(t)
	conv := tm.coordinatorConv(t)
	ids := viewIDs(tm.newThreads(t, 5))
	subs := []string{tm.subthread(t, "甲").ID, tm.subthread(t, "乙").ID}
	tm.batch(t, "complete", append(slices.Clone(ids), subs...)...)
	_, open := expectOpen(t, tm.w, tm.n, "coordinator")
	if open.FirstMessage == nil || !strings.HasPrefix(open.FirstMessage.Text, "[Threads · 5] 用户在页面上把 5 个任务标记为完成。") {
		t.Fatalf("coordinator got %+v", open.FirstMessage)
	}
	for no := 2; no <= 6; no++ {
		if !strings.Contains(open.FirstMessage.Text, fmt.Sprintf("\n#%d · 批量%d · done", no, no-2)) {
			t.Fatalf("#%d is not in %q", no, open.FirstMessage.Text)
		}
	}
	tm.lead.expectSend("[Threads · 2] 用户在页面上把 2 个任务标记为完成。")
	if got := tm.told(t, conv, "[Thread"); len(got) != 1 {
		t.Fatalf("coordinator told %q", got)
	}
	if got := tm.told(t, tm.thread.ID, "[Threads · 2]"); len(got) != 1 {
		t.Fatalf("parent's lead told %q", got)
	}
	if ev := newestEvent(t, tm.w, conv, "[Threads · 5]", core.EventThreadStatus).Event; !strings.HasPrefix(ev.Title, "5 个任务：#") || ev.Status != "done" {
		t.Fatalf("event %+v", ev)
	}

	tm.batch(t, "reopen", ids...)
	if got := tm.told(t, conv, "[Threads · 5] 用户重新打开了 5 个任务。"); len(got) != 1 {
		t.Fatalf("reopened %q", got)
	}
	tm.batch(t, "archive", ids[1:]...)
	if got := tm.told(t, conv, "[Thread"); len(got) != 2 {
		t.Fatalf("archiving told the coordinator %q", got)
	}
	tm.batch(t, "complete", ids[0])
	th, _ := core.ThreadByID(tm.w.ctx, tm.w.e.Core.Pool, ids[0])
	if got := tm.told(t, conv, fmt.Sprintf("[Thread #%d · %s · done] 用户在页面上把任务标记为完成。", th.No, th.Title)); len(got) != 1 {
		t.Fatalf("one alone %q", tm.told(t, conv, "[Thread"))
	}
}

// TestBatchCounts: a milestone of 8 done threads stays 8/8 when some are archived, one archived before it
// was done counts nowhere; archived and done count the project's threads; milestone_id=none lists the rest.
func TestBatchCounts(t *testing.T) {
	tm, _, _ := draftMilestones(t)
	m := tm.milestones(t).Items[0]
	ids := viewIDs(tm.newThreads(t, 9))
	for _, id := range ids {
		tm.b.must(200, "PATCH", "/api/threads/"+id, map[string]any{"milestone_id": m.ID}, nil)
	}
	loose := tm.newThreads(t, 1)[0].ID
	tm.batch(t, "archive", ids[8])
	tm.batch(t, "complete", append(ids[:8:8], loose)...)
	check := func(what string, archivedDone, archived, done int) {
		t.Helper()
		for _, l := range []core.MilestoneList{tm.milestones(t), tm.home(t).Milestones} {
			if got := l.Items[0]; got.TasksTotal != 8 || got.TasksDone != 8 || got.TasksArchived != archivedDone || l.Archived != archived || l.Done != done {
				t.Fatalf("%s: %d/%d, %d archived; project archived %d done %d", what, got.TasksDone, got.TasksTotal, got.TasksArchived, l.Archived, l.Done)
			}
		}
	}
	check("done", 0, 1, 9)
	r := tm.batch(t, "archive", ids[:5]...)
	check("five archived", 5, 6, 4)
	tm.batch(t, "archive", append(ids[5:8:8], loose)...)
	check("all archived", 8, 10, 0)
	tm.batch(t, "unarchive", doneIDs(r)...)
	check("undone", 3, 5, 5)

	var none []core.ThreadView
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/threads?milestone_id=none", nil, &none)
	want := []string{loose, tm.thread.ID}
	slices.Sort(want)
	if got := viewIDs(none); !slices.Equal(got, want) {
		t.Fatalf("of no milestone %v, want %v", got, want)
	}
}

// TestArchiveStopsAMerge: archiving a thread while its accepted PR waits to be merged works, stops the
// merge, survives checks that fail meanwhile, and leaves it completable once it is unarchived.
func TestArchiveStopsAMerge(t *testing.T) {
	for _, conclusion := range []string{"success", "failure"} {
		t.Run(conclusion, func(t *testing.T) {
			c := newAcceptCase(t, "manual", "review")
			tm := &team{w: c.w, b: c.b, projectID: c.thread.ProjectID}
			requests := func() (n int) { c.set(func(gh *fakeGitHub) { n = gh.requests }); return n }
			c.set(func(gh *fakeGitHub) {
				gh.checks["sha-thread"] = []map[string]any{{"name": "verify", "status": "completed", "conclusion": conclusion}}
				gh.latency = 300 * time.Millisecond
			})
			seen := requests()
			c.accept(t)
			eventually(t, "the merge loop reads the PR", func() bool { return requests() > seen })
			if r := tm.batch(t, "archive", c.thread.ID); len(r.Done) != 1 || len(r.Skipped) != 0 {
				t.Fatalf("archive %+v", r)
			}
			time.Sleep(1500 * time.Millisecond) // that step ends
			if v := c.view(t); v.Status != "archived" || v.PRState != "open" || v.MergeError != nil || c.mergeCalls() != 0 {
				t.Fatalf("%s, PR %s, %q, %d merges", v.Status, v.PRState, mergeError(v), c.mergeCalls())
			}
			tm.batch(t, "unarchive", c.thread.ID)
			if r := tm.batch(t, "complete", c.thread.ID); len(r.Done) != 1 {
				t.Fatalf("complete after the undo %+v", r)
			}
		})
	}
}

// archiveWays are the requests that archive a thread with its subthreads.
func (tm *team) archiveWays(id string) map[string]func() (int, []byte) {
	return map[string]func() (int, []byte){
		"archive": func() (int, []byte) { return tm.b.do("POST", "/api/threads/"+id+"/archive", nil) },
		"patch": func() (int, []byte) {
			return tm.b.do("PATCH", "/api/threads/"+id, map[string]any{"title": "改名", "goal": "改目标", "pinned": true, "status": "archived"})
		},
		"batch": func() (int, []byte) {
			return tm.b.do("POST", "/api/projects/"+tm.projectID+"/threads/batch", map[string]any{"action": "archive", "ids": []string{id}})
		},
	}
}

// TestArchiveLocksTheTreeFirst: an archive that waits for one of the threads holds neither the project nor
// a thread with a higher id, so whoever it waits for can go on in the lock order; a subthread opened
// meanwhile is archived as well.
func TestArchiveLocksTheTreeFirst(t *testing.T) {
	tm, _ := lockTeam(t)
	w := tm.w
	ids := []string{tm.thread.ID, tm.subthread(t, "甲").ID, tm.subthread(t, "乙").ID}
	slices.Sort(ids)
	waits := `SELECT count(*) > 0 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`
	for name, archive := range tm.archiveWays(tm.thread.ID) {
		for i, held := range append(slices.Clone(ids), "") {
			type answer struct {
				code int
				raw  []byte
			}
			got, opened := make(chan answer, 1), ""
			tm.inTx(t, func(tx *core.Tx) error {
				if _, err := core.LockThread(w.ctx, tx, cmp.Or(held, tm.thread.ID)); err != nil {
					return err
				}
				if held == "" { // open_subthread, not committed yet
					th, err := core.CreateThread(w.ctx, tx, core.NewThread{ProjectID: tm.projectID, UserID: tm.ownerID(t), Title: "丁", ParentID: &tm.thread.ID})
					if err != nil {
						return err
					}
					opened = th.ID
				}
				go func() {
					code, raw := archive()
					got <- answer{code, raw}
				}()
				eventually(t, "the archive waits", func() bool {
					var yes bool
					return store.QueryRow(w.ctx, w.e.Core.Pool, waits).Scan(&yes) == nil && yes
				})
				if held == "" {
					return nil
				}
				if err := tx.Gorm(w.ctx).Exec(`SET LOCAL lock_timeout = '500ms'`).Error; err != nil {
					return err
				}
				for _, id := range ids[i:] {
					if _, err := core.LockThread(w.ctx, tx, id); err != nil {
						return fmt.Errorf("%s holds %s: %w", name, id, err)
					}
				}
				return core.LockProject(w.ctx, tx, tm.projectID)
			})
			if a := <-got; a.code != 200 {
				t.Fatalf("%s = %d %s", name, a.code, a.raw)
			}
			all := ids
			if opened != "" {
				all = append(slices.Clone(ids), opened)
			}
			for _, id := range all {
				if s := tm.statusOf(t, id); s != "archived" {
					t.Fatalf("%s left %s %s", name, id, s)
				}
			}
			tm.batch(t, "unarchive", all...)
		}
	}
}

// TestArchiveAndSubthreadWritesDoNotDeadlock runs archives of a parent next to writes of its subthreads
// and of the milestones.
func TestArchiveAndSubthreadWritesDoNotDeadlock(t *testing.T) {
	tm, _ := lockTeam(t)
	w, parent := tm.w, tm.thread.ID
	subs := []string{tm.subthread(t, "甲").ID, tm.subthread(t, "乙").ID, tm.subthread(t, "丙").ID}
	all := append([]string{parent}, subs...)
	ms := tm.milestones(t).Items
	ops := []lockOp{{"flip", func(n int64) error {
		return w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
			cur, err := core.LockThread(w.ctx, tx, subs[n%3])
			if err != nil {
				return err
			}
			if err := w.e.Orch.SetStatus(w.ctx, tx, cur, []string{"review", "running"}[n%2], ""); err != nil {
				return err
			}
			return tx.EmitThread(w.ctx, cur.ID)
		})
	}}, {"milestones", func(n int64) error {
		return w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
			if err := core.LockMilestones(w.ctx, tx, tm.projectID, []int{1, 2, 3, 4}); err != nil {
				return err
			}
			_, err := core.SetMilestoneThreads(w.ctx, tx, tm.projectID, ms[n%2].ID, []int{1, 2, 3, 4})
			return err
		})
	}}, {"unarchive", func(int64) error {
		code, raw := tm.b.do("POST", "/api/projects/"+tm.projectID+"/threads/batch", map[string]any{"action": "unarchive", "ids": all})
		if strings.Contains(string(raw), `"internal"`) {
			return fmt.Errorf("unarchive %s", raw)
		}
		return answered(code, raw, 200)
	}}}
	for name, archive := range tm.archiveWays(parent) {
		ops = append(ops, lockOp{name, func(int64) error {
			code, raw := archive()
			if strings.Contains(string(raw), `"internal"`) {
				return fmt.Errorf("%s", raw)
			}
			return answered(code, raw, 200, 409)
		}})
	}
	var wg sync.WaitGroup
	for _, op := range ops {
		wg.Go(func() {
			for n := range int64(25) {
				if err := op.run(n); err != nil {
					t.Errorf("%s: %v", op.name, err)
				}
			}
		})
	}
	wg.Wait()
}
