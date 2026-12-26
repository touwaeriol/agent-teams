package core

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestPhaseGroups: every phase that waits on the user is in the waiting group.
func TestPhaseGroups(t *testing.T) {
	now := time.Now()
	for want, vs := range map[string][]ThreadView{
		"waiting":  {{Status: "waiting"}, {Status: "running", RemindedAt: &now}, {Status: "review", Delivery: ThreadDelivery{Value: "manual", Source: "project"}}},
		"active":   {{Status: "queued"}, {Status: "running"}, {Status: "review", Delivery: ThreadDelivery{Value: "pr", Source: "project"}}},
		"paused":   {{Status: "paused"}},
		"done":     {{Status: "done"}, {Status: "failed", StatusSince: now}},
		"archived": {{Status: "archived"}},
	} {
		for _, v := range vs {
			if ph := PhaseOf(v); ph.Group != want {
				t.Errorf("%s %s: group %s, want %s", v.Status, ph.ID, ph.Group, want)
			}
		}
	}
}

func (w *staffWorld) milestones() MilestoneList {
	w.t.Helper()
	l, err := ProjectMilestones(w.ctx, w.s.Pool, "p1")
	if err != nil {
		w.t.Fatal(err)
	}
	return l
}

// TestMilestones: the list is stored in order as a draft until confirmed; a row keeps its threads
// when it is renamed by id or matched by title; one left out frees its threads; progress leaves
// out threads archived before they were done; rev changes with every write.
func TestMilestones(t *testing.T) {
	w := newStaffWorld(t)
	if l := w.milestones(); l.State != "none" || len(l.Items) != 0 {
		t.Fatalf("empty %+v", l)
	}
	replace := func(ds ...MilestoneDraft) error {
		return w.s.InTx(w.ctx, func(tx *Tx) error { return ReplaceMilestones(w.ctx, tx, "p1", ds) })
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	text := "登录可用"
	must(replace(MilestoneDraft{Title: "登录", DoneWhen: &text, Status: "doing"}, MilestoneDraft{Title: "支付"}))
	first := w.milestones()
	if first.State != "draft" || first.Items[0].DoneWhen != text || first.Items[0].Status != "doing" || first.Items[1].Status != "todo" {
		t.Fatalf("draft %+v", first)
	}
	login, pay := first.Items[0].ID, first.Items[1].ID
	a, b, c := w.thread("A"), w.thread("B"), w.thread("C")
	w.tx(func(tx *Tx) error {
		moved, err := SetMilestoneThreads(w.ctx, tx, "p1", login, []int{a.No, b.No, c.No})
		if len(moved) != 3 {
			t.Errorf("moved %v", moved)
		}
		return err
	})
	w.exec(`UPDATE at_threads SET status = 'done' WHERE id = $1`, a.ID)
	w.exec(`UPDATE at_threads SET status = 'archived' WHERE id = $1`, b.ID)

	// Reordered, one renamed by id, one matched by title, one new.
	must(replace(MilestoneDraft{Title: "支付", Status: "done"}, MilestoneDraft{ID: login, Title: "登录和注册"}, MilestoneDraft{Title: "上线"}))
	l := w.milestones()
	if l.Rev == first.Rev || len(l.Items) != 3 || l.Items[0].ID != pay || l.Items[0].DoneAt == nil || l.Items[1].ID != login {
		t.Fatalf("replaced %+v", l)
	}
	if m := l.Items[1]; m.DoneWhen != text || m.Status != "doing" || m.TasksTotal != 2 || m.TasksDone != 1 {
		t.Fatalf("kept %+v", m)
	}
	w.tx(func(tx *Tx) error { _, err := ConfirmMilestones(w.ctx, tx, "p1"); return err })
	if l := w.milestones(); l.State != "ready" {
		t.Fatalf("confirmed %+v", l)
	}

	for want, ds := range map[error][]MilestoneDraft{
		ErrMilestoneTitle:    {{Title: "x"}, {Title: " x "}},
		ErrMilestoneUnknown:  {{ID: "ms_none", Title: "x"}},
		ErrMilestonesTooMany: make([]MilestoneDraft, MaxMilestones+1),
	} {
		if err := replace(ds...); err != want {
			t.Errorf("%v, want %v", err, want)
		}
	}
	if len(w.milestones().Items) != 3 {
		t.Fatal("a refused list was stored in part")
	}

	todo := MilestoneTodo
	w.tx(func(tx *Tx) error { return UpdateMilestone(w.ctx, tx, "p1", pay, MilestoneChange{Status: &todo}) })
	if m := w.milestones().Items[0]; m.DoneAt != nil || m.Status != "todo" {
		t.Fatalf("reopened %+v", m)
	}
	must(replace(MilestoneDraft{Title: "上线"}))
	if th, err := ThreadByID(w.ctx, w.s.Pool, c.ID); err != nil || th.MilestoneID != nil {
		t.Fatalf("thread of a deleted milestone %v %v", th.MilestoneID, err)
	}
	if _, err := MilestoneByRef(w.ctx, w.s.Pool, "p1", "登录"); err != ErrMilestoneUnknown {
		t.Fatalf("by a gone title: %v", err)
	}
}

// TestDoneCountIsThePhase: MilestoneList.Done counts the threads PhaseOf puts in the done group.
func TestDoneCountIsThePhase(t *testing.T) {
	w := newStaffWorld(t)
	for i, set := range []string{"status = 'done'", "status = 'done', reminded_at = now()", "status = 'running'", "status = 'paused'",
		"status = 'failed', status_since = now()", "status = 'failed', status_since = now(), reminded_at = now()",
		"status = 'failed', status_since = now() - interval '11 minutes'",
		"status = 'failed', status_since = NULL, finished_at = now() - interval '11 minutes'",
		"status = 'archived', archived_from = 'done'"} {
		w.exec(`UPDATE at_threads SET `+set+` WHERE id = $1`, w.thread(fmt.Sprint("T", i)).ID)
	}
	ts, err := Threads(w.ctx, w.s.Pool, "p1", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{}
	for _, th := range ts {
		v, err := w.s.ThreadViewOf(w.ctx, w.s.Pool, th)
		if err != nil {
			t.Fatal(err)
		}
		want[v.Phase.Group]++
	}
	if l := w.milestones(); l.Done != want["done"] || l.Archived != want["archived"] || l.Done != 2 || l.Archived != 1 {
		t.Fatalf("done %d archived %d, the phases say %v", l.Done, l.Archived, want)
	}
}

// TestMilestoneRules: another milestone's title is refused, swapping two is not; writing what is
// there keeps rev; reaching done is recorded once, as a notification unless the user did it, and not
// for one that is new; only a draft is confirmed, and an emptied list starts over as one.
func TestMilestoneRules(t *testing.T) {
	w := newStaffWorld(t)
	replace := func(ds ...MilestoneDraft) {
		t.Helper()
		w.tx(func(tx *Tx) error { return ReplaceMilestones(w.ctx, tx, "p1", ds) })
	}
	update := func(id string, ch MilestoneChange) error {
		return w.s.InTx(w.ctx, func(tx *Tx) error { return UpdateMilestone(w.ctx, tx, "p1", id, ch) })
	}
	confirm := func(want bool) {
		t.Helper()
		w.tx(func(tx *Tx) error {
			if got, err := ConfirmMilestones(w.ctx, tx, "p1"); got != want || err != nil {
				t.Errorf("confirmed %v %v, want %v", got, err, want)
			}
			return nil
		})
	}
	confirm(false) // nothing to confirm
	replace(MilestoneDraft{Title: "登录"}, MilestoneDraft{Title: "支付"}, MilestoneDraft{Title: "调研", Status: MilestoneDone})
	l := w.milestones()
	login, pay := l.Items[0].ID, l.Items[1].ID

	taken, own, done := " 支付 ", " 登录 ", MilestoneDone
	if err := update(login, MilestoneChange{Title: &taken}); err != ErrMilestoneTitle {
		t.Fatalf("a taken title: %v", err)
	}
	if err := update("ms_none", MilestoneChange{Status: &done}); err != ErrNotFound {
		t.Fatalf("unknown: %v", err)
	}
	if err := update(login, MilestoneChange{Title: &own}); err != nil || w.milestones().Rev != l.Rev {
		t.Fatalf("its own title: %v, rev %s, want %s", err, w.milestones().Rev, l.Rev)
	}
	replace(MilestoneDraft{ID: login, Title: "支付"}, MilestoneDraft{ID: pay, Title: "登录"}, MilestoneDraft{Title: "调研"})
	if l := w.milestones(); l.Items[0].ID != login || l.Items[0].Title != "支付" || l.Items[1].Title != "登录" {
		t.Fatalf("swapped %+v", l.Items)
	}

	for range 2 {
		if err := update(login, MilestoneChange{Status: &done}); err != nil {
			t.Fatal(err)
		}
	}
	replace(MilestoneDraft{ID: login, Title: "支付"}, MilestoneDraft{ID: pay, Title: "登录", Status: MilestoneDone}, MilestoneDraft{Title: "调研"})
	var fed []struct {
		Title, UserID, URL string
		PushAt             *time.Time
	}
	if err := w.s.Pool.Gorm(w.ctx).Table("at_feed").Where("kind = ?", FeedMilestoneDone).Order("id").Scan(&fed).Error; err != nil {
		t.Fatal(err)
	}
	if len(fed) != 2 || fed[0].Title != "支付" || fed[0].PushAt != nil || fed[1].Title != "登录" || fed[1].PushAt == nil ||
		fed[0].UserID != "u1" || fed[0].URL != "/projects/p1" {
		t.Fatalf("feed %+v", fed)
	}

	confirm(true)
	confirm(false)
	replace()
	replace(MilestoneDraft{Title: "重来"})
	if l := w.milestones(); l.State != "draft" {
		t.Fatalf("after an emptied list %+v", l)
	}
}

// TestFeed: the project's changes hold every kind after a time, 动态 only the inbox kinds; a
// position never moves back; an unknown kind is refused; another user reads nothing.
func TestFeed(t *testing.T) {
	w := newStaffWorld(t)
	th, p := w.thread("A"), "p1"
	add := func(n NewFeed) error {
		n.UserID = "u1"
		return w.s.InTx(w.ctx, func(tx *Tx) error { return AddFeed(w.ctx, tx, n) })
	}
	for _, n := range []NewFeed{
		{ProjectID: &p, ThreadID: &th.ID, Kind: FeedPROpened, Words: titled(msg.T("#{no} {title} 的 PR 已合并", "no", 1, "title", "A")), Detail: "o/r", Data: map[string]any{"repo": "o/r"}},
		{ProjectID: &p, ThreadID: &th.ID, Kind: FeedThreadDone, Title: "完成"},
		{Kind: FeedDigest, Title: "摘要", Data: DigestData{Projects: []DigestPart{{"p1", "一切顺利"}, {"p2", "别的"}}}},
	} {
		if err := add(n); err != nil {
			t.Fatal(err)
		}
	}
	if err := add(NewFeed{Kind: "nope", Title: "x"}); err == nil {
		t.Fatal("unknown kind stored")
	}
	kinds := func(es []FeedEntry, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range es {
			out = append(out, e.Kind)
		}
		return strings.Join(out, ",")
	}
	hourAgo := time.Now().Add(-time.Hour)
	if got := kinds(ProjectChanges(w.ctx, w.s.Pool, "u1", p, hourAgo, 10)); got != "thread_done,pr_opened" {
		t.Fatalf("changes %s", got)
	}
	if got := kinds(ProjectChanges(w.ctx, w.s.Pool, "u2", p, hourAgo, 10)); got != "" {
		t.Fatalf("another user's changes %s", got)
	}
	// The platform's own words come translatable, beside what else data holds; the rest as it was written.
	w.exec(`UPDATE at_feed SET data = jsonb_set(data, '{held}', 'true') WHERE kind = 'pr_opened' AND data->>'repo' = 'o/r'`)
	es, err := ProjectChanges(w.ctx, w.s.Pool, "u1", p, hourAgo, 10)
	if err != nil || es[0].TitleText != nil || es[0].DetailText != nil || es[0].Title != "完成" {
		t.Fatalf("somebody's words %+v %v", es, err)
	}
	if e := es[1]; e.TitleText == nil || e.Title != "#1 A 的 PR 已合并" || e.TitleText.String() != e.Title || e.DetailText != nil || e.Detail != "o/r" {
		t.Fatalf("the platform's words %+v", e)
	}
	top, err := InboxFeed(w.ctx, w.s.Pool, "u1", 0, 1)
	if kinds(top, err) != "digest" || top[0].ProjectID != nil {
		t.Fatalf("inbox %+v", top)
	}
	next, err := InboxFeed(w.ctx, w.s.Pool, "u1", top[0].ID, 10)
	if kinds(next, err) != "thread_done" || next[0].ThreadNo == nil || *next[0].ThreadNo != th.No || next[0].Project != "A" {
		t.Fatalf("second page %+v", next)
	}
	ds, err := ProjectDigests(w.ctx, w.s.Pool, "u1", p, 5)
	if err != nil || len(ds) != 1 || ds[0].Text != "一切顺利" {
		t.Fatalf("digests %+v %v", ds, err)
	}
	for _, at := range []time.Time{time.Now().Add(time.Minute), hourAgo} {
		if err := MarkFeedSeen(w.ctx, w.s.Pool, "u1", at); err != nil {
			t.Fatal(err)
		}
		if seen, n, err := FeedSeen(w.ctx, w.s.Pool, "u1"); err != nil || seen == nil || seen.Before(hourAgo.Add(time.Minute)) || n != 0 {
			t.Fatalf("seen %v, %d new, %v", seen, n, err)
		}
	}
	if err := MarkProjectSeen(w.ctx, w.s.Pool, "u2", p, time.Now()); err != ErrNotFound {
		t.Fatalf("another user's position: %v", err)
	}
}

// TestRaiseFinding: a problem is raised once; it comes back only after it went away by itself.
func TestRaiseFinding(t *testing.T) {
	w := newStaffWorld(t)
	raise := func(title string) (id string, raised bool) {
		w.tx(func(tx *Tx) (err error) {
			id, raised, err = RaiseFinding(w.ctx, tx, NewFinding{ProjectID: "p1", Source: FindingFromRule, DedupeKey: "k", Title: title})
			return err
		})
		return id, raised
	}
	id, raised := raise("卡了 3 天")
	if !raised {
		t.Fatal("not raised")
	}
	for _, c := range []struct {
		status string
		again  bool
	}{{FindingOpen, false}, {FindingHanded, false}, {FindingIgnored, false}, {FindingResolved, true}} {
		w.exec(`UPDATE at_observer_findings SET status = $2 WHERE id = $1`, id, c.status)
		if back, raised := raise("又卡了"); raised != c.again || raised && back != id {
			t.Fatalf("%s: raised %v (%s)", c.status, raised, back)
		}
	}
	fs, err := Findings(w.ctx, w.s.Pool, "p1", []string{FindingOpen}, 10)
	if err != nil || len(fs) != 1 || fs[0].Title != "又卡了" || fs[0].Severity != FindingNormal || fs[0].TitleText != nil {
		t.Fatalf("findings %+v %v", fs, err)
	}
	// Back in the platform's words.
	w.exec(`UPDATE at_observer_findings SET status = 'resolved' WHERE id = $1`, id)
	w.tx(func(tx *Tx) error {
		_, _, err := RaiseFinding(w.ctx, tx, NewFinding{ProjectID: "p1", Source: FindingFromRule, DedupeKey: "k", Words: titled(msg.T("{n} 天", "n", 3))})
		return err
	})
	fs, err = Findings(w.ctx, w.s.Pool, "p1", []string{FindingOpen}, 10)
	if err != nil || len(fs) != 1 || fs[0].Title != "3 天" || fs[0].TitleText == nil || fs[0].TitleText.Params["n"] != "3" || fs[0].DetailText != nil {
		t.Fatalf("findings %+v %v", fs, err)
	}
}

// TestFindingsOrder: the serious ones come first, then the newest, also when only some are asked for.
func TestFindingsOrder(t *testing.T) {
	w := newStaffWorld(t)
	for i, severity := range []string{FindingSerious, FindingNormal, FindingSerious, FindingNormal} {
		w.exec(`INSERT INTO at_observer_findings (id, project_id, source, severity, dedupe_key, title, created_at)
			VALUES ($1, 'p1', 'goal', $2, $1, $1, now() + make_interval(mins => $3))`, fmt.Sprint("f", i), severity, i)
	}
	for limit, want := range map[int]string{10: "f2,f0,f3,f1", 2: "f2,f0"} {
		fs, err := Findings(w.ctx, w.s.Pool, "p1", []string{FindingOpen}, limit)
		var ids []string
		for _, f := range fs {
			ids = append(ids, f.ID)
		}
		if got := strings.Join(ids, ","); err != nil || got != want {
			t.Errorf("first %d: %s %v, want %s", limit, got, err, want)
		}
	}
}

// TestObserverRun: the observer's run belongs to no thread, one at a time in a project, and stays
// out of the sub-agent lists.
func TestObserverRun(t *testing.T) {
	w := newStaffWorld(t)
	spawn := func() (r AgentRun, err error) {
		err = w.s.InTx(w.ctx, func(tx *Tx) error {
			r, err = InsertAgentRun(w.ctx, tx, NewAgentRun{ProjectID: "p1", UserID: "u1", ParentID: "oc_1", DefKind: RunDefRole, DefName: "observer",
				Spec: RunSpec{Runtime: "claude"}, Instruction: "x", ReadOnly: true})
			return err
		})
		return r, err
	}
	r, err := spawn()
	if err != nil || !r.Observer() || r.ThreadID != "" || r.Handle != ObserverHandle || r.Branch != "" {
		t.Fatalf("run %+v %v", r, err)
	}
	if _, err := spawn(); err == nil {
		t.Fatal("two live observers in a project")
	}
	list, _, err := ListProjectAgentRuns(w.ctx, w.s.Pool, "u1", "p1", ProjectRunFilter{Limit: 10})
	if err != nil || len(list) != 0 {
		t.Fatalf("listed %+v %v", list, err)
	}
	office, err := OfficeAgentRuns(w.ctx, w.s.Pool, "u1", "p1", time.Now().Add(-time.Hour), 10)
	if err != nil || len(office) != 0 {
		t.Fatalf("office %+v %v", office, err)
	}
}

// TestPruneActivity: only what is past its retention goes; the latest completed check and the
// findings the user dealt with stay.
func TestPruneActivity(t *testing.T) {
	w := newStaffWorld(t)
	w.exec(`INSERT INTO at_feed (user_id, project_id, kind, title, created_at) VALUES
			('u1', 'p1', 'pr_opened', 'old', now() - interval '91 days'), ('u1', 'p1', 'pr_opened', 'new', now());
		INSERT INTO at_observer_checks (id, project_id, trigger, status, created_at) VALUES
			('older', 'p1', 'daily', 'completed', now() - interval '99 days'), ('latest', 'p1', 'daily', 'completed', now() - interval '95 days'),
			('skipped', 'p1', 'daily', 'skipped', now() - interval '92 days'), ('fresh', 'p1', 'daily', 'skipped', now());
		INSERT INTO at_observer_findings (id, project_id, source, dedupe_key, title, status, updated_at) VALUES
			('gone', 'p1', 'rule', 'a', 'x', 'resolved', now() - interval '91 days'), ('ignored', 'p1', 'rule', 'b', 'x', 'ignored', now() - interval '91 days')`)
	if n, err := (&store.Store{}).On(w.s.Pool).PruneActivity(w.ctx, time.Now()); err != nil || n != 4 {
		t.Fatalf("pruned %d %v", n, err)
	}
	var left []string
	if err := w.s.Pool.Gorm(w.ctx).Raw(`SELECT title FROM at_feed UNION ALL SELECT id FROM at_observer_checks UNION ALL SELECT id FROM at_observer_findings`).
		Scan(&left).Error; err != nil {
		t.Fatal(err)
	}
	slices.Sort(left)
	if got := strings.Join(left, ","); got != "fresh,ignored,latest,new" {
		t.Fatalf("left %s", got)
	}
}
