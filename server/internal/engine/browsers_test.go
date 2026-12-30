package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/browserhub/hubtest"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browserview"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// browserTeam is a team on a console with a (fake) browser service.
func browserTeam(t *testing.T) (*team, *hubtest.Hub) {
	t.Helper()
	hub := &hubtest.Hub{}
	w := newWorldWith(t, nil, func(e *engine.Engine) {
		hub.DB = e.Core.Pool
		e.Tools.Browsers = hub
	})
	tm := teamIn(t, w)
	hub.Default = func(ctx context.Context, _ string) (browsers.Browser, error) {
		return browsers.ProjectBrowser(ctx, w.db.Pool, tm.userID(), tm.projectID)
	}
	return tm, hub
}

func (tm *team) userID() string {
	tm.w.t.Helper()
	id, err := core.ProjectOwner(tm.w.ctx, tm.w.db.Pool, tm.projectID)
	if err != nil {
		tm.w.t.Fatal(err)
	}
	return id
}

func (tm *team) browsers() orchapi.ConversationBrowsers {
	tm.w.t.Helper()
	var out orchapi.ConversationBrowsers
	tm.b.must(200, "GET", "/api/conversations/"+tm.thread.ID+"/browsers", nil, &out)
	return out
}

func (tm *team) openCards() []core.QuestionView {
	tm.w.t.Helper()
	var out struct{ Questions []core.QuestionView }
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/waiting", nil, &out)
	return out.Questions
}

func (tm *team) status() string {
	tm.w.t.Helper()
	var v core.ThreadView
	tm.b.must(200, "GET", "/api/threads/"+tm.thread.ID, nil, &v)
	return v.Status
}

// openTabOf gives the agent a tab in the project's browser, as its first command would.
func (tm *team) openTabOf(hub *hubtest.Hub, a *fakeAgent, who string) (browsers.Browser, browsers.Tab) {
	tm.w.t.Helper()
	b, err := hub.SessionBrowser(tm.w.ctx, a.session)
	if err == nil {
		b, err = hub.Ensure(tm.w.ctx, b)
	}
	if err != nil {
		tm.w.t.Fatal(err)
	}
	tab, err := hub.OpenTab(tm.w.ctx, browsers.Tab{BrowserID: b.ID, SessionID: &a.session, ConversationID: tm.thread.ID, OwnerLabel: who}, "http://n1.localhost:5173/login")
	if err != nil {
		tm.w.t.Fatal(err)
	}
	return b, tab
}

func helpOutcome(t *testing.T, r protocol.ToolResult) protocol.RequestBrowserHelpResult {
	t.Helper()
	var out protocol.RequestBrowserHelpResult
	if !r.Ok || r.Structured == nil || json.Unmarshal(*r.Structured, &out) != nil {
		t.Fatalf("result %+v", r)
	}
	return out
}

// TestBrowserHelp: request_browser_help blocks until the user answers its card, which names the
// browser and the tab; the tab shows who asks for what; only done and skipped are answers.
func TestBrowserHelp(t *testing.T) {
	tm, hub := browserTeam(t)
	hub.SignInErr = errors.New("browser went away") // only logged: the answer stands
	stream := tm.b.stream("/api/projects/"+tm.projectID+"/events", "")
	b, tab := tm.openTabOf(hub, tm.dev, "a1")
	tm.dev.mustCall("report_progress", map[string]any{"text": "正在核对来源"})

	ask := tm.dev.startCall("request_browser_help", `{"reason":"请登录统计后台","what":"login"}`)
	tm.dev.noResult(ask)
	cards := tm.openCards()
	if len(cards) != 1 || !cards[0].Blocking || cards[0].Text != "请登录统计后台" || !slices.Equal(cards[0].Options, []string{"done", "skipped"}) {
		t.Fatalf("cards %+v", cards)
	}
	detail := map[string]any{"browser_id": b.ID, "target_id": tab.TargetID, "what": "login"}
	if got, _ := cards[0].Detail["browser"].(map[string]any); len(got) != 3 || got["browser_id"] != b.ID || got["target_id"] != tab.TargetID || got["what"] != "login" {
		t.Fatalf("detail %+v, want %+v", cards[0].Detail, detail)
	}
	list := tm.browsers()
	if list.Default != browsers.KindProject || len(list.Browsers) != 1 || len(list.Browsers[0].Tabs) != 1 {
		t.Fatalf("browsers %+v", list)
	}
	v := list.Browsers[0].Tabs[0]
	if v.Who != "a1" || v.RoleTitle != "开发" || v.Doing != "正在核对来源" || !v.Busy || v.URL != "http://localhost:5173/login" || v.Asking == nil ||
		*v.Asking != (orchapi.BrowserAskingView{QuestionID: cards[0].ID, What: "login", Reason: "请登录统计后台"}) {
		t.Fatalf("tab %+v", v)
	}
	if s := tm.status(); s != "waiting" {
		t.Fatalf("thread %s while help is wanted", s)
	}

	answer := "/api/conversations/" + tm.thread.ID + "/questions/"
	for _, bad := range []string{"我没有账号", "完成了", ""} {
		tm.b.must(422, "POST", answer+cards[0].ID+"/answer", map[string]string{"answer": bad}, nil)
	}
	var me struct{ Items []core.WaitingItem }
	tm.b.must(200, "GET", "/api/me/waiting", nil, &me)
	if len(me.Items) != 1 || me.Items[0].Browser == nil || *me.Items[0].Browser != (browsers.HelpRequest{BrowserID: b.ID, TargetID: tab.TargetID, What: "login"}) {
		t.Fatalf("waiting %+v", me.Items)
	}
	tm.b.must(200, "POST", answer+cards[0].ID+"/answer", map[string]string{"answer": "done"}, nil)
	res := tm.dev.result(ask)
	if out := helpOutcome(t, res); out.Outcome != "done" || out.QuestionID != cards[0].ID || !strings.Contains(text(res), "snapshot") {
		t.Fatalf("done: %+v %s", out, text(res))
	}
	stream.wait(t, "question", `"status":"answered"`, `"answer":"done"`, `"browser_id":"`+b.ID+`"`, `"target_id":"`+tab.TargetID+`"`)
	stream.wait(t, "browser", b.ID, tm.thread.ID)
	eventually(t, "the sign-in", func() bool { return len(hub.SignIns()) == 1 })
	if v := tm.browsers().Browsers[0].Tabs[0]; v.Asking != nil {
		t.Fatalf("still asking %+v", v.Asking)
	}

	if err := hub.CloseTab(tm.w.ctx, b.ID, tab.TargetID); err != nil {
		t.Fatal(err)
	}
	other := tm.lead.startCall("request_browser_help", `{"reason":"确认一下"}`) // no tab, and a lead waits too
	tm.lead.noResult(other)
	cards = tm.openCards()
	if got, _ := cards[0].Detail["browser"].(map[string]any); len(cards) != 1 || got["target_id"] != "" || got["browser_id"] != b.ID || got["what"] != "other" {
		t.Fatalf("without a tab: %+v", cards)
	}
	tm.b.must(200, "POST", answer+cards[0].ID+"/answer", map[string]string{"answer": "skipped"}, nil)
	if out := helpOutcome(t, tm.lead.result(other)); out.Outcome != "skipped" {
		t.Fatalf("skipped: %+v", out)
	}
	if got := hub.SignIns(); !slices.Equal(got, []string{b.ID + " " + tab.TargetID}) {
		t.Fatalf("sign-ins %v", got)
	}
}

// TestBrowserHelpEnds: the card closes with the session that asked (and the thread goes on) or with
// the thread; a message in the chat lets the waiting lead go on with the card still open.
func TestBrowserHelpEnds(t *testing.T) {
	tm, hub := browserTeam(t)
	tm.openTabOf(hub, tm.dev, "a1")
	tm.dev.noResult(tm.dev.startCall("request_browser_help", `{"reason":"过一下验证码","what":"captcha"}`))
	tm.lead.mustCall("cancel_agent", map[string]any{"handle": "a1", "reason": "不用了"})
	if cards := tm.openCards(); len(cards) != 0 || tm.status() != "running" {
		t.Fatalf("after its session: %+v, thread %s", cards, tm.status())
	}

	ask := tm.lead.startCall("request_browser_help", `{"reason":"请登录"}`)
	tm.lead.noResult(ask)
	tm.b.must(202, "POST", "/api/conversations/"+tm.thread.ID+"/messages", map[string]string{"content": "先别登录"}, nil)
	if res := tm.lead.result(ask); !res.Ok || res.Structured != nil || !strings.Contains(text(res), "still open") {
		t.Fatalf("released %+v", res)
	}
	if cards := tm.openCards(); len(cards) != 1 {
		t.Fatalf("cards %+v", cards)
	}
	tm.b.must(200, "POST", "/api/threads/"+tm.thread.ID+"/archive", nil, nil)
	if cards := tm.openCards(); len(cards) != 0 {
		t.Fatalf("after the thread: %+v", cards)
	}
}

// TestBrowserHelpInChat: a card the lead closes for what the user wrote is done and brings the
// asker the user's words; closed without any it is skipped. Other cards name no browser.
func TestBrowserHelpInChat(t *testing.T) {
	tm, hub := browserTeam(t)
	tm.openTabOf(hub, tm.dev, "a1")
	for _, c := range []struct{ words, outcome, told string }{{"登录好了，用的是测试账号", "done", "用的是测试账号"}, {"", "skipped", "skipped"}} {
		ask := tm.dev.startCall("request_browser_help", `{"reason":"请登录","what":"login"}`)
		tm.dev.noResult(ask)
		id := tm.openCards()[0].ID
		args := map[string]string{"question_id": id}
		if c.words != "" {
			args["answer"] = c.words
		}
		tm.lead.mustCall("close_question", args)
		res := tm.dev.result(ask)
		if out := helpOutcome(t, res); string(out.Outcome) != c.outcome || !strings.Contains(text(res), c.told) {
			t.Fatalf("%q: %+v %s", c.words, out, text(res))
		}
		if q, err := core.QuestionByID(tm.w.ctx, tm.w.db.Pool, tm.thread.ID, id); err != nil || q.Answer == nil || *q.Answer != c.outcome {
			t.Fatalf("stored %+v %v", q.Answer, err)
		}
	}
	eventually(t, "the sign-in", func() bool { return len(hub.SignIns()) == 1 }) // done only, not skipped
	tm.lead.mustCall("ask_user", map[string]any{"question": "要不要暗色模式？"})
	var me struct{ Items []core.WaitingItem }
	tm.b.must(200, "GET", "/api/me/waiting", nil, &me)
	if len(me.Items) != 1 || me.Items[0].Browser != nil {
		t.Fatalf("a plain question: %+v", me.Items)
	}
}

// TestUseBrowser: a session switches to the project's, the task's own, a new incognito browser or
// one by id; nothing outside its task.
func TestUseBrowser(t *testing.T) {
	tm, hub := browserTeam(t)
	use := func(which string) protocol.UseBrowserResult {
		t.Helper()
		res := tm.dev.mustCall("use_browser", map[string]string{"browser": which})
		var out protocol.UseBrowserResult
		_ = json.Unmarshal(*res.Structured, &out)
		if b, ok := hub.Used(tm.dev.session); !ok || b.ID != out.BrowserID {
			t.Fatalf("%s: session uses %+v, told %+v", which, b, out)
		}
		return out
	}
	project, task := use("project"), use("task")
	if project.Kind != "project" || task.Kind != "task" || task.Phase != "live" || use("task").BrowserID != task.BrowserID {
		t.Fatalf("project %+v task %+v", project, task)
	}
	first, second := use("incognito"), use("incognito")
	if first.Kind != "incognito" || first.BrowserID == second.BrowserID {
		t.Fatalf("incognito %+v %+v", first, second)
	}
	if got := use(task.BrowserID); got.BrowserID != task.BrowserID {
		t.Fatalf("by id %+v", got)
	}
	hub.Full = true
	if got := tm.dev.mustCall("use_browser", map[string]string{"browser": "project"}); !strings.Contains(text(got), "starts when one is free") {
		t.Fatalf("queued: %s", text(got))
	}

	var other core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "Other", "brief": "x"}, &other)
	place := browsers.Place{UserID: tm.userID(), ProjectID: tm.projectID, ConversationID: other.ID, ThreadID: &other.ID}
	theirs, err := browsers.OwnBrowser(tm.w.ctx, tm.w.db.Pool, place.New(browsers.KindTask))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{theirs.ID, "br_nope"} {
		if res := tm.dev.call("use_browser", map[string]string{"browser": id}); res.Ok || !strings.Contains(text(res), "no browser") {
			t.Fatalf("%s: %+v", id, res)
		}
	}
}

// TestBrowserRoutes: a conversation's browsers and tabs over the API; another user sees none of it.
func TestBrowserRoutes(t *testing.T) {
	tm, hub := browserTeam(t)
	stranger := tm.w.signUp("stranger@example.com")
	base := "/api/conversations/" + tm.thread.ID + "/browsers"
	if l := tm.browsers(); len(l.Browsers) != 1 || l.Browsers[0].Kind != "project" || l.Browsers[0].Phase != "idle" {
		t.Fatalf("the project's browser is there to open: %+v", l)
	}
	project := tm.browsers().Browsers[0].ID

	var made orchapi.BrowserView
	setup := map[string]any{"language": "ja-JP", "timezone": "Asia/Tokyo", "device": "phone", "proxy": "socks5h://me:hunter2@proxy.test:1080"}
	tm.b.must(201, "POST", base, map[string]any{"kind": "task", "name": " 日语 ", "setup": setup}, &made)
	if made.Kind != "task" || made.Name != "日语" || made.Phase != "live" || made.Setup.Proxy != "socks5h://me@proxy.test:1080" {
		t.Fatalf("made %+v", made)
	}
	for field, bad := range map[string]string{"language": "??", "timezone": "Mars/One", "proxy": "ftp://x"} {
		tm.b.must(422, "POST", base, map[string]any{"kind": "task", "setup": map[string]any{field: bad}}, nil)
	}
	tm.b.must(422, "POST", base, map[string]any{"kind": "project"}, nil)

	one := "/api/browsers/" + made.ID
	var tab orchapi.BrowserTabView
	tm.b.must(201, "POST", one+"/tabs", map[string]any{"conversation_id": tm.thread.ID, "url": "https://a.test/"}, &tab)
	tm.b.must(422, "POST", one+"/tabs", map[string]any{"conversation_id": tm.thread.ID, "url": "file:///etc/passwd"}, nil)
	var other core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "Other", "brief": "x"}, &other)
	tm.b.must(404, "POST", one+"/tabs", map[string]any{"conversation_id": other.ID}, nil)
	tm.b.must(200, "POST", "/api/browsers/"+project+"/open", nil, nil)
	tm.b.must(201, "POST", "/api/browsers/"+project+"/tabs", map[string]any{"conversation_id": other.ID}, nil)
	l := tm.browsers()
	if len(l.Browsers) != 2 || l.Browsers[0].ID != project || len(l.Browsers[0].Tabs) != 0 || len(l.Browsers[1].Tabs) != 1 ||
		l.Browsers[1].Tabs[0].ID != tab.ID || l.Browsers[1].Tabs[0].Who != "" || l.Browsers[1].Tabs[0].Asking != nil {
		t.Fatalf("another task's tab shows, or the own is wrong: %+v", l)
	}

	for _, r := range [][2]string{{"GET", base}, {"POST", one + "/open"}, {"DELETE", one}, {"DELETE", one + "/tabs/" + tab.ID}, {"GET", one + "/tabs/" + tab.ID + "/view"},
		{"GET", "/api/projects/" + tm.projectID + "/browser"}, {"DELETE", "/api/projects/" + tm.projectID + "/browser/sites"}} {
		if code, raw := stranger.do(r[0], r[1], nil); code != 404 && !(code == 403 && strings.HasSuffix(r[1], "/view")) {
			t.Fatalf("stranger %s %s = %d %s", r[0], r[1], code, raw)
		}
	}
	tm.b.must(204, "DELETE", one+"/tabs/"+tab.ID, nil, nil)
	tm.b.must(404, "DELETE", one+"/tabs/"+tab.ID, nil, nil)
	tm.b.must(204, "DELETE", one, nil, nil)
	tm.b.must(404, "POST", one+"/open", nil, nil)

	hub.Down = true
	for _, r := range [][2]string{{"GET", base}, {"POST", "/api/browsers/" + project + "/open"}, {"GET", "/api/projects/" + tm.projectID + "/browser"}} {
		if code, raw := tm.b.do(r[0], r[1], nil); code != 503 || !strings.Contains(string(raw), "browser_unavailable") {
			t.Fatalf("without the service %s %s = %d %s", r[0], r[1], code, raw)
		}
	}
	tm.w.e.Tools.Browsers = nil
	if code, _ := tm.b.do("GET", base, nil); code != 503 {
		t.Fatalf("not configured = %d", code)
	}
}

// TestProjectBrowserSettings: the default, the project's own browser (its address never comes back,
// not even in an error) and signing out.
func TestProjectBrowserSettings(t *testing.T) {
	tm, hub := browserTeam(t)
	path := "/api/projects/" + tm.projectID + "/browser"
	secretURL := "wss://chrome.test/?token=hunter2"
	var v orchapi.ProjectBrowserView
	code, raw := tm.b.do("PUT", path, map[string]any{"default": "task", "external_url": secretURL})
	_ = json.Unmarshal(raw, &v)
	if code != 200 || v.Default != "task" || !v.ExternalSaved || v.ExternalSavedAt == nil || strings.Contains(string(raw), "hunter2") {
		t.Fatalf("saved %d %s", code, raw)
	}
	tm.b.must(422, "PUT", path, map[string]any{"external_url": "chrome:9222"}, nil)
	tm.b.must(422, "PUT", path, map[string]any{"default": "incognito"}, nil)
	if tm.browsers().Default != "task" || !tm.browsers().Browsers[0].External {
		t.Fatalf("browsers %+v", tm.browsers())
	}

	var tried []string
	answers := []error{nil, errors.New("dial " + secretURL + ": refused"), msg.Err("它不是浏览器")}
	hub.External = func(address string) (string, error) {
		tried = append(tried, address)
		return "Chrome/159", answers[len(tried)-1]
	}
	for i, body := range []map[string]string{{}, {}, {"external_url": "http://10.0.0.1:9222"}} {
		var res orchapi.BrowserTestResult
		tm.b.must(200, "POST", path+"/test", body, &res)
		if res.OK != (i == 0) || strings.Contains(res.Error, "hunter2") || (i == 0) != (res.Browser == "Chrome/159") || (i == 2) != (res.Error == "它不是浏览器") {
			t.Fatalf("test %d: %+v", i, res)
		}
	}
	if !slices.Equal(tried, []string{secretURL, secretURL, "http://10.0.0.1:9222"}) {
		t.Fatalf("tried %v", tried)
	}
	tm.b.must(200, "PUT", path, map[string]any{"external_url": ""}, &v)
	if v.ExternalSaved || v.Default != "task" {
		t.Fatalf("removed %+v", v)
	}
	tm.b.must(422, "POST", path+"/test", map[string]string{}, nil)
	// Both changes of the address were passed on, the change of the default was not.
	moved := "address of " + tm.projectID
	eventually(t, "the hub to hear of the address", func() bool { return slices.Equal(hub.Forgotten(), []string{moved, moved}) })

	for _, site := range []string{"a.test", "b.test"} {
		if err := browsers.SignedIn(tm.w.ctx, tm.w.db.Pool, tm.projectID, site); err != nil {
			t.Fatal(err)
		}
	}
	tm.b.must(404, "DELETE", path+"/sites/c.test", nil, nil)
	tm.b.must(204, "DELETE", path+"/sites/a.test", nil, nil)
	tm.b.must(200, "GET", path, nil, &v)
	if len(v.Sites) != 1 || v.Sites[0].Site != "b.test" {
		t.Fatalf("sites %+v", v.Sites)
	}
	tm.b.must(204, "DELETE", path+"/sites", nil, nil)
	tm.b.must(200, "GET", path, nil, &v)
	if len(v.Sites) != 0 || !slices.Equal(hub.Forgotten(), []string{moved, moved, "site a.test", "profile " + tm.projectID}) {
		t.Fatalf("sites %+v, hub %v", v.Sites, hub.Forgotten())
	}
}

// TestBrowserViewSocket: the view needs the session's CSRF token, carries input to the page, and
// says why it ends.
func TestBrowserViewSocket(t *testing.T) {
	tm, hub := browserTeam(t)
	b, tab := tm.openTabOf(hub, tm.dev, "a1")
	url := "ws" + strings.TrimPrefix(tm.w.srv.URL, "http") + "/api/browsers/" + b.ID + "/tabs/" + tab.TargetID + "/view"
	dial := func(who *browser, protocols ...string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(tm.w.ctx, url, &websocket.DialOptions{HTTPClient: &http.Client{Jar: who.http.Jar}, Subprotocols: protocols})
	}
	if _, r, err := dial(tm.b, browsers.ViewProtocol); err == nil || r.StatusCode != 403 {
		t.Fatalf("without csrf: %v", err)
	}
	stranger := tm.w.signUp("stranger@example.com")
	if _, r, err := dial(stranger, browsers.ViewProtocol, "csrf."+stranger.csrf()); err == nil || r.StatusCode != 404 {
		t.Fatalf("stranger: %v", err)
	}
	client := &http.Client{} // the desktop and mobile clients: no cookie, the token as a subprotocol
	bearer := []string{browsers.ViewProtocol, "bearer." + tm.b.session()}
	app, _, err := websocket.Dial(tm.w.ctx, url, &websocket.DialOptions{HTTPClient: client, Subprotocols: bearer, HTTPHeader: http.Header{"Origin": {"app://bundle"}}})
	if err != nil {
		t.Fatalf("bearer subprotocol: %v", err)
	}
	app.CloseNow()
	for _, upgrade := range []string{"", "websocket"} { // no other route takes it
		req, _ := http.NewRequest("GET", tm.w.srv.URL+"/api/conversations/"+tm.thread.ID+"/browsers", nil)
		req.Header.Set("Sec-WebSocket-Protocol", strings.Join(bearer, ", "))
		if upgrade != "" {
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", upgrade)
		}
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 401 {
			t.Fatalf("a REST route with a bearer subprotocol = %d", r.StatusCode)
		}
	}
	last := func(c *websocket.Conn) browsers.ViewMessage {
		t.Helper()
		for {
			var m browsers.ViewMessage
			_, raw, err := c.Read(tm.w.ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _ = json.Unmarshal(raw, &m); m.Type == browsers.ViewClosed {
				return m
			}
		}
	}
	conn, _, err := dial(tm.b, browsers.ViewProtocol, "csrf."+tm.b.csrf())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := conn.Write(tm.w.ctx, websocket.MessageText, []byte(`{"type":"text","text":"hi"}`)); err != nil {
		t.Fatal(err)
	}
	page := hub.PageOf(tab.TargetID)
	eventually(t, "the text in the page", func() bool { return len(page.Calls("Input.insertText")) == 1 })
	page.Gone()
	if m := last(conn); m.Code != browsers.ClosedTab {
		t.Fatalf("closed %+v", m)
	}

	if err := browsers.SetPhase(tm.w.ctx, tm.w.db.Pool, b.ID, browsers.PhaseIdle, ""); err != nil {
		t.Fatal(err)
	}
	if err := hub.CloseTab(tm.w.ctx, b.ID, tab.TargetID); err != nil {
		t.Fatal(err)
	}
	if err := browsers.AddTab(tm.w.ctx, tm.w.db.Pool, tab); err != nil {
		t.Fatal(err)
	}
	conn, _, err = dial(tm.b, browsers.ViewProtocol, "csrf."+tm.b.csrf())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if m := last(conn); m.Code != browsers.ClosedBrowser {
		t.Fatalf("browser not running: %+v", m)
	}
}

// TestBrowserViewSignedOut: an open view ends once its user signed out.
func TestBrowserViewSignedOut(t *testing.T) {
	was := browserview.PingEvery
	browserview.PingEvery = 100 * time.Millisecond
	t.Cleanup(func() { browserview.PingEvery = was })
	tm, hub := browserTeam(t)
	b, tab := tm.openTabOf(hub, tm.dev, "a1")
	url := "ws" + strings.TrimPrefix(tm.w.srv.URL, "http") + "/api/browsers/" + b.ID + "/tabs/" + tab.TargetID + "/view"
	conn, _, err := websocket.Dial(tm.w.ctx, url, &websocket.DialOptions{HTTPClient: &http.Client{Jar: tm.b.http.Jar},
		Subprotocols: []string{browsers.ViewProtocol, "csrf." + tm.b.csrf()}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	ended := make(chan error, 1)
	go func() {
		for {
			if _, _, err := conn.Read(tm.w.ctx); err != nil {
				ended <- err
				return
			}
		}
	}()
	select {
	case err := <-ended:
		t.Fatalf("ended while signed in: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := tm.w.db.DeleteUserSessions(tm.w.ctx, tm.userID(), ""); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the view goes on after signing out")
	}
	page := hub.PageOf(tab.TargetID)
	eventually(t, "the page to be let go", page.Closed)
}

// TestBrowserHelpBeforeTx: the hub is asked before the call's transaction, not from inside it.
func TestBrowserHelpBeforeTx(t *testing.T) {
	tm, hub := browserTeam(t)
	find, alone := hub.Default, make(chan bool, 1)
	hub.Default = func(ctx context.Context, sessionID string) (browsers.Browser, error) {
		free := false
		for deadline := time.Now().Add(2 * time.Second); !free && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			n := 1
			_ = store.QueryRow(ctx, tm.w.db.Pool, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND state = 'idle in transaction'`).Scan(&n)
			free = n == 0
		}
		select {
		case alone <- free:
		default:
		}
		return find(ctx, sessionID)
	}
	tm.dev.startCall("request_browser_help", `{"reason":"look"}`)
	if !<-alone {
		t.Fatal("a transaction was open while the hub was asked")
	}
	eventually(t, "the card", func() bool { return len(tm.openCards()) == 1 })
}

// TestSessionBrowser: a plain session's own browser is its default; it has one, and no project's.
func TestSessionBrowser(t *testing.T) {
	hub := &hubtest.Hub{}
	w := newWorldWith(t, nil, func(e *engine.Engine) { hub.DB, e.Tools.Browsers = e.Core.Pool, hub })
	b := w.signUp("solo@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	b.must(200, "GET", "/api/roles", nil, nil)
	n := w.connect(node.Token, nodetest.Options{})
	var created struct {
		ThreadID string `json:"thread_id"`
	}
	b.must(201, "POST", "/api/sessions", map[string]any{"message": "hi", "role": "dev", "node_id": node.Node.ID, "repos": []string{}}, &created)
	agent, _ := expectOpen(t, w, n, "lead-1")
	path := "/api/conversations/" + created.ThreadID + "/browsers"
	var list orchapi.ConversationBrowsers
	b.must(200, "GET", path, nil, &list)
	if list.Default != "session" || len(list.Browsers) != 0 {
		t.Fatalf("fresh session %+v", list)
	}
	var out protocol.UseBrowserResult
	_ = json.Unmarshal(*agent.mustCall("use_browser", map[string]string{"browser": "task"}).Structured, &out)
	if out.Kind != "session" {
		t.Fatalf("task in a session %+v", out)
	}
	if res := agent.call("use_browser", map[string]string{"browser": "project"}); res.Ok {
		t.Fatalf("project in a session %+v", res)
	}
	b.must(409, "POST", path, map[string]any{"kind": "task"}, nil)
	b.must(201, "POST", path, map[string]any{"kind": "incognito"}, nil)
	b.must(200, "GET", path, nil, &list)
	if len(list.Browsers) != 2 || list.Browsers[0].ID != out.BrowserID {
		t.Fatalf("session browsers %+v", list)
	}
}
