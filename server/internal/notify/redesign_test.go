package notify

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// userSends returns every "send" notification event emitted to userID, in order.
func (f *pushFixture) userSends(t *testing.T, userID string) []Notification {
	t.Helper()
	var out []Notification
	for _, n := range f.userNotes(t, userID) {
		if n.Op == OpSend {
			out = append(out, n)
		}
	}
	return out
}

// userNotes returns every "notification" user event emitted to userID, in order.
func (f *pushFixture) userNotes(t *testing.T, userID string) []Notification {
	t.Helper()
	var raw []string
	err := store.Raw(f.ctx, f.db.Pool, `SELECT payload::text FROM at_user_events WHERE user_id = $1 AND type = $2 ORDER BY seq`,
		userID, EventType).Scan(&raw).Error
	if err != nil {
		t.Fatal(err)
	}
	out := make([]Notification, len(raw))
	for i, s := range raw {
		if err := json.Unmarshal([]byte(s), &out[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func (f *pushFixture) seedProject(t *testing.T, userID, name string) (projectID, coordConv, threadID string) {
	t.Helper()
	p, err := f.db.CreateProject(f.ctx, userID, store.NewProject{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	coordConv = "conv_" + p.ID
	threadID = "th_" + p.ID
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ($1, $2, '统筹', $3, 'coordinator'), ($4, $2, '登录开发', $3, 'thread')`,
			[]any{coordConv, userID, p.ID, threadID}},
		{`INSERT INTO at_threads (id, project_id, user_id, no, title, status) VALUES ($1, $2, $3, 1, '登录开发', 'running')`,
			[]any{threadID, p.ID, userID}},
	} {
		if _, err := store.Exec(f.ctx, f.db.Pool, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	return p.ID, coordConv, threadID
}

// TestComposeWaitingNewKinds: B1's new waiting kinds (milestones, reminder, stalled, failed,
// lead_down, ai_request) produce appropriate notification titles, bodies and target URLs.
func TestComposeWaitingNewKinds(t *testing.T) {
	f := newPushFixture(t, "k1")
	pid, coordConv, tid := f.seedProject(t, f.user, "商城")
	no := 1
	qid := "q1"

	for _, c := range []struct {
		name     string
		item     core.WaitingItem
		wantBody string
		wantURL  string
		wantHead string
	}{
		{
			name: "question card",
			item: core.WaitingItem{Kind: core.WaitQuestion, ProjectID: pid, ThreadID: &tid, ThreadNo: &no, ThreadTitle: "登录开发",
				ConversationID: tid, QuestionID: &qid, Title: "用短信还是邮箱？", Detail: "lead-1 提问", URL: "/projects/" + pid + "/threads/1?card=q1"},
			wantHead: "商城 · #1 登录开发",
			wantBody: "lead-1 提问：用短信还是邮箱？",
			wantURL:  "/projects/" + pid + "/threads/1?card=q1",
		},
		{
			name: "ai_request keeps request summary without duplicating asker",
			item: core.WaitingItem{Kind: core.WaitAIRequest, ProjectID: pid, ThreadID: &tid, ThreadNo: &no, ThreadTitle: "登录开发",
				ConversationID: tid, Title: "选部署方案", Detail: "lead-1 请求回复", URL: "/projects/" + pid + "/threads/1?msg=9"},
			wantHead: "商城 · #1 登录开发",
			wantBody: "选部署方案",
			wantURL:  "/projects/" + pid + "/threads/1?msg=9",
		},
		{
			name: "milestones draft defaults URL to project overview",
			item: core.WaitingItem{Kind: core.WaitMilestones, ProjectID: pid, ConversationID: coordConv,
				Title: "3 个里程碑草稿", Detail: "统筹已按目标拆好里程碑，等你确认"},
			wantHead: "商城 · 统筹",
			wantBody: "统筹已按目标拆好里程碑，等你确认：3 个里程碑草稿",
			wantURL:  "/projects/" + pid + "/overview",
		},
		{
			name: "stalled thread with thread title in Title avoids repeating it",
			item: core.WaitingItem{Kind: core.WaitStalled, ProjectID: pid, ThreadID: &tid, ThreadNo: &no, ThreadTitle: "登录开发",
				ConversationID: tid, Title: "登录开发", Detail: "平台已提醒组长和统筹，任务仍停住"},
			wantHead: "商城 · #1 登录开发",
			wantBody: "平台已提醒组长和统筹，任务仍停住",
			wantURL:  "/projects/" + pid + "/threads/1",
		},
		{
			name: "failed thread fallback when detail is empty",
			item: core.WaitingItem{Kind: core.WaitFailed, ProjectID: pid, ThreadID: &tid, ThreadNo: &no, ThreadTitle: "登录开发",
				ConversationID: tid, Title: "登录开发"},
			wantHead: "商城 · #1 登录开发",
			wantBody: "任务执行失败，等你处理",
			wantURL:  "/projects/" + pid + "/threads/1",
		},
		{
			name: "reminder with distinct note",
			item: core.WaitingItem{Kind: core.WaitReminder, ProjectID: pid, ThreadID: &tid, ThreadNo: &no, ThreadTitle: "登录开发",
				ConversationID: tid, Title: "核对微信支付回调", Detail: "定时提醒到点"},
			wantHead: "商城 · #1 登录开发",
			wantBody: "定时提醒到点：核对微信支付回调",
			wantURL:  "/projects/" + pid + "/threads/1",
		},
		{
			name: "lead_down",
			item: core.WaitingItem{Kind: core.WaitLeadDown, ProjectID: pid, ThreadID: &tid, ThreadNo: &no, ThreadTitle: "登录开发",
				ConversationID: tid, Title: "登录开发", Detail: "组长离线超过宽限期"},
			wantHead: "商城 · #1 登录开发",
			wantBody: "组长离线超过宽限期",
			wantURL:  "/projects/" + pid + "/threads/1",
		},
	} {
		summary := summaryOf(c.item)
		if summary != c.wantBody {
			t.Errorf("%s: summaryOf = %q, want %q", c.name, summary, c.wantBody)
		}
		var n Notification
		err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) (err error) {
			row := openRow{ID: "ntf_1", ProjectID: c.item.ProjectID, CollapseKey: collapseKey(c.item.ConversationID),
				Kind: c.item.Kind, SourceID: "src_1", Summary: summary, URL: c.item.URL, Status: "sent",
				ThreadID: c.item.ThreadID, ThreadNo: c.item.ThreadNo}
			n, err = f.e.compose(f.ctx, tx, f.user, row.CollapseKey, []openRow{row})
			return err
		})
		if err != nil {
			t.Fatalf("%s: compose: %v", c.name, err)
		}
		if n.Title != c.wantHead || n.Body != c.wantBody || n.URL != c.wantURL {
			t.Errorf("%s: compose = (%q, %q, %q), want (%q, %q, %q)", c.name, n.Title, n.Body, n.URL, c.wantHead, c.wantBody, c.wantURL)
		}
	}
}

// TestMilestoneAndObserverNotifications: milestone_done auto-pushes to /projects/:pid/overview;
// observer_finding pushes only when serious (to /projects/:pid/overview?finding=<id>), respects
// category switches, muted projects, handled status, and the 3-per-project-per-local-day cap
// (resetting across midnight in the user's timezone even while the UTC date is unchanged).
func TestMilestoneAndObserverNotifications(t *testing.T) {
	f := newPushFixture(t, "k1")
	shanghai := mustLoc(t, "Asia/Shanghai")
	// 2027-03-10 23:10 +08:00 is 2027-03-10 15:10 UTC; 00:05 +08:00 next day is still 2027-03-10 16:05 UTC.
	clock := time.Date(2027, 3, 10, 23, 10, 0, 0, shanghai)
	f.e.Now = func() time.Time { return clock }

	p1, _, t1 := f.seedProject(t, f.user, "计费系统")
	p2, _, _ := f.seedProject(t, f.user, "网关")

	// 1. Milestone done: coordinator sets PushAt (pushed; empty URL defaults to /overview), whereas a
	// user-marked milestone leaves PushAt nil (recorded in feed, not pushed).
	if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error {
		now := clock
		if err := core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &p1, Kind: core.FeedMilestoneDone,
			Title: "用户自标完成", Detail: "不发推送"}); err != nil {
			return err
		}
		return core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &p1, Kind: core.FeedMilestoneDone,
			Title: "能下单、能付款", Detail: "2 个任务已完成", PushAt: &now})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	notes := f.userNotes(t, f.user)
	if len(notes) != 1 || notes[0].Kind != KindMilestoneDone || notes[0].Title != "计费系统 · 里程碑完成" ||
		notes[0].Body != "能下单、能付款：2 个任务已完成" || notes[0].URL != "/projects/"+p1+"/overview" {
		t.Fatalf("milestone note %+v", notes)
	}

	// 2. Normal observer finding (PushAt == nil) does not push; a serious finding already ignored does not push.
	raise := func(pid string, tid *string, key, title, severity string, push bool, url string) string {
		t.Helper()
		var fid string
		now := clock
		var pushAt *time.Time
		if push {
			pushAt = &now
		}
		err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) (err error) {
			fid, _, err = core.RaiseFinding(f.ctx, tx, core.NewFinding{ProjectID: pid, ThreadID: tid,
				Source: core.FindingFromGoal, Severity: severity, DedupeKey: key, Title: title, Detail: "缺少对应步骤"})
			if err != nil {
				return err
			}
			if url == "" {
				url = core.ProjectPath(pid, false, nil) + "/overview?finding=" + fid
			} else if !strings.Contains(url, "finding=") {
				url += "?finding=" + fid
			}
			return core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &pid, ThreadID: tid,
				Kind: core.FeedObserver, Title: title, Detail: "缺少对应步骤", URL: url, PushAt: pushAt})
		})
		if err != nil {
			t.Fatal(err)
		}
		return fid
	}

	raise(p1, nil, "norm-1", "一般提醒", core.FindingNormal, false, "")
	ignoredID := raise(p1, nil, "ign-1", "已忽略的问题", core.FindingSerious, true, "/projects/"+p1+"/observer")
	if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error {
		_, err := core.MoveFinding(f.ctx, tx, p1, ignoredID, []string{core.FindingOpen}, core.FindingIgnored)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.userNotes(t, f.user)) != 1 {
		t.Fatalf("normal or ignored finding pushed: %+v", f.userNotes(t, f.user))
	}

	// 3. Four serious findings in p1 on Day 1 (+08:00), even if caller wrote /observer: capped at 3,
	// URL rewritten to /projects/:pid/overview?finding=<id>, while p2 still gets its own quota.
	f1 := raise(p1, &t1, "s-1", "偏离一", core.FindingSerious, true, "/projects/"+p1+"/observer")
	raise(p1, nil, "s-2", "偏离二", core.FindingSerious, true, "")
	raise(p1, nil, "s-3", "偏离三", core.FindingSerious, true, "")
	raise(p1, nil, "s-4", "偏离四（超当日上限）", core.FindingSerious, true, "")
	fP2 := raise(p2, nil, "p2-1", "网关偏离", core.FindingSerious, true, "/projects/"+p2+"/observer")

	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	notes = f.userNotes(t, f.user)
	if len(notes) != 1+3+1 {
		t.Fatalf("expected 5 notes (1 milestone + 3 p1 observer + 1 p2 observer), got %d: %+v", len(notes), notes)
	}
	if notes[1].Title != "计费系统 · 值得关注 · #1 登录开发" || notes[1].URL != "/projects/"+p1+"/overview?finding="+f1 {
		t.Fatalf("first observer note %+v", notes[1])
	}
	if notes[4].Title != "网关 · 值得关注" || notes[4].URL != "/projects/"+p2+"/overview?finding="+fP2 {
		t.Fatalf("p2 observer note %+v", notes[4])
	}
	for _, n := range notes {
		if strings.Contains(n.Body, "偏离四") {
			t.Fatalf("4th observer finding of p1 on the same local day was pushed: %+v", n)
		}
	}
	// Another milestone_done in p1 on the same day still pushes (only observer_finding counts toward the 3/day cap).
	if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error {
		now := clock
		return core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &p1, Kind: core.FeedMilestoneDone, Title: "第二个里程碑", PushAt: &now})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	notes = f.userNotes(t, f.user)
	if len(notes) != 6 || notes[5].Kind != KindMilestoneDone || !strings.Contains(notes[5].Body, "第二个里程碑") {
		t.Fatalf("milestone after 3 observer findings was blocked: %+v", notes)
	}

	// 4. Advance across Asia/Shanghai midnight to 2027-03-11 00:05 +08:00 (still 2027-03-10 16:05 UTC):
	// the daily cap resets for the new local day, and the capped 4th item from yesterday is not replayed.
	clock = time.Date(2027, 3, 11, 0, 5, 0, 0, shanghai)
	f5 := raise(p1, nil, "s-5", "跨天后新偏离", core.FindingSerious, true, "")
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	notes = f.userNotes(t, f.user)
	if len(notes) != 7 || notes[6].URL != "/projects/"+p1+"/overview?finding="+f5 {
		t.Fatalf("after local midnight reset %+v", notes)
	}

	// 4b. User timezone America/New_York (UTC-4): crossing UTC midnight (19:30 EDT = 23:30 UTC →
	// 20:10 EDT = 00:10 UTC next day) is still the same local day in New York, so the 4th finding stays capped.
	ny := mustLoc(t, "America/New_York")
	nyPrefs := DefaultPrefs()
	nyPrefs.DND.Timezone = "America/New_York"
	if err := f.e.SavePrefs(f.ctx, f.user, nyPrefs); err != nil {
		t.Fatal(err)
	}
	pNY, _, _ := f.seedProject(t, f.user, "美东项目")
	clock = time.Date(2027, 6, 10, 19, 30, 0, 0, ny) // 2027-06-10 23:30 UTC
	raise(pNY, nil, "ny-1", "美东一", core.FindingSerious, true, "")
	raise(pNY, nil, "ny-2", "美东二", core.FindingSerious, true, "")
	raise(pNY, nil, "ny-3", "美东三", core.FindingSerious, true, "")
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	clock = time.Date(2027, 6, 10, 20, 10, 0, 0, ny) // 2027-06-11 00:10 UTC (next UTC day, same NY day!)
	raise(pNY, nil, "ny-4", "美东四（跨 UTC 零点仍同日）", core.FindingSerious, true, "")
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	notes = f.userNotes(t, f.user)
	if len(notes) != 10 {
		t.Fatalf("expected 3 NY observer notes (total 10), got %d: %+v", len(notes), notes)
	}
	for _, n := range notes {
		if strings.Contains(n.Body, "美东四") {
			t.Fatalf("4th NY finding pushed across UTC midnight on same NY day: %+v", n)
		}
	}

	// 5. Category switches and project mute block new milestone and observer pushes.
	off := false
	prefs := DefaultPrefs()
	prefs.Types.MilestoneDone = &off
	prefs.MutedProjects = []string{p2}
	if err := f.e.SavePrefs(f.ctx, f.user, prefs); err != nil {
		t.Fatal(err)
	}
	if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error {
		now := clock
		return core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &p1, Kind: core.FeedMilestoneDone, Title: "静音里程碑", PushAt: &now})
	}); err != nil {
		t.Fatal(err)
	}
	raise(p2, nil, "p2-muted", "静音项目偏离", core.FindingSerious, true, "")
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.userNotes(t, f.user)) != 10 {
		t.Fatalf("switched-off milestone or muted project pushed: %+v", f.userNotes(t, f.user))
	}
}

// TestQuietHoursOvernightCatchUp: notifications arriving during cross-midnight quiet hours
// (23:00–08:00) are held without ringing; items answered or ignored before 08:00 and muted
// projects are omitted; at 08:00 everything still open is bundled into one catch-up notification,
// and repeated or concurrent runs never send it twice.
func TestQuietHoursOvernightCatchUp(t *testing.T) {
	f := newPushFixture(t, "k1")
	shanghai := mustLoc(t, "Asia/Shanghai")
	clock := time.Date(2027, 4, 1, 23, 20, 0, 0, shanghai)
	f.e.Now = func() time.Time { return clock }

	prefs := DefaultPrefs()
	prefs.DND = DND{Enabled: true, Start: "23:00", End: "08:00", Timezone: "Asia/Shanghai"}
	p1, _, t1 := f.seedProject(t, f.user, "主项目")
	pMuted, _, tMuted := f.seedProject(t, f.user, "已静音")
	pMutedLater, _, tMutedLater := f.seedProject(t, f.user, "早起静音")
	prefs.MutedProjects = []string{pMuted}
	if err := f.e.SavePrefs(f.ctx, f.user, prefs); err != nil {
		t.Fatal(err)
	}

	askCard := func(pid, tid, qid, text string) {
		t.Helper()
		if _, err := store.Exec(f.ctx, f.db.Pool, `INSERT INTO at_questions (conversation_id, id, project_id, thread_id, asker, audience, kind, text, status)
			VALUES ($1, $2, $3, $1, 'lead-1', 'user', 'question', $4, 'open')`, tid, qid, pid, text); err != nil {
			t.Fatal(err)
		}
		f.e.Sync(f.ctx, pid)
		if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.e.coalesce(f.ctx, tx, f.user, collapseKey(tid)) }); err != nil {
			t.Fatal(err)
		}
	}

	// 23:20 +08:00 (before midnight): two cards in p1, one in pMuted, one in pMutedLater, plus a serious finding in p1.
	askCard(p1, t1, "q_keep", "保留到早上回答？")
	askCard(p1, t1, "q_ans", "半夜就答掉？")
	askCard(pMuted, tMuted, "q_muted", "静音项目提问？")
	askCard(pMutedLater, tMutedLater, "q_later", "天亮前被静音？")

	var fIgnored string
	if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) (err error) {
		now := clock
		fIgnored, _, err = core.RaiseFinding(f.ctx, tx, core.NewFinding{ProjectID: p1, Source: core.FindingFromRule,
			Severity: core.FindingSerious, DedupeKey: "night-1", Title: "半夜忽略的偏离"})
		if err != nil {
			return err
		}
		return core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &p1, Kind: core.FeedObserver,
			Title: "半夜忽略的偏离", URL: core.ProjectPath(p1, false, nil) + "/overview?finding=" + fIgnored, PushAt: &now})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}

	// 01:30 +08:00 (after midnight, still inside 23:00–08:00 quiet hours!): milestone finishes in p1 and pMuted.
	clock = time.Date(2027, 4, 2, 1, 30, 0, 0, shanghai)
	if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error {
		now := clock
		if err := core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &p1, Kind: core.FeedMilestoneDone, Title: "支付闭环", PushAt: &now}); err != nil {
			return err
		}
		return core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &pMuted, Kind: core.FeedMilestoneDone, Title: "静音里程碑", PushAt: &now})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(f.userNotes(t, f.user)); got != 0 {
		t.Fatalf("pushed during overnight DND: %d (%+v)", got, f.userNotes(t, f.user))
	}

	// 02:30 +08:00: user answers q_ans and ignores fIgnored during DND; 07:50: user mutes pMutedLater.
	clock = time.Date(2027, 4, 2, 2, 30, 0, 0, shanghai)
	if _, err := store.Exec(f.ctx, f.db.Pool, `UPDATE at_questions SET status = 'answered' WHERE conversation_id = $1 AND id = 'q_ans'`, t1); err != nil {
		t.Fatal(err)
	}
	f.e.Sync(f.ctx, p1)
	if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error {
		_, err := core.MoveFinding(f.ctx, tx, p1, fIgnored, []string{core.FindingOpen}, core.FindingIgnored)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	clock = time.Date(2027, 4, 2, 7, 50, 0, 0, shanghai)
	prefs.MutedProjects = []string{pMuted, pMutedLater}
	if err := f.e.SavePrefs(f.ctx, f.user, prefs); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(f.userSends(t, f.user)); got != 0 {
		t.Fatalf("pushed at 07:50 before DND end: %d (%+v)", got, f.userSends(t, f.user))
	}

	// 08:00 +08:00: quiet hours end! Two replicas sweep concurrently — exactly ONE combined catch-up is emitted.
	clock = time.Date(2027, 4, 2, 8, 0, 0, 0, shanghai)
	replica2 := engineOn(t, f.db, "k1")
	replica2.Now = f.e.Now
	var wg sync.WaitGroup
	for _, eng := range []*Engine{f.e, replica2} {
		wg.Add(1)
		go func(e *Engine) {
			defer wg.Done()
			if _, err := e.Sweep(f.ctx); err != nil {
				t.Errorf("concurrent sweep: %v", err)
			}
		}(eng)
	}
	wg.Wait()
	// Repeated sweep 5 minutes later sends nothing more.
	clock = time.Date(2027, 4, 2, 8, 5, 0, 0, shanghai)
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}

	sends := []Notification{}
	for _, n := range f.userNotes(t, f.user) {
		if n.Op == OpSend {
			sends = append(sends, n)
		}
	}
	if len(sends) != 1 {
		t.Fatalf("expected 1 bundled DND catch-up notification, got %d: %+v", len(sends), sends)
	}
	catchUp := sends[0]
	if catchUp.Tag != "dnd" || catchUp.Title != "主项目 · 免打扰期间的通知" || catchUp.URL != "/projects/"+p1+"/overview" ||
		!strings.Contains(catchUp.Body, "1 项等你处理") || !strings.Contains(catchUp.Body, "1 个里程碑完成") ||
		strings.Contains(catchUp.Body, "值得关注") || strings.Contains(catchUp.Body, "半夜就答掉") {
		t.Fatalf("unexpected catch-up content: %+v", catchUp)
	}

	// Next night (April 2 23:30 → April 3 08:00): when only one conversation's card was held, catch-up
	// keeps its direct ?card= URL and conv: tag so answering it afterwards withdraws the push.
	if _, err := store.Exec(f.ctx, f.db.Pool, `UPDATE at_questions SET status = 'answered' WHERE conversation_id = $1`, t1); err != nil {
		t.Fatal(err)
	}
	f.e.Sync(f.ctx, p1)
	clock = time.Date(2027, 4, 2, 23, 30, 0, 0, shanghai)
	askCard(p1, t1, "q_direct", "单条跨夜卡片？")
	before := len(f.userSends(t, f.user))
	clock = time.Date(2027, 4, 3, 8, 0, 0, 0, shanghai)
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	sends = f.userSends(t, f.user)
	if len(sends) != before+1 || sends[before].Tag != collapseKey(t1) || !strings.HasSuffix(sends[before].URL, "?card=q_direct") {
		t.Fatalf("single-conversation catch-up: %+v", sends[before:])
	}
	allBefore := len(f.userNotes(t, f.user))
	if _, err := store.Exec(f.ctx, f.db.Pool, `UPDATE at_questions SET status = 'answered' WHERE conversation_id = $1 AND id = 'q_direct'`, t1); err != nil {
		t.Fatal(err)
	}
	f.e.Sync(f.ctx, p1)
	notesAfter := f.userNotes(t, f.user)[allBefore:]
	if len(notesAfter) == 0 || notesAfter[len(notesAfter)-1].Op != OpDismiss {
		t.Fatalf("answering single-conversation catch-up did not dismiss: %+v", notesAfter)
	}

	// Third night (April 3 23:30 → April 4 08:00): 4 serious observer findings held during DND in p1
	// are also capped at 3 ("3 项值得关注") when released at 08:00, and a 5th later that afternoon does not push.
	clock = time.Date(2027, 4, 3, 23, 30, 0, 0, shanghai)
	for _, k := range []string{"dnd-obs-1", "dnd-obs-2", "dnd-obs-3", "dnd-obs-4"} {
		if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error {
			now := clock
			fid, _, err := core.RaiseFinding(f.ctx, tx, core.NewFinding{ProjectID: p1, Source: core.FindingFromGoal,
				Severity: core.FindingSerious, DedupeKey: k, Title: "跨夜偏离 " + k})
			if err != nil {
				return err
			}
			return core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &p1, Kind: core.FeedObserver,
				Title: "跨夜偏离 " + k, URL: core.ProjectPath(p1, false, nil) + "/overview?finding=" + fid, PushAt: &now})
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	before = len(f.userSends(t, f.user))
	clock = time.Date(2027, 4, 4, 8, 0, 0, 0, shanghai)
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	sends = f.userSends(t, f.user)
	if len(sends) != before+1 || !strings.Contains(sends[before].Body, "3 项值得关注") {
		t.Fatalf("DND observer cap catch-up: %+v", sends[before:])
	}
	clock = time.Date(2027, 4, 4, 14, 0, 0, 0, shanghai)
	if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error {
		now := clock
		return core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &p1, Kind: core.FeedObserver,
			Title: "当天下午第 5 条偏离", PushAt: &now})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.userSends(t, f.user)) != before+1 {
		t.Fatalf("afternoon observer finding pushed after DND release already used 3/day cap: %+v", f.userSends(t, f.user)[before:])
	}
}

// TestDailyDigestTimezonesAndIdempotency: builds one digest per user at their local scheduled time
// across unarchived, unmuted digest=true projects (even for users who never saved prefs), skips
// unchanged days, does not backfill yesterday's missed window, and never duplicates across
// restarts or concurrent replicas.
func TestDailyDigestTimezonesAndIdempotency(t *testing.T) {
	f := newPushFixture(t, "k1")
	shanghai := mustLoc(t, "Asia/Shanghai")
	ny := mustLoc(t, "America/New_York")

	// f.user keeps default unsaved prefs (09:00 Asia/Shanghai); nyUser uses 09:00 America/New_York.
	nyUserRec, err := f.db.CreateUser(f.ctx, "ny@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	nyUser := nyUserRec.ID
	nyPrefs := DefaultPrefs()
	nyPrefs.DND.Timezone = "America/New_York"
	nyPrefs.Digest = &Digest{Enabled: true, Time: "09:00"}
	if err := f.e.SavePrefs(f.ctx, nyUser, nyPrefs); err != nil {
		t.Fatal(err)
	}

	var clockMu sync.RWMutex
	// 2027-05-01 22:00 +08:00 = 2027-05-01 10:00 EDT: after May 1 09:00 in both zones.
	clock := time.Date(2027, 5, 1, 22, 0, 0, 0, shanghai)
	nowFn := func() time.Time {
		clockMu.RLock()
		defer clockMu.RUnlock()
		return clock
	}
	setClock := func(ts time.Time) {
		clockMu.Lock()
		clock = ts
		clockMu.Unlock()
	}
	f.e.Now = nowFn

	pA, _, tA := f.seedProject(t, f.user, "订单中心")
	pB, _, _ := f.seedProject(t, f.user, "会员中心")
	pOff, _, _ := f.seedProject(t, f.user, "不进摘要")
	if _, err := store.Exec(f.ctx, f.db.Pool, `UPDATE at_projects SET digest = false WHERE id = $1`, pOff); err != nil {
		t.Fatal(err)
	}
	pNY, _, tNY := f.seedProject(t, nyUser, "US Portal")

	// Seed activity on May 1 evening (+08:00): thread done in pA + open card in pA, open finding in pB, thread done in pOff & pNY.
	if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error {
		if err := core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &pA, ThreadID: &tA, Kind: core.FeedThreadDone, Title: "退款流程"}); err != nil {
			return err
		}
		if err := core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &pOff, Kind: core.FeedThreadDone, Title: "忽略的任务"}); err != nil {
			return err
		}
		if _, _, err := core.RaiseFinding(f.ctx, tx, core.NewFinding{ProjectID: pB, Source: core.FindingFromGoal,
			DedupeKey: "goal-1", Title: "积分过期提醒没人负责"}); err != nil {
			return err
		}
		return core.AddFeed(f.ctx, tx, core.NewFeed{UserID: nyUser, ProjectID: &pNY, ThreadID: &tNY, Kind: core.FeedThreadDone, Title: "Stripe webhook"})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(f.ctx, f.db.Pool, `INSERT INTO at_questions (conversation_id, id, project_id, thread_id, asker, audience, kind, text, status)
		VALUES ($1, 'q1', $2, $1, 'lead-1', 'user', 'question', '退款上限？', 'open')`, tA, pA); err != nil {
		t.Fatal(err)
	}

	// May 2 08:59 Asia/Shanghai: neither user is due yet.
	setClock(time.Date(2027, 5, 2, 8, 59, 0, 0, shanghai))
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.userNotes(t, f.user)) != 0 || len(f.userNotes(t, nyUser)) != 0 {
		t.Fatal("digest sent before 09:00")
	}

	// May 2 09:00 Asia/Shanghai (May 1 21:00 New York): run two replicas concurrently, then a
	// fresh restarted Engine at 09:15 — f.user gets ONE combined digest, nyUser still gets 0.
	setClock(time.Date(2027, 5, 2, 9, 0, 0, 0, shanghai))
	replica2 := engineOn(t, f.db, "k1")
	replica2.Now = nowFn
	var wg sync.WaitGroup
	for _, eng := range []*Engine{f.e, replica2} {
		wg.Add(1)
		go func(e *Engine) {
			defer wg.Done()
			if _, err := e.Sweep(f.ctx); err != nil {
				t.Errorf("digest sweep: %v", err)
			}
		}(eng)
	}
	wg.Wait()

	setClock(time.Date(2027, 5, 2, 9, 15, 0, 0, shanghai))
	restarted := engineOn(t, f.db, "k1")
	restarted.Now = nowFn
	if _, err := restarted.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}

	shNotes := f.userNotes(t, f.user)
	if len(shNotes) != 1 || shNotes[0].Kind != KindDigest || shNotes[0].URL != "/inbox?tab=activity" ||
		shNotes[0].Title != "每日摘要 · 2 个项目" || !strings.Contains(shNotes[0].Body, "完成 1 个任务") ||
		!strings.Contains(shNotes[0].Body, "1 项等你处理") || !strings.Contains(shNotes[0].Body, "有 1 处偏离") {
		t.Fatalf("Shanghai digest %+v", shNotes)
	}
	if len(f.userNotes(t, nyUser)) != 0 {
		t.Fatalf("NY user got digest at 21:00 NY time: %+v", f.userNotes(t, nyUser))
	}
	// ProjectDigests exposes each project's own part for /projects/:pid/observer.
	dA, err := core.ProjectDigests(f.ctx, f.e.cs.Pool, f.user, pA, 5)
	if err != nil || len(dA) != 1 || !strings.Contains(dA[0].Text, "退款流程") || !strings.Contains(dA[0].Text, "1 项等你处理") {
		t.Fatalf("pA digest part %+v %v", dA, err)
	}
	dB, err := core.ProjectDigests(f.ctx, f.e.cs.Pool, f.user, pB, 5)
	if err != nil || len(dB) != 1 || !strings.Contains(dB[0].Text, "有 1 处偏离") {
		t.Fatalf("pB digest part %+v %v", dB, err)
	}

	// May 2 09:05 America/New_York (21:05 Asia/Shanghai): NY user gets their digest now.
	setClock(time.Date(2027, 5, 2, 9, 5, 0, 0, ny))
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	nyNotes := f.userNotes(t, nyUser)
	if len(nyNotes) != 1 || nyNotes[0].Kind != KindDigest || nyNotes[0].Title != "US Portal · 每日摘要" ||
		!strings.Contains(nyNotes[0].Body, "Stripe webhook") {
		t.Fatalf("NY digest %+v", nyNotes)
	}

	// May 3 09:00 Asia/Shanghai: nothing changed since May 2 09:00 (same open card & finding, 0 new events) -> nothing sent!
	setClock(time.Date(2027, 5, 3, 9, 0, 0, 0, shanghai))
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.userNotes(t, f.user)) != 1 {
		t.Fatalf("unchanged day sent a digest: %+v", f.userNotes(t, f.user))
	}

	// Missed window test ("错过时间窗不补昨天的"):
	// May 3 15:00 +08:00: a task finishes. May 4 09:00–10:00 server is offline; comes back at May 4 11:30 +08:00.
	setClock(time.Date(2027, 5, 3, 15, 0, 0, 0, shanghai))
	if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error {
		return core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &pA, ThreadID: &tA, Kind: core.FeedThreadDone, Title: "错过的周二任务"})
	}); err != nil {
		t.Fatal(err)
	}
	setClock(time.Date(2027, 5, 4, 11, 30, 0, 0, shanghai))
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	// May 5 08:30 +08:00 (next morning before 09:00): still must not backfill May 4's missed digest!
	setClock(time.Date(2027, 5, 5, 8, 30, 0, 0, shanghai))
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.userNotes(t, f.user)) != 1 {
		t.Fatalf("missed digest window backfilled late: %+v", f.userNotes(t, f.user))
	}
	// May 5 09:00 +08:00: May 3's >24h-old task is outside [May 4 09:00, May 5 09:00], so with no new changes on May 4 it stays silent.
	setClock(time.Date(2027, 5, 5, 9, 0, 0, 0, shanghai))
	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.userNotes(t, f.user)) != 1 {
		t.Fatalf("yesterday's missed window replayed 2 days later: %+v", f.userNotes(t, f.user))
	}
}

// TestAPNsDualBundleIDAndLegacyDevice: pushes pick apns-topic per device (Global vs China), fall
// back to the admin's BundleID for older apps without bundle_id, and keep legacy devices active on
// DeviceTokenNotForTopic while still disabling explicitly mismatched or unregistered tokens.
func TestAPNsDualBundleIDAndLegacyDevice(t *testing.T) {
	f := newPushFixture(t, "k1")
	key, _ := p8(t)
	if _, err := f.e.SavePushSettings(f.ctx, PushAdminInput{
		APNsEnabled: true, TeamID: "TEAM123456", KeyID: "KEY1234567",
		BundleID: "ai.prophey.agentteams", DefaultEnv: EnvProduction, PrivateKeyP8: key,
	}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	topics := map[string]string{}
	replyByToken := map[string]struct {
		code   int
		reason string
	}{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		tok := strings.TrimPrefix(r.URL.Path, "/3/device/")
		mu.Lock()
		topics[tok] = r.Header.Get("apns-topic")
		ans, custom := replyByToken[tok]
		mu.Unlock()
		if !custom {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(ans.code)
		if ans.reason != "" {
			_, _ = w.Write([]byte(`{"reason":"` + ans.reason + `"}`))
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	f.e.HTTP = srv.Client()
	f.e.APNsHosts = map[string]string{EnvProduction: srv.URL}

	tokGlobal := strings.Repeat("11", 32)
	tokCN := strings.Repeat("22", 32)
	tokLegacy := strings.Repeat("33", 32)

	if _, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{
		Platform: PlatformIOS, APNsToken: tokGlobal, BundleID: "bad/bundle id",
	}); err == nil {
		t.Fatal("invalid bundle_id accepted")
	}
	devGlobal, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{
		Platform: PlatformIOS, DeviceName: "Global iPhone", APNsToken: tokGlobal, BundleID: "ai.prophey.agentteams",
	})
	if err != nil {
		t.Fatal(err)
	}
	devCN, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{
		Platform: PlatformIOS, DeviceName: "CN iPhone", APNsToken: tokCN, BundleID: "ai.prophey.agentteams.cn",
	})
	if err != nil {
		t.Fatal(err)
	}
	devLegacy, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{
		Platform: PlatformIOS, DeviceName: "Old CN iPhone", APNsToken: tokLegacy,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Non-conv tag (feed:1 / digest) delivers to every device without needing an at_notification_items row.
	note := Notification{Op: OpSend, ID: "feed:1", Tag: "feed:1", Kind: KindMilestoneDone,
		Title: "商城 · 里程碑完成", Body: "登录闭环", URL: "/projects/p1/overview"}
	for _, id := range []string{devGlobal.ID, devCN.ID, devLegacy.ID} {
		if err := f.e.deliver(f.ctx, deliverArgs{DeviceID: id, Action: OpSend, Note: note}, false); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	gotGlobal, gotCN, gotLegacy := topics[tokGlobal], topics[tokCN], topics[tokLegacy]
	mu.Unlock()
	if gotGlobal != "ai.prophey.agentteams" || gotCN != "ai.prophey.agentteams.cn" || gotLegacy != "ai.prophey.agentteams" {
		t.Fatalf("topics global=%q cn=%q legacy=%q", gotGlobal, gotCN, gotLegacy)
	}

	// DeviceTokenNotForTopic: legacy device (no bundle_id) stays active; explicit bundle_id device is disabled.
	mu.Lock()
	replyByToken[tokLegacy] = struct {
		code   int
		reason string
	}{http.StatusBadRequest, "DeviceTokenNotForTopic"}
	replyByToken[tokCN] = struct {
		code   int
		reason string
	}{http.StatusBadRequest, "DeviceTokenNotForTopic"}
	mu.Unlock()

	if err := f.e.deliver(f.ctx, deliverArgs{DeviceID: devLegacy.ID, Action: OpSend, Note: note}, false); err != nil {
		t.Fatal(err)
	}
	if f.disabled(t, devLegacy.ID) {
		t.Fatal("legacy device without bundle_id was disabled on DeviceTokenNotForTopic")
	}
	if err := f.e.deliver(f.ctx, deliverArgs{DeviceID: devCN.ID, Action: OpSend, Note: note}, false); err != nil {
		t.Fatal(err)
	}
	if !f.disabled(t, devCN.ID) {
		t.Fatal("device with explicit bundle_id should be disabled on DeviceTokenNotForTopic")
	}

	// Upgrading the legacy app re-registers it WITH bundle_id, switching its topic to .cn without manual re-enable.
	mu.Lock()
	delete(replyByToken, tokLegacy)
	mu.Unlock()
	if _, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{
		Platform: PlatformIOS, DeviceName: "Upgraded CN iPhone", APNsToken: tokLegacy, BundleID: "ai.prophey.agentteams.cn",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.e.deliver(f.ctx, deliverArgs{DeviceID: devLegacy.ID, Action: OpSend, Note: note}, false); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	upgradedTopic := topics[tokLegacy]
	mu.Unlock()
	if upgradedTopic != "ai.prophey.agentteams.cn" || f.disabled(t, devLegacy.ID) {
		t.Fatalf("after upgrade topic=%q disabled=%v", upgradedTopic, f.disabled(t, devLegacy.ID))
	}

	// BadDeviceToken still disables a legacy device without bundle_id.
	tokBadOld := strings.Repeat("44", 32)
	devBadOld, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{Platform: PlatformIOS, APNsToken: tokBadOld})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	replyByToken[tokBadOld] = struct {
		code   int
		reason string
	}{http.StatusBadRequest, "BadDeviceToken"}
	mu.Unlock()
	if err := f.e.deliver(f.ctx, deliverArgs{DeviceID: devBadOld.ID, Action: OpSend, Note: note}, false); err != nil || !f.disabled(t, devBadOld.ID) {
		t.Fatalf("BadDeviceToken on legacy device: err=%v disabled=%v", err, f.disabled(t, devBadOld.ID))
	}
	_ = jobs.New(f.db.Pool, slog.Default())
	_ = credvault.PushDeviceAAD
}

// TestUpgradeDayDigestWindowAndDormantAccount:daily digest never fires on upgrade day (even when
// deployed at 09:15 inside the user's 09:00–10:00 window, sharing BaselineKey's cutoff), starts on
// the next local day, and still skips dormant accounts that only have 60-day-old failed threads.
func TestUpgradeDayDigestWindowAndDormantAccount(t *testing.T) {
	f := newPushFixture(t, "k1")
	shanghai := mustLoc(t, "Asia/Shanghai")

	// Dormant user: failed thread from 60 days ago (status_since NULL), zero recent activity.
	dormant, err := f.db.CreateUser(f.ctx, "dormant@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	_, _, tDormant := f.seedProject(t, dormant.ID, "老项目")
	if _, err := store.Exec(f.ctx, f.db.Pool, `UPDATE at_threads SET status = 'failed', status_since = NULL,
		finished_at = now() - interval '60 days', updated_at = now() - interval '60 days' WHERE id = $1`, tDormant); err != nil {
		t.Fatal(err)
	}

	// Active user: has a project and finishes a task on upgrade day right inside 09:00–10:00.
	pActive, _, tActive := f.seedProject(t, f.user, "活跃项目")

	// Simulate the upgraded binary booting at 2027-07-01 09:15 +08:00 (right inside 09:00–10:00!).
	bootAt := time.Date(2027, 7, 1, 9, 15, 0, 0, shanghai)
	bootJSON, _ := json.Marshal(baselineState{Cutoff: bootAt.UTC(), Done: false})
	if _, err := store.Exec(f.ctx, f.db.Pool, `INSERT INTO at_settings (key, value) VALUES ($1, $2::jsonb)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, BaselineKey, string(bootJSON)); err != nil {
		t.Fatal(err)
	}
	clock := bootAt
	upgraded := engineOn(t, f.db, "k1")
	upgraded.Now = func() time.Time { return clock }

	// 1. Deploy at 09:15 +08:00, task finishes at 09:16 +08:00, Sweep runs at 09:20 +08:00 (inside 09:00–10:00)
	// and again at 14:30 +08:00: ZERO digests on upgrade day!
	clock = time.Date(2027, 7, 1, 9, 16, 0, 0, shanghai)
	if err := upgraded.cs.InTx(f.ctx, func(tx *core.Tx) error {
		return core.AddFeed(f.ctx, tx, core.NewFeed{UserID: f.user, ProjectID: &pActive, ThreadID: &tActive,
			Kind: core.FeedThreadDone, Title: "#1 登录开发 已完成"})
	}); err != nil {
		t.Fatal(err)
	}
	for _, ts := range []time.Time{
		time.Date(2027, 7, 1, 9, 20, 0, 0, shanghai),
		time.Date(2027, 7, 1, 14, 30, 0, 0, shanghai),
	} {
		clock = ts
		if _, err := upgraded.Sweep(f.ctx); err != nil {
			t.Fatal(err)
		}
		if got := len(f.userSends(t, f.user)) + len(f.userSends(t, dormant.ID)); got != 0 {
			t.Fatalf("upgrade-day sweep at %s sent %d digests, want 0", ts.Format(time.RFC3339), got)
		}
	}

	// 2. Next day (2027-07-02 09:15 +08:00):
	// - Dormant user with ONLY 60-day-old failed threads gets 0 digests!
	// - Active user gets their first digest (covering yesterday's post-upgrade completion, without doubled "#1 #1")!
	clock = time.Date(2027, 7, 2, 9, 15, 0, 0, shanghai)
	if _, err := upgraded.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.userSends(t, dormant.ID); len(got) != 0 {
		t.Fatalf("dormant account with only 60-day-old failed thread got a digest: %+v", got)
	}
	activeSends := f.userSends(t, f.user)
	if len(activeSends) != 1 || activeSends[0].Kind != KindDigest || strings.Contains(activeSends[0].Body, "#1 #1") {
		t.Fatalf("next-day active account digest = %+v", activeSends)
	}
}

// TestStalledDoesNotReNotifyAfterLeadDownFlap: when a stalled thread temporarily yields to
// lead_down (node offline > 10m) and the node reconnects without any progress on the thread
// (stalled_at unchanged), stalled returns to at_notification_items without re-pushing the same
// stall; a genuine new stall later (new stalled_at) pushes again.
func TestStalledDoesNotReNotifyAfterLeadDownFlap(t *testing.T) {
	f := newPushFixture(t, "k1")
	pid, _, tid := f.seedProject(t, f.user, "商城")
	empID := "emp_lead_" + tid
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO at_employees (id, project_id, thread_id, name, role, tier, runtime, model, active) VALUES ($1, $2, $3, 'lead-1', 'lead', 'lead', 'claude', 'claude-opus-5-6', true)`,
			[]any{empID, pid, tid}},
		{`INSERT INTO at_main_tasks (id, thread_id, pos, title, status) VALUES ('mt_1', $1, 0, '做', 'doing')`, []any{tid}},
		{`INSERT INTO at_messages (conversation_id, role, author, kind, content) VALUES ($1, 'leader', 'lead', 'chat', '汇报')`, []any{tid}},
		{`UPDATE at_threads SET stall_nudged_at = now() - interval '30 minutes', stalled_at = now() - interval '15 minutes' WHERE id = $1`, []any{tid}},
	} {
		if _, err := store.Exec(f.ctx, f.db.Pool, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}

	syncAndCoalesce := func() {
		t.Helper()
		f.e.Sync(f.ctx, pid)
		if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error { return f.e.coalesce(f.ctx, tx, f.user, collapseKey(tid)) }); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Initial stall notifies once.
	syncAndCoalesce()
	sends := f.userSends(t, f.user)
	if len(sends) != 1 || sends[0].Kind != core.WaitStalled {
		t.Fatalf("initial stall sends = %+v", sends)
	}

	// 2. Lead goes offline > 10m: stalled yields to lead_down (1 lead_down push).
	if _, err := store.Exec(f.ctx, f.db.Pool, `INSERT INTO at_employee_status (employee_id, project_id, thread_id, state, substate, bubble, bubble_kind, since, seq)
		VALUES ($1, $2, $3, 'offline', '', '离线', 'plain', now() - interval '20 minutes', 1)`, empID, pid, tid); err != nil {
		t.Fatal(err)
	}
	syncAndCoalesce()
	sends = f.userSends(t, f.user)
	if len(sends) != 2 || sends[1].Kind != core.WaitLeadDown {
		t.Fatalf("after lead_down sends = %+v", sends)
	}

	// 3. Node reconnects (lead idle), stalled_at unchanged: item count stays 1, NO duplicate stalled push!
	if _, err := store.Exec(f.ctx, f.db.Pool, `UPDATE at_employee_status SET state = 'idle', since = now() WHERE employee_id = $1`, empID); err != nil {
		t.Fatal(err)
	}
	syncAndCoalesce()
	if got := f.userSends(t, f.user); len(got) != 2 {
		t.Fatalf("reconnecting node re-pushed the same stall: %+v", got)
	}
	if total, err := f.e.UnreadTotal(f.ctx, f.user); err != nil || total != 1 {
		t.Fatalf("UnreadTotal after flap = %d (err=%v), want 1", total, err)
	}

	// 4. Thread genuinely stalls a second time later (new stalled_at > notified_at): notifies again.
	if _, err := store.Exec(f.ctx, f.db.Pool, `UPDATE at_threads SET stalled_at = now() + interval '1 minute' WHERE id = $1`, tid); err != nil {
		t.Fatal(err)
	}
	syncAndCoalesce()
	if got := f.userSends(t, f.user); len(got) != 3 || got[2].Kind != core.WaitStalled {
		t.Fatalf("new stall should notify again: %+v", got)
	}
}

// TestFindingOpenOnlyChecksURLQuery: findingOpen and findingIDOf only recognize ?finding=<id> in
// URL; they do not reverse-match by title or data.finding_id (which could confuse same-titled rows).
func TestFindingOpenOnlyChecksURLQuery(t *testing.T) {
	f := newPushFixture(t, "k1")
	pid, _, _ := f.seedProject(t, f.user, "网关")

	var ignoredID string
	if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) (err error) {
		ignoredID, _, err = core.RaiseFinding(f.ctx, tx, core.NewFinding{
			ProjectID: pid, Source: core.FindingFromGoal, Severity: core.FindingSerious,
			DedupeKey: "dup-title", Title: "同名偏离", Detail: "旧的已忽略记录",
		})
		if err != nil {
			return err
		}
		_, err = core.MoveFinding(f.ctx, tx, pid, ignoredID, []string{core.FindingOpen}, core.FindingIgnored)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Row 1 has the same title and data.finding_id pointing at ignoredID, but NO ?finding= in URL -> not matched to ignoredID, so it pushes.
	// Row 2 explicitly carries ?finding=<ignoredID> in URL -> matched to ignoredID (ignored), so it does not push.
	if err := f.e.cs.InTx(f.ctx, func(tx *core.Tx) error {
		now := f.e.Now()
		if err := core.AddFeed(f.ctx, tx, core.NewFeed{
			UserID: f.user, ProjectID: &pid, Kind: core.FeedObserver,
			Title: "同名偏离", URL: "/projects/" + pid + "/overview",
			Data: map[string]any{"finding_id": ignoredID}, PushAt: &now,
		}); err != nil {
			return err
		}
		return core.AddFeed(f.ctx, tx, core.NewFeed{
			UserID: f.user, ProjectID: &pid, Kind: core.FeedObserver,
			Title: "显式关联已忽略项", URL: "/projects/" + pid + "/overview?finding=" + ignoredID, PushAt: &now,
		})
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := f.e.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	sends := f.userSends(t, f.user)
	if len(sends) != 1 || !strings.Contains(sends[0].Body, "同名偏离") {
		t.Fatalf("expected only URL without ?finding= to push (no title/data fallback), got %+v", sends)
	}
}

// TestSweepContinuesPastPerUserErrorsAndCountsFailures: a per-user/per-item failure in digest, feed
// push, or quiet-hours release is logged and counted in Sweep's summary without aborting later
// users or later sweep stages.
func TestSweepContinuesPastPerUserErrorsAndCountsFailures(t *testing.T) {
	f := newPushFixture(t, "k1")
	shanghai := mustLoc(t, "Asia/Shanghai")

	badRec, err := f.db.CreateUser(f.ctx, "bad@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	goodRec, err := f.db.CreateUser(f.ctx, "good@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	badUser := badRec.ID
	// Seed projects for all three users (f.user, badUser, goodRec.ID) so regardless of DISTINCT user_id order,
	// at least one healthy user runs AFTER badUser in sweepDigests and sweepHeld, and badUser's feed row has lower id.
	p1, _, t1 := f.seedProject(t, f.user, "项目甲")
	pBad, _, tBad := f.seedProject(t, badUser, "坏配置项目")
	p2, _, t2 := f.seedProject(t, goodRec.ID, "项目乙")

	// Set upgrade baseline in the past so daily digest is active on 2027-08-02 09:10 +08:00.
	baseJSON, _ := json.Marshal(baselineState{Cutoff: time.Date(2027, 8, 1, 0, 0, 0, 0, time.UTC), Done: true})
	if _, err := store.Exec(f.ctx, f.db.Pool, `INSERT INTO at_settings (key, value) VALUES ($1, $2::jsonb)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, BaselineKey, string(baseJSON)); err != nil {
		t.Fatal(err)
	}
	eng := engineOn(t, f.db, "k1")
	clock := time.Date(2027, 8, 2, 7, 30, 0, 0, shanghai)
	eng.Now = func() time.Time { return clock }

	// Seed digest activity + due feed push (badUser first so its feed id is smallest) + due DND held row for all 3 users.
	if err := eng.cs.InTx(f.ctx, func(tx *core.Tx) error {
		now := clock
		// Bad user's feed row first (lowest id in ORDER BY id).
		if err := core.AddFeed(f.ctx, tx, core.NewFeed{UserID: badUser, ProjectID: &pBad, Kind: core.FeedMilestoneDone, Title: "坏用户里程碑", PushAt: &now}); err != nil {
			return err
		}
		for _, u := range []struct{ uid, pid, tid string }{
			{f.user, p1, t1},
			{goodRec.ID, p2, t2},
		} {
			if err := core.AddFeed(f.ctx, tx, core.NewFeed{UserID: u.uid, ProjectID: &u.pid, ThreadID: &u.tid, Kind: core.FeedThreadDone, Title: "完成任务"}); err != nil {
				return err
			}
			if err := core.AddFeed(f.ctx, tx, core.NewFeed{UserID: u.uid, ProjectID: &u.pid, Kind: core.FeedMilestoneDone, Title: "好用户里程碑", PushAt: &now}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []struct{ uid, pid string }{
		{badUser, pBad},
		{f.user, p1},
		{goodRec.ID, p2},
	} {
		if _, err := store.Exec(f.ctx, f.db.Pool, `INSERT INTO at_feed (user_id, project_id, kind, title, detail, url, data, push_at, created_at)
			VALUES ($1, $2, 'milestone_done', '跨夜补发里程碑', '', $3, '{"held":true}'::jsonb, $4, $4)`,
			u.uid, u.pid, "/projects/"+u.pid+"/overview", clock); err != nil {
			t.Fatal(err)
		}
	}
	_ = tBad

	// Corrupt badUser's types column in at_user_notification_prefs so e.Prefs fails in digest, feed, and held sweeps.
	if _, err := store.Exec(f.ctx, f.db.Pool, `INSERT INTO at_user_notification_prefs (user_id, enabled, types, dnd, muted_projects)
		VALUES ($1, true, '"corrupt-json-shape"'::jsonb, '{}'::jsonb, '[]'::jsonb)`, badUser); err != nil {
		t.Fatal(err)
	}

	clock = time.Date(2027, 8, 2, 9, 10, 0, 0, shanghai)
	summary, err := eng.Sweep(f.ctx)
	if err != nil {
		t.Fatalf("Sweep aborted on per-user error: err=%v summary=%q", err, summary)
	}
	if !strings.Contains(summary, "failed=3") {
		t.Fatalf("Sweep summary = %q, want failed=3", summary)
	}
	for _, uid := range []string{f.user, goodRec.ID} {
		// Each healthy user gets 3 sends: 1 daily digest + 1 fresh milestone_done + 1 DND catch-up milestone_done.
		if got := f.userSends(t, uid); len(got) != 3 {
			t.Fatalf("healthy user %s sends = %d (%+v), want 3", uid, len(got), got)
		}
	}
}

// TestRollbackAndReupgradeBaselineSQL verifies that rolling back to the old binary marks new waiting
// kinds (failed, lead_down, milestones, etc.) as resolved, so re-upgrading without deleting
// notify_waiting_baseline would re-push historical 60-day-old items; running the documented SQL
// `DELETE FROM at_settings WHERE key = 'notify_waiting_baseline'` before booting the new binary
// suppresses pre-existing items again while still pushing newly failing threads after re-upgrade.
func TestRollbackAndReupgradeBaselineSQL(t *testing.T) {
	runScenario := func(t *testing.T, deleteBaselineBeforeReupgrade bool) []Notification {
		t.Helper()
		f := newPushFixture(t, "k1")
		pid, _, tOldFail := f.seedProject(t, f.user, "回滚演练")

		// Seed a 60-day-old failed thread (status_since NULL) and a 2-day-old offline lead thread.
		tOldDown := "th_down_" + pid
		empDown := "emp_down_" + pid
		tFreshFail := "th_fresh_" + pid
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`UPDATE at_threads SET status = 'failed', status_since = NULL,
				finished_at = now() - interval '60 days', updated_at = now() - interval '60 days' WHERE id = $1`, []any{tOldFail}},
			{`INSERT INTO at_conversations (id, user_id, title, project_id, kind)
				VALUES ($1, $2, '老离线任务', $3, 'thread'), ($4, $2, '重升后新失败', $3, 'thread')`,
				[]any{tOldDown, f.user, pid, tFreshFail}},
			{`INSERT INTO at_threads (id, project_id, user_id, no, title, status)
				VALUES ($1, $2, $3, 2, '老离线任务', 'running'), ($4, $2, $3, 3, '重升后新失败', 'running')`,
				[]any{tOldDown, pid, f.user, tFreshFail}},
			{`INSERT INTO at_employees (id, project_id, thread_id, name, role, tier, runtime, model, active)
				VALUES ($1, $2, $3, 'lead-2', 'lead', 'lead', 'claude', 'claude-opus-5-6', true)`,
				[]any{empDown, pid, tOldDown}},
			{`INSERT INTO at_employee_status (employee_id, project_id, thread_id, state, substate, bubble, bubble_kind, since, seq)
				VALUES ($1, $2, $3, 'offline', '', '离线', 'plain', now() - interval '2 days', 1)`,
				[]any{empDown, pid, tOldDown}},
		} {
			if _, err := store.Exec(f.ctx, f.db.Pool, q.sql, q.args...); err != nil {
				t.Fatal(err)
			}
		}

		// 1. First upgrade boot: delete fixture's fresh-DB baseline row and let stampBaselineCutoff + Sweep run.
		if _, err := store.Exec(f.ctx, f.db.Pool, `DELETE FROM at_settings WHERE key = $1`, BaselineKey); err != nil {
			t.Fatal(err)
		}
		v2First := engineOn(t, f.db, "k1")
		if _, err := v2First.Sweep(f.ctx); err != nil {
			t.Fatal(err)
		}
		if got := f.userSends(t, f.user); len(got) != 0 {
			t.Fatalf("first upgrade pushed historical items: %+v", got)
		}

		// 2. Rollback to old image: old notify.Sync only knows question/approval/acceptance, so it marks
		// failed and lead_down rows in at_notification_items as resolved.
		if _, err := store.Exec(f.ctx, f.db.Pool, `UPDATE at_notification_items
			SET status = 'resolved', resolved_at = now()
			WHERE project_id = $1 AND status <> 'resolved' AND kind NOT IN ('question', 'approval', 'acceptance')`, pid); err != nil {
			t.Fatal(err)
		}

		// 3. Documented step right before re-upgrading to the new image.
		if deleteBaselineBeforeReupgrade {
			if _, err := store.Exec(f.ctx, f.db.Pool, `DELETE FROM at_settings WHERE key = 'notify_waiting_baseline'`); err != nil {
				t.Fatal(err)
			}
		}

		// 4. Boot re-upgraded engine (newEngine stamps cutoff = PG now(); shift cutoff back 20m so we can
		// also test a post-reupgrade failure that already passed PostgreSQL's 10m grace window).
		v2Again := engineOn(t, f.db, "k1")
		if deleteBaselineBeforeReupgrade {
			if _, err := store.Exec(f.ctx, f.db.Pool, `UPDATE at_settings
				SET value = jsonb_set(value, '{cutoff}', to_jsonb(now() - interval '20 minutes'))
				WHERE key = 'notify_waiting_baseline'`); err != nil {
				t.Fatal(err)
			}
		}
		flushSweep := func() {
			t.Helper()
			if _, err := v2Again.Sweep(f.ctx); err != nil {
				t.Fatal(err)
			}
			for _, tid := range []string{tOldFail, tOldDown, tFreshFail} {
				if err := v2Again.cs.InTx(f.ctx, func(tx *core.Tx) error {
					return v2Again.coalesce(f.ctx, tx, f.user, collapseKey(tid))
				}); err != nil {
					t.Fatal(err)
				}
			}
		}
		flushSweep()
		sendsRightAfterReupgrade := f.userSends(t, f.user)

		if deleteBaselineBeforeReupgrade {
			if len(sendsRightAfterReupgrade) != 0 {
				t.Fatalf("with baseline deleted before re-upgrade, old items re-pushed: %+v", sendsRightAfterReupgrade)
			}
			// A genuinely new failure AFTER re-upgrade (failed 15m ago => waitingSince = now()-5m > cutoff now()-20m,
			// and already past PostgreSQL's 10m WaitingGrace) MUST still push!
			if _, err := store.Exec(f.ctx, f.db.Pool, `UPDATE at_threads
				SET status = 'failed', status_since = now() - interval '15 minutes',
				    finished_at = now() - interval '15 minutes', updated_at = now() - interval '15 minutes'
				WHERE id = $1`, tFreshFail); err != nil {
				t.Fatal(err)
			}
			flushSweep()
			postSends := f.userSends(t, f.user)
			if len(postSends) != 1 || postSends[0].Kind != core.WaitFailed || !strings.Contains(postSends[0].Title, "#3 重升后新失败") {
				t.Fatalf("genuinely new failure after re-upgrade did not push: %+v", postSends)
			}
		}
		return sendsRightAfterReupgrade
	}

	// Without deleting notify_waiting_baseline, old items resolved during rollback get re-pushed on re-upgrade.
	withoutSQL := runScenario(t, false)
	if len(withoutSQL) != 2 {
		t.Fatalf("expected 2 re-pushed old items without SQL cleanup (proving the hazard), got %d: %+v", len(withoutSQL), withoutSQL)
	}
	// With `DELETE FROM at_settings WHERE key = 'notify_waiting_baseline'` before re-upgrade, 0 old items re-push.
	withSQL := runScenario(t, true)
	if len(withSQL) != 0 {
		t.Fatalf("expected 0 re-pushed old items after SQL cleanup, got %d: %+v", len(withSQL), withSQL)
	}
}
