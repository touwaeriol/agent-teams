package orchapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"golang.org/x/text/language"

	"github.com/touwaeriol/agent-teams/server/internal/browserhub"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browserview"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/httpapi"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The handlers of browsers.go. Each checks whose the thing is first, then that there is a browser
// service at all.

var (
	noBrowser = msg.K("没有这个浏览器")
	noTab     = msg.K("没有这个标签页")
)

// browserHub is the running browser service, or 503 browser_unavailable.
func (a *API) browserHub(ctx context.Context) (browserhub.Browsers, error) {
	if h := a.e.Tools.Browsers; h != nil && h.Available(ctx) {
		return h, nil
	}
	return nil, fail(browsers.ErrUnavailable, "")
}

// browserFail is fail for this file.
func browserFail(err error, notFound string) error {
	switch {
	case errors.Is(err, credvault.ErrNoKey):
		return httpapi.Fail(http.StatusServiceUnavailable, "no_secret_key", "服务没有配置 AGENT_TEAMS_SECRET_KEYS，不能保存带密码的地址")
	case errors.Is(err, browsers.ErrExists):
		return httpapi.Fail(http.StatusConflict, "conflict", "这个会话已经有自己的浏览器了")
	}
	return fail(err, notFound)
}

// browserPlace loads one of the caller's conversations as a browser's owner.
func (a *API) browserPlace(ctx context.Context, cid string) (browsers.Place, error) {
	u, c, err := a.conversation(ctx, cid)
	if err != nil {
		return browsers.Place{}, err
	}
	if c.ProjectID == nil {
		return browsers.Place{}, fail(core.ErrNotFound, "没有这个对话")
	}
	p, err := a.e.Store.ProjectOf(ctx, u.ID, *c.ProjectID)
	if err != nil {
		return browsers.Place{}, fail(err, "没有这个项目")
	}
	place := browsers.Place{UserID: u.ID, ProjectID: p.ID, ConversationID: c.ID, Session: p.Kind == "session"}
	if c.Kind == "thread" {
		place.ThreadID = &c.ID // a thread's conversation has its id
	}
	return place, nil
}

// userBrowser loads one of the caller's browsers and the running service.
func (a *API) userBrowser(ctx context.Context, id string) (browsers.Browser, browserhub.Browsers, error) {
	u, err := a.user(ctx)
	if err != nil {
		return browsers.Browser{}, nil, err
	}
	b, err := browsers.Get(ctx, a.e.Core.Pool, u.ID, id)
	if err != nil {
		return b, nil, browserFail(err, noBrowser)
	}
	hub, err := a.browserHub(ctx)
	return b, hub, err
}

// browserChanged tells the project's pages; the change is made already, so a failure is only logged.
func (a *API) browserChanged(ctx context.Context, projectID, browserID, conversationID string) {
	err := a.e.Core.InTx(ctx, func(tx *core.Tx) error { return tx.EmitBrowser(ctx, projectID, browserID, conversationID) })
	if err != nil {
		a.e.Logger().Warn("browser event", "project_id", projectID, "err", err)
	}
}

func (a *API) listBrowsers(ctx context.Context, in *cidInput) (*conversationBrowsersOutput, error) {
	place, err := a.browserPlace(ctx, in.CID)
	if err != nil {
		return nil, err
	}
	hub, err := a.browserHub(ctx)
	if err != nil {
		return nil, err
	}
	out := &conversationBrowsersOutput{}
	if out.Body.Default, err = a.defaultBrowser(ctx, place); err != nil {
		return nil, err
	}
	list, err := browsers.OfConversation(ctx, a.e.Core.Pool, place.UserID, place.ConversationID)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(list, func(x, y browsers.Browser) int { return projectLast(x) - projectLast(y) })
	tabs, err := a.browserTabs(ctx, hub, place, list)
	if err != nil {
		return nil, err
	}
	out.Body.Browsers = make([]BrowserView, 0, len(list))
	for _, b := range list {
		out.Body.Browsers = append(out.Body.Browsers, browserViewOf(b, tabs[b.ID]))
	}
	return out, nil
}

// defaultBrowser is what the place's employees use unless they switch. Where that can be the
// project's, its row is made, so that the user can open it before any employee did.
func (a *API) defaultBrowser(ctx context.Context, place browsers.Place) (browsers.Kind, error) {
	if place.Session {
		return browsers.KindSession, nil
	}
	if _, err := browsers.ProjectBrowser(ctx, a.e.Core.Pool, place.UserID, place.ProjectID); err != nil {
		return "", err
	}
	s, err := browsers.SettingsOf(ctx, a.e.Core.Pool, place.UserID, place.ProjectID)
	return s.Default, err
}

func projectLast(b browsers.Browser) int {
	if b.Kind == browsers.KindProject {
		return 0
	}
	return 1
}

func browserViewOf(b browsers.Browser, tabs []BrowserTabView) BrowserView {
	if tabs == nil {
		tabs = []BrowserTabView{}
	}
	return BrowserView{ID: b.ID, Kind: b.Kind, ConversationID: b.ConversationID, Name: b.Name, Phase: b.Phase, Error: b.Error, Setup: b.Setup,
		External: b.External, LastUsedAt: b.LastUsedAt, CreatedAt: b.CreatedAt, Tabs: tabs}
}

// browserTabs are the place's open tabs by browser. A recorded tab the browser does not show is gone
// or not there yet, and left out.
func (a *API) browserTabs(ctx context.Context, hub browserhub.Browsers, place browsers.Place, list []browsers.Browser) (map[string][]BrowserTabView, error) {
	tabs, err := browsers.TabsOfConversation(ctx, a.e.Core.Pool, place.UserID, place.ConversationID)
	if err != nil || len(tabs) == 0 {
		return nil, err
	}
	pages := map[string]map[string]browserhub.PageInfo{}
	for _, b := range list {
		if b.Phase != browsers.PhaseLive {
			continue
		}
		if pages[b.ID], err = hub.Pages(ctx, b.ID); err != nil && !errors.Is(err, browsers.ErrNotRunning) {
			return nil, browserFail(err, noBrowser)
		}
	}
	owners, err := a.tabOwners(ctx, tabs)
	if err != nil {
		return nil, err
	}
	asking, err := a.tabsAsking(ctx, place.ConversationID)
	if err != nil {
		return nil, err
	}
	out := map[string][]BrowserTabView{}
	for _, t := range tabs {
		page, open := pages[t.BrowserID][t.TargetID]
		if !open {
			continue
		}
		v := tabViewOf(t, page)
		v.Asking = asking[[2]string{t.BrowserID, t.TargetID}]
		if t.SessionID != nil {
			v.RoleTitle, v.Doing = owners[*t.SessionID].RoleTitle, owners[*t.SessionID].Doing
		}
		out[t.BrowserID] = append(out[t.BrowserID], v)
	}
	return out, nil
}

func tabViewOf(t browsers.Tab, page browserhub.PageInfo) BrowserTabView {
	return BrowserTabView{ID: t.TargetID, Title: page.Title, URL: browsers.ShownURL(page.URL), Who: t.OwnerLabel, Busy: page.Busy}
}

type tabOwner struct{ SessionID, RoleTitle, Doing string }

// tabOwners tells by session who the employees are: their role, and what they say they are doing (a
// run's progress or title, an employee's status bubble).
func (a *API) tabOwners(ctx context.Context, tabs []browsers.Tab) (map[string]tabOwner, error) {
	ids := []string{}
	for _, t := range tabs {
		if t.SessionID != nil && !slices.Contains(ids, *t.SessionID) {
			ids = append(ids, *t.SessionID)
		}
	}
	var rows []tabOwner
	err := store.Raw(ctx, a.e.Core.Pool, `SELECT s.id AS session_id,
			COALESCE(NULLIF(r.spec->'role'->>'title', ''), NULLIF(e.spec->>'title', ''), r.def_name, e.role, '') AS role_title,
			COALESCE(NULLIF(r.progress, ''), NULLIF(r.title, ''), CASE WHEN st.bubble_until IS NULL OR st.bubble_until > now() THEN st.bubble END, '') AS doing
		FROM at_agent_sessions s LEFT JOIN at_agent_runs r ON r.id = s.run_id LEFT JOIN at_employees e ON e.id = s.employee_id
		LEFT JOIN at_employee_status st ON st.employee_id = s.employee_id WHERE s.id = ANY($1)`, store.TextArray(ids)).Scan(&rows).Error
	out := map[string]tabOwner{}
	for _, r := range rows {
		out[r.SessionID] = r
	}
	return out, err
}

// tabsAsking are the conversation's open requests for help by browser and tab.
func (a *API) tabsAsking(ctx context.Context, conversationID string) (map[[2]string]*BrowserAskingView, error) {
	open, err := core.ConversationQuestions(ctx, a.e.Core.Pool, conversationID, "open")
	out := map[[2]string]*BrowserAskingView{}
	for _, q := range open {
		if h := core.BrowserHelp(q); h != nil {
			out[[2]string{h.BrowserID, h.TargetID}] = &BrowserAskingView{QuestionID: q.ID, What: h.What, Reason: q.Text}
		}
	}
	return out, err
}

func (a *API) createBrowser(ctx context.Context, in *createBrowserInput) (*browserOutput, error) {
	place, err := a.browserPlace(ctx, in.CID)
	if err != nil {
		return nil, err
	}
	hub, err := a.browserHub(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkSetup(in.Body.Setup); err != nil {
		return nil, err
	}
	b := place.New(in.Body.Kind)
	b.Name, b.Setup = strings.TrimSpace(in.Body.Name), in.Body.Setup
	if b, err = browsers.Create(ctx, a.e.Core.Pool, a.e.Orch.Vault, b); err != nil {
		return nil, browserFail(err, "")
	}
	started, err := hub.Ensure(ctx, b)
	if err != nil { // the user sees the error instead of a browser they did not get
		if cerr := browsers.Close(context.WithoutCancel(ctx), a.e.Core.Pool, b.UserID, b.ID); cerr != nil {
			a.e.Logger().Warn("drop a browser that did not start", "browser_id", b.ID, "err", cerr)
		}
		return nil, browserFail(err, noBrowser)
	}
	a.browserChanged(ctx, b.ProjectID, b.ID, place.ConversationID)
	return &browserOutput{Body: browserViewOf(started, nil)}, nil
}

// checkSetup refuses a language or time zone no browser knows; the proxy is checked where it is sealed.
func checkSetup(s browsers.BrowserSetup) error {
	if s.Language != "" {
		if _, err := language.Parse(s.Language); err != nil {
			return httpapi.Invalid("setup.language", "没有这种语言")
		}
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil || s.Timezone == "Local" {
		return httpapi.Invalid("setup.timezone", "没有这个时区")
	}
	return nil
}

func (a *API) openBrowser(ctx context.Context, in *browserIDInput) (*browserOutput, error) {
	b, hub, err := a.userBrowser(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if b, err = hub.Ensure(ctx, b); err != nil {
		return nil, browserFail(err, noBrowser)
	}
	a.browserChanged(ctx, b.ProjectID, b.ID, "")
	return &browserOutput{Body: browserViewOf(b, nil)}, nil
}

func (a *API) closeBrowser(ctx context.Context, in *browserIDInput) (*struct{}, error) {
	b, hub, err := a.userBrowser(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if err := hub.Close(ctx, b); err != nil {
		return nil, browserFail(err, noBrowser)
	}
	a.browserChanged(ctx, b.ProjectID, b.ID, "")
	return nil, nil
}

func (a *API) createBrowserTab(ctx context.Context, in *createBrowserTabInput) (*browserTabOutput, error) {
	b, hub, err := a.userBrowser(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	place, err := a.browserPlace(ctx, in.Body.ConversationID)
	if err != nil {
		return nil, err
	}
	if !place.May(b) {
		return nil, fail(browsers.ErrNotFound, noBrowser)
	}
	address := in.Body.URL
	if address == "" {
		address = "about:blank"
	}
	if err := browsers.CheckPageURL(address); err != nil {
		return nil, fail(err, "")
	}
	t, err := hub.OpenTab(ctx, browsers.Tab{BrowserID: b.ID, ConversationID: place.ConversationID}, address)
	if err != nil {
		return nil, browserFail(err, noBrowser)
	}
	a.browserChanged(ctx, b.ProjectID, b.ID, place.ConversationID)
	return &browserTabOutput{Body: tabViewOf(t, browserhub.PageInfo{URL: address})}, nil
}

func (a *API) closeBrowserTab(ctx context.Context, in *browserTabInput) (*struct{}, error) {
	b, hub, err := a.userBrowser(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	t, err := browsers.GetTab(ctx, a.e.Core.Pool, b.UserID, b.ID, in.Tab)
	if err != nil {
		return nil, browserFail(err, noTab)
	}
	if err := hub.CloseTab(ctx, b.ID, t.TargetID); err != nil {
		return nil, browserFail(err, noTab)
	}
	a.browserChanged(ctx, b.ProjectID, b.ID, t.ConversationID)
	return nil, nil
}

// viewBrowserTab is the live view (browserview). What goes wrong after the upgrade is told in the
// view's own words: a page cannot read the status of a WebSocket that was refused.
func (a *API) viewBrowserTab(c *gin.Context) {
	ctx := c.Request.Context()
	accept, err := httpapi.SocketAccess(c.Request, browsers.ViewProtocol)
	if err != nil {
		httpapi.WriteError(c.Writer, err)
		return
	}
	b, hub, err := a.userBrowser(ctx, c.Param("id"))
	if err != nil {
		httpapi.WriteError(c.Writer, err)
		return
	}
	t, err := browsers.GetTab(ctx, a.e.Core.Pool, b.UserID, b.ID, c.Param("tab"))
	if err != nil {
		httpapi.WriteError(c.Writer, browserFail(err, noTab))
		return
	}
	conn, err := websocket.Accept(c.Writer, c.Request, accept)
	if err != nil {
		return // Accept answered (bad origin, not a WebSocket request)
	}
	if conn.Subprotocol() != browsers.ViewProtocol {
		_ = conn.Close(websocket.StatusPolicyViolation, "subprotocol")
		return
	}
	o := browserview.Options{Log: a.e.Logger(), TargetID: t.TargetID, OwnTab: t.SessionID == nil,
		Allowed: func(ctx context.Context) bool { return httpapi.StillSignedIn(ctx, a.e.Store) },
		Used:    func(ctx context.Context) { _ = browsers.Touch(ctx, a.e.Core.Pool, b.ID) },
		Closed:  func(ctx context.Context) string { return a.whyClosed(ctx, b) }}
	page, err := hub.Attach(ctx, b.ID, t.TargetID)
	if err != nil {
		browserview.Refuse(ctx, conn, o.Closed(ctx))
		return
	}
	browserview.Serve(ctx, conn, page, o)
}

// whyClosed tells a closed tab from a browser that stopped under it.
func (a *API) whyClosed(ctx context.Context, b browsers.Browser) string {
	if now, err := browsers.Get(ctx, a.e.Core.Pool, b.UserID, b.ID); err == nil && now.Phase == browsers.PhaseLive {
		return browsers.ClosedTab
	}
	return browsers.ClosedBrowser
}

// browserProject loads one of the caller's projects for its browser settings.
func (a *API) browserProject(ctx context.Context, pid string) (store.Project, browserhub.Browsers, error) {
	_, p, err := a.project(ctx, pid)
	if err != nil {
		return p, nil, err
	}
	hub, err := a.browserHub(ctx)
	return p, hub, err
}

func (a *API) projectBrowser(ctx context.Context, in *pidInput) (*projectBrowserOutput, error) {
	p, _, err := a.browserProject(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	return a.projectBrowserView(ctx, p)
}

func (a *API) projectBrowserView(ctx context.Context, p store.Project) (*projectBrowserOutput, error) {
	s, err := browsers.SettingsOf(ctx, a.e.Core.Pool, p.UserID, p.ID)
	if err != nil {
		return nil, fail(err, "没有这个项目")
	}
	sites, err := browsers.Sites(ctx, a.e.Core.Pool, p.UserID, p.ID)
	if err != nil {
		return nil, err
	}
	if sites == nil {
		sites = []browsers.BrowserSite{}
	}
	return &projectBrowserOutput{Body: ProjectBrowserView{Default: s.Default, ExternalSaved: s.ExternalAt != nil, ExternalSavedAt: s.ExternalAt, Sites: sites}}, nil
}

func (a *API) saveProjectBrowser(ctx context.Context, in *saveProjectBrowserInput) (*projectBrowserOutput, error) {
	p, hub, err := a.browserProject(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	err = a.e.Core.InTx(ctx, func(tx *core.Tx) error {
		if d := in.Body.Default; d != nil {
			if err := browsers.SetDefault(ctx, tx, p.UserID, p.ID, *d); err != nil {
				return err
			}
		}
		if ext := in.Body.ExternalURL; ext != nil {
			if err := browsers.SaveExternal(ctx, tx, a.e.Orch.Vault, p.UserID, p.ID, strings.TrimSpace(*ext)); err != nil {
				return err
			}
		}
		return tx.EmitBrowser(ctx, p.ID, "", "")
	})
	if err != nil {
		return nil, browserFail(err, "没有这个项目")
	}
	if in.Body.ExternalURL != nil {
		go hub.ExternalChanged(context.WithoutCancel(ctx), p.UserID, p.ID)
	}
	httpapi.Audit(ctx, a.e.Store, a.e.Logger(), p.UserID, "browser_settings", "project", p.ID,
		map[string]any{"default": in.Body.Default, "external_changed": in.Body.ExternalURL != nil})
	return a.projectBrowserView(ctx, p)
}

func (a *API) testProjectBrowser(ctx context.Context, in *testProjectBrowserInput) (*browserTestOutput, error) {
	p, hub, err := a.browserProject(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	address := strings.TrimSpace(in.Body.ExternalURL)
	if address == "" {
		if address, err = browsers.External(ctx, a.e.Core.Pool, a.e.Orch.Vault, p.UserID, p.ID); err != nil {
			return nil, browserFail(err, "没有这个项目")
		}
	}
	if !browsers.ValidExternal(address) {
		return nil, httpapi.InvalidMsg("external_url", msg.Of(browsers.ErrBadExternal))
	}
	product, err := hub.TestExternal(ctx, address)
	if err != nil {
		return &browserTestOutput{Body: BrowserTestResult{Error: externalProblem(err, address)}}, nil
	}
	return &browserTestOutput{Body: BrowserTestResult{OK: true, Browser: product}}, nil
}

// externalProblem says why an address did not work, never with the address in it: it may carry a
// secret, and errors of the network layer quote it.
func externalProblem(err error, address string) string {
	var known *msg.Error
	if u, perr := url.Parse(address); perr == nil && errors.As(err, &known) && !strings.Contains(known.Error(), u.Host) {
		return known.Error()
	}
	return msg.T("连不上这个浏览器，请检查地址和网络").String()
}

func (a *API) forgetBrowserSite(ctx context.Context, in *browserSiteInput) (*struct{}, error) {
	p, hub, err := a.browserProject(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	sites, err := browsers.Sites(ctx, a.e.Core.Pool, p.UserID, p.ID)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(sites, func(s browsers.BrowserSite) bool { return s.Site == in.Site }) {
		return nil, fail(browsers.ErrNotFound, "没有登录这个网站")
	}
	if err := hub.ForgetSite(ctx, p.UserID, p.ID, in.Site); err != nil {
		return nil, browserFail(err, noBrowser)
	}
	if err := browsers.ForgetSite(ctx, a.e.Core.Pool, p.UserID, p.ID, in.Site); err != nil && !errors.Is(err, browsers.ErrNotFound) {
		return nil, err
	}
	a.browserChanged(ctx, p.ID, "", "")
	return nil, nil
}

func (a *API) forgetBrowserSites(ctx context.Context, in *pidInput) (*struct{}, error) {
	p, hub, err := a.browserProject(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	if err := hub.ForgetProfile(ctx, p.UserID, p.ID); err != nil {
		return nil, browserFail(err, noBrowser)
	}
	if err := browsers.ForgetSites(ctx, a.e.Core.Pool, p.UserID, p.ID); err != nil {
		return nil, err
	}
	a.browserChanged(ctx, p.ID, "", "")
	return nil, nil
}
