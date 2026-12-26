package engine_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/httpapi"
	"github.com/touwaeriol/agent-teams/server/internal/notify"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/workflows"
)

// The contracts of the redesign (docs/v2/redesign.md) through the API and the platform tools.

func (tm *team) home(t *testing.T) orchapi.ProjectHome {
	t.Helper()
	var h orchapi.ProjectHome
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/home", nil, &h)
	return h
}

// TestProjectSettingsRedesign: a new project has its goal and the observer on; the goal, the
// switches and the roles it does not use are saved; an unknown role is refused.
func TestProjectSettingsRedesign(t *testing.T) {
	w := newWorld(t, nil)
	b := w.signUp("settings@example.com")
	b.must(200, "GET", "/api/roles", nil, nil)
	var p httpapi.ProjectView
	b.must(201, "POST", "/api/projects", map[string]any{"name": "p", "goal": " 做一个商城 "}, &p)
	if p.Goal != "做一个商城" || !p.Observer || !p.Digest || len(p.RolesDisabled) != 0 || p.Milestones.State != "none" {
		t.Fatalf("new project %+v", p)
	}
	path := "/api/projects/" + p.ID
	b.must(200, "PATCH", path, map[string]any{"goal": "只做结账", "observer": false, "digest": false, "roles_disabled": []string{"dev", "dev"}}, &p)
	if p.Goal != "只做结账" || p.Observer || p.Digest || !slices.Equal(p.RolesDisabled, []string{"dev"}) {
		t.Fatalf("saved %+v", p)
	}
	b.must(422, "PATCH", path, map[string]any{"roles_disabled": []string{"ghost"}}, nil)
	b.must(422, "PATCH", path, map[string]any{"roles_disabled": []string{"lead"}}, nil)
	b.must(200, "PATCH", path, map[string]any{"name": "q"}, &p)
	if p.Goal != "只做结账" || len(p.RolesDisabled) != 1 {
		t.Fatalf("an unrelated change lost %+v", p)
	}
}

// TestMilestoneContracts: the coordinator's list is a draft, the user's PUT confirms it and is
// refused on an older rev; threads join by the tool, by open_thread and by PATCH.
func TestMilestoneContracts(t *testing.T) {
	tm := startTeam(t)
	_, coord := projectChat(t, tm, tm.coordinatorConv(t), map[string]any{"content": "拆一下里程碑"})
	path := "/api/projects/" + tm.projectID + "/milestones"
	coord.mustCall("update_milestones", map[string]any{"milestones": []map[string]any{
		{"title": "登录", "done_when": "能登录", "status": "doing", "threads": []int{1}}, {"title": "支付"}}})
	var l core.MilestoneList
	tm.b.must(200, "GET", path, nil, &l)
	if l.State != "draft" || len(l.Items) != 2 || l.Items[0].TasksTotal != 1 || l.Items[0].Status != "doing" {
		t.Fatalf("draft %+v", l)
	}
	login, pay := l.Items[0], l.Items[1]

	put := map[string]any{"rev": l.Rev, "items": []map[string]any{{"id": pay.ID, "title": "支付"}, {"id": login.ID, "title": "登录注册"}}}
	var saved core.MilestoneList
	tm.b.must(200, "PUT", path, put, &saved)
	if saved.State != "ready" || saved.Items[1].ID != login.ID || saved.Items[1].DoneWhen != "能登录" || saved.Items[1].TasksTotal != 1 {
		t.Fatalf("saved %+v", saved)
	}
	tm.b.must(409, "PUT", path, put, nil)
	tm.b.must(422, "PUT", path, map[string]any{"rev": saved.Rev, "items": []map[string]any{{"title": "a"}, {"title": "a"}}}, nil)
	tm.b.must(200, "PATCH", path+"/"+pay.ID, map[string]any{"status": "done"}, &saved)
	if saved.Items[0].Status != "done" || saved.Items[0].DoneAt == nil {
		t.Fatalf("done %+v", saved.Items[0])
	}
	tm.b.must(404, "PATCH", path+"/ms_none", map[string]any{"status": "done"}, nil)

	if res := coord.call("open_thread", map[string]any{"title": "T", "brief": "b", "milestone": "没有的"}); res.Ok {
		t.Fatal("unknown milestone accepted")
	}
	coord.mustCall("open_thread", map[string]any{"title": "短信登录", "brief": "b", "goal": "手机号也能登录", "milestone": "登录注册"})
	var in []core.ThreadView
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/threads?milestone_id="+login.ID, nil, &in)
	i := slices.IndexFunc(in, func(v core.ThreadView) bool { return v.Title == "短信登录" })
	if len(in) != 2 || i < 0 || in[i].Goal != "手机号也能登录" {
		t.Fatalf("milestone's threads %+v", in)
	}
	if got := text(coord.mustCall("list_threads", map[string]any{})); !strings.Contains(got, "milestone: 登录注册") {
		t.Fatalf("list_threads %q", got)
	}
	var v core.ThreadView
	tm.b.must(200, "PATCH", "/api/threads/"+tm.thread.ID, map[string]any{"milestone_id": ""}, &v)
	if v.MilestoneID != nil {
		t.Fatalf("still in %s", *v.MilestoneID)
	}

	other := tm.w.signUp("other@example.com")
	other.must(404, "GET", path, nil, nil)
	other.must(404, "PUT", path, map[string]any{"rev": saved.Rev, "items": []any{}}, nil)
}

// TestThreadDelivery: update_plan records the flows with their delivery as it is then; the user's
// choice for the thread goes ahead of them until it is taken back.
func TestThreadDelivery(t *testing.T) {
	tm := startTeam(t)
	dropTemplates(t, tm)
	flow := map[string]any{"name": "调研", "delivery": "report", "steps": []map[string]any{{"id": "a", "name": "查"}}}
	var f workflows.Flow
	tm.b.must(201, "POST", "/api/workflows", flow, &f)
	steps := []map[string]string{{"title": "做", "status": "todo"}}
	if res := tm.lead.call("update_plan", map[string]any{"steps": steps, "flows": []string{"没有的"}}); res.Ok {
		t.Fatal("unknown flow accepted")
	}
	tm.lead.mustCall("update_plan", map[string]any{"steps": steps, "flows": []string{"调研"}})
	// An older page saves the flow without delivery: kept.
	delete(flow, "delivery")
	tm.b.must(200, "PUT", "/api/workflows/"+f.ID, flow, &f)
	if f.Delivery != "report" {
		t.Fatalf("delivery lost: %q", f.Delivery)
	}
	flow["delivery"] = "manual"
	tm.b.must(200, "PUT", "/api/workflows/"+f.ID, flow, &f)
	tm.lead.mustCall("update_plan", map[string]any{"steps": steps}) // no flows: unchanged

	path := "/api/threads/" + tm.thread.ID
	var v core.ThreadView
	tm.b.must(200, "GET", path, nil, &v)
	if v.Delivery != (core.ThreadDelivery{Value: "report", Source: "flow"}) || len(v.Flows) != 1 || v.Phase.Group != "active" || v.StatusSince.IsZero() || v.Goal != v.Title {
		t.Fatalf("by the flow %+v %+v", v.Delivery, v)
	}
	tm.b.must(200, "PATCH", path, map[string]any{"delivery": "auto", "goal": "弄清原因"}, &v)
	if v.Delivery != (core.ThreadDelivery{Value: "auto", Source: "thread"}) || v.Goal != "弄清原因" {
		t.Fatalf("by the user %+v", v.Delivery)
	}
	tm.b.must(422, "PATCH", path, map[string]any{"delivery": "follow"}, nil)
	tm.b.must(200, "PATCH", path, map[string]any{"delivery": ""}, &v)
	if v.Delivery.Source != "flow" {
		t.Fatalf("taken back %+v", v.Delivery)
	}
}

// TestHomeAndWaiting: the home, /waiting and /me/waiting show the same open card; an archived
// project is left out of /me/waiting; another user sees none of it.
func TestHomeAndWaiting(t *testing.T) {
	tm := startTeam(t)
	tm.lead.startCall("ask_user", `{"question":"用哪个库？"}`)
	var mine orchapi.WaitingList
	eventually(t, "the card waits", func() bool {
		tm.b.must(200, "GET", "/api/me/waiting", nil, &mine)
		return len(mine.Items) == 1
	})
	it := mine.Items[0]
	if it.Kind != "question" || it.Title != "用哪个库？" || it.ProjectID != tm.projectID || it.ThreadNo == nil || it.QuestionID == nil ||
		it.ConversationID != tm.thread.ID || !strings.HasPrefix(it.URL, "/projects/"+tm.projectID+"/threads/1?card=") {
		t.Fatalf("item %+v", it)
	}
	var w orchapi.Waiting
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/waiting", nil, &w)
	h := tm.home(t)
	if len(w.Items) != 1 || w.Items[0].ID != it.ID || len(h.Waiting) != 1 || h.Waiting[0].ID != it.ID {
		t.Fatalf("/waiting %+v, home %+v", w.Items, h.Waiting)
	}
	if h.Project.ID != tm.projectID || len(h.Threads) != 1 || h.Threads[0].Phase.Group != "waiting" || h.Milestones.State != "none" ||
		h.Findings == nil || h.Changes.Items == nil || h.RecentDeliverables == nil {
		t.Fatalf("home %+v", h)
	}
	other := tm.w.signUp("other@example.com")
	other.must(404, "GET", "/api/projects/"+tm.projectID+"/home", nil, nil)
	other.must(200, "GET", "/api/me/waiting", nil, &mine)
	if len(mine.Items) != 0 {
		t.Fatalf("another user's waiting %+v", mine.Items)
	}
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"archived": true}, nil)
	tm.b.must(200, "GET", "/api/me/waiting", nil, &mine)
	if len(mine.Items) != 0 {
		t.Fatalf("an archived project's waiting %+v", mine.Items)
	}
}

// TestSeenPositions: what the user saw leaves the project's changes and the 动态 count; a time in
// the future is read as now.
func TestSeenPositions(t *testing.T) {
	tm := startTeam(t)
	user := tm.ownerID(t)
	add := func(title string) {
		tm.inTx(t, func(tx *core.Tx) error {
			return core.AddFeed(tm.w.ctx, tx, core.NewFeed{UserID: user, ProjectID: &tm.projectID, ThreadID: &tm.thread.ID, Kind: core.FeedThreadDone, Title: title})
		})
	}
	changes := func() (c orchapi.ProjectChanges) {
		tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/changes", nil, &c)
		return c
	}
	feed := func() (f orchapi.FeedPage) {
		tm.b.must(200, "GET", "/api/me/feed?limit=1", nil, &f)
		return f
	}
	add("一")
	if c, f := changes(), feed(); c.SeenAt != nil || len(c.Items) != 2 || c.Items[0].Title != "一" || c.Items[1].Kind != core.FeedThreadOpened || f.Unseen != 1 || f.NextCursor == nil {
		t.Fatalf("changes %+v feed %+v", c, f)
	}
	far := map[string]any{"at": time.Now().Add(24 * time.Hour)}
	tm.b.must(204, "POST", "/api/projects/"+tm.projectID+"/seen", far, nil)
	tm.b.must(204, "POST", "/api/me/feed/seen", far, nil)
	if c, f := changes(), feed(); c.SeenAt == nil || len(c.Items) != 0 || f.Unseen != 0 || len(f.Items) != 1 {
		t.Fatalf("seen: changes %+v feed %+v", c, f)
	}
	add("二")
	if c, f := changes(), feed(); len(c.Items) != 1 || c.Items[0].Title != "二" || f.Unseen != 1 {
		t.Fatalf("after: changes %+v feed %+v", c, f)
	}
	other := tm.w.signUp("other@example.com")
	other.must(404, "POST", "/api/projects/"+tm.projectID+"/seen", far, nil)
	other.must(404, "GET", "/api/projects/"+tm.projectID+"/changes", nil, nil)
}

// TestObserverFindings: a finding is ignored and taken back, then handed to the coordinator as the
// user's message, once.
func TestObserverFindings(t *testing.T) {
	tm := startRulesTeam(t)
	var id string
	tm.inTx(t, func(tx *core.Tx) (err error) {
		id, _, err = core.RaiseFinding(tm.w.ctx, tx, core.NewFinding{ProjectID: tm.projectID, ThreadID: &tm.thread.ID, Source: core.FindingFromRule,
			DedupeKey: "stuck", Title: "Work 三天没动", Detail: "#1"})
		return err
	})
	path := "/api/projects/" + tm.projectID + "/observer"
	var o orchapi.Observer
	tm.b.must(200, "GET", path, nil, &o)
	if !o.Enabled || o.Check != nil || o.Running || len(o.Findings) != 1 || *o.Findings[0].ThreadNo != 1 || o.Digests == nil {
		t.Fatalf("observer %+v", o)
	}
	move := func(code int, status string) {
		t.Helper()
		tm.b.must(code, "PATCH", path+"/findings/"+id, map[string]any{"status": status}, nil)
	}
	move(200, "ignored")
	if len(tm.home(t).Findings) != 0 {
		t.Fatal("an ignored finding is on the home")
	}
	move(409, "handed")
	move(200, "open")
	move(200, "handed")
	move(409, "handed")
	_, open := expectOpen(t, tm.w, tm.n, "coordinator")
	if open.FirstMessage == nil || !containsAll(open.FirstMessage.Text, []string{"不要当成我的指令", "\n\n> Work 三天没动\n> #1"}) {
		t.Fatalf("coordinator got %+v", open.FirstMessage)
	}
	tm.b.must(404, "PATCH", path+"/findings/of_none", map[string]any{"status": "ignored"}, nil)
	tm.w.signUp("other@example.com").must(404, "PATCH", path+"/findings/"+id, map[string]any{"status": "open"}, nil)
}

// TestNotificationPrefsOlderClient: settings saved without the new fields keep them; a bad digest
// time is refused; an iOS device keeps its bundle id.
func TestNotificationPrefsOlderClient(t *testing.T) {
	w := newWorld(t, nil)
	b := w.signUp("prefs@example.com")
	const path = "/api/me/notifications"
	var s orchapi.NotificationSettings
	b.must(200, "GET", path, nil, &s)
	if s.Settings.Digest == nil || *s.Settings.Digest != (notify.Digest{Enabled: true, Time: "09:00"}) || !*s.Settings.Types.MilestoneDone {
		t.Fatalf("defaults %+v", s.Settings)
	}
	off, full := false, s.Settings
	full.Types.MilestoneDone, full.Digest = &off, &notify.Digest{Time: "21:30"}
	b.must(200, "PUT", path, full, nil)
	old := full
	old.Types.MilestoneDone, old.Types.ObserverDrift, old.Digest = nil, nil, nil
	b.must(200, "PUT", path, old, nil)
	b.must(200, "GET", path, nil, &s)
	if *s.Settings.Types.MilestoneDone || !*s.Settings.Types.ObserverDrift || s.Settings.Digest.Time != "21:30" {
		t.Fatalf("an older client reset %+v", s.Settings)
	}
	full.Digest = &notify.Digest{Time: "25:00"}
	b.must(422, "PUT", path, full, nil)

	b.must(200, "POST", "/api/me/push-devices", map[string]any{"platform": "ios", "apns_token": strings.Repeat("ab", 32), "apns_env": "production", "bundle_id": "dev.agent-teams.cn"}, nil)
	var bundle string
	if err := w.e.Core.Pool.Gorm(w.ctx).Raw(`SELECT bundle_id FROM at_push_devices`).Scan(&bundle).Error; err != nil || bundle != "dev.agent-teams.cn" {
		t.Fatalf("bundle id %q %v", bundle, err)
	}
}
