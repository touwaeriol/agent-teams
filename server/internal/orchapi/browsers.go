package orchapi

import (
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/gin-gonic/gin"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/httpapi"
)

// The employees' browsers (docs/v2/browser.md §6): what a conversation's page shows and does, the
// live view, a project's settings, and the daemon's routes. Without a browser service every one of
// them answers 503 browser_unavailable.

// BrowserView is a browser a conversation can use, with the conversation's tabs in it.
type BrowserView struct {
	ID             string                `json:"id"`
	Kind           browsers.Kind         `json:"kind" enum:"project,task,session,incognito"`
	ConversationID *string               `json:"conversation_id" doc:"null: the project's, shared by its tasks"`
	Name           string                `json:"name" doc:"'' = named after its kind"`
	Phase          browsers.Phase        `json:"phase" enum:"starting,queued,live,idle,failed" doc:"idle: closed for want of use, POST .../open starts it again"`
	Error          string                `json:"error" doc:"Why it failed ('' = it did not)"`
	Setup          browsers.BrowserSetup `json:"setup" doc:"A proxy comes without its password"`
	External       bool                  `json:"external" doc:"The project's own browser, not one of the platform's"`
	LastUsedAt     time.Time             `json:"last_used_at"`
	CreatedAt      time.Time             `json:"created_at"`
	Tabs           []BrowserTabView      `json:"tabs" doc:"This conversation's only: other tasks' tabs in the project's browser are left out"`
}

// BrowserTabView is a tab.
type BrowserTabView struct {
	ID        string             `json:"id"`
	Title     string             `json:"title"`
	URL       string             `json:"url"`
	Who       string             `json:"who" doc:"The employee whose tab it is (lead, a2, dev-1…); '' = the user's"`
	RoleTitle string             `json:"role_title" doc:"The employee's role ('' = the user's tab)"`
	Doing     string             `json:"doing" doc:"What the employee is doing, one line ('' = unknown)"`
	Busy      bool               `json:"busy" doc:"The employee is working in it now"`
	Asking    *BrowserAskingView `json:"asking" doc:"The open request for the user's help in this tab"`
}

// TransformSchema marks asking nullable.
func (BrowserTabView) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	return nullableRef(s, "asking")
}

// BrowserAskingView is an open request_browser_help; it is answered as the question it is.
type BrowserAskingView struct {
	QuestionID string `json:"question_id"`
	What       string `json:"what" enum:"login,captcha,confirm,other"`
	Reason     string `json:"reason"`
}

// ConversationBrowsers is what a conversation's browser window shows.
type ConversationBrowsers struct {
	Default  browsers.Kind `json:"default" enum:"project,task,session" doc:"What its employees use unless they switch"`
	Browsers []BrowserView `json:"browsers" doc:"The project's first, then the conversation's own by age"`
}

type conversationBrowsersOutput struct{ Body ConversationBrowsers }

type browserOutput struct{ Body BrowserView }

type browserTabOutput struct{ Body BrowserTabView }

type createBrowserInput struct {
	CID  string `path:"cid" maxLength:"64"`
	Body struct {
		Kind  browsers.Kind         `json:"kind" enum:"task,incognito"`
		Name  string                `json:"name,omitempty" maxLength:"40"`
		Setup browsers.BrowserSetup `json:"setup,omitempty"`
	}
}

type browserIDInput struct {
	ID string `path:"id" maxLength:"64"`
}

type createBrowserTabInput struct {
	ID   string `path:"id" maxLength:"64"`
	Body struct {
		ConversationID string `json:"conversation_id" maxLength:"64" doc:"Whose page opens it: the project's browser is shared by many"`
		URL            string `json:"url,omitempty" maxLength:"4096" doc:"http or https ('' = an empty tab)"`
	}
}

type browserTabInput struct {
	ID  string `path:"id" maxLength:"64"`
	Tab string `path:"tab" maxLength:"64"`
}

// ProjectBrowserView is a project's browser settings.
type ProjectBrowserView struct {
	Default         browsers.Kind          `json:"default" enum:"project,task" doc:"What a new task's employees use"`
	ExternalSaved   bool                   `json:"external_saved" doc:"The project uses its own browser; its address is never returned"`
	ExternalSavedAt *time.Time             `json:"external_saved_at"`
	Sites           []browsers.BrowserSite `json:"sites" doc:"Hosts the project's browser is signed in to"`
}

type projectBrowserOutput struct{ Body ProjectBrowserView }

type saveProjectBrowserInput struct {
	PID  string `path:"pid" maxLength:"64"`
	Body struct {
		Default     *browsers.Kind `json:"default,omitempty" enum:"project,task" doc:"Absent = unchanged"`
		ExternalURL *string        `json:"external_url,omitempty" maxLength:"2048" doc:"CDP address (ws, wss, http, https), stored sealed; '' removes it, absent = unchanged"`
	}
}

type testProjectBrowserInput struct {
	PID  string `path:"pid" maxLength:"64"`
	Body struct {
		ExternalURL string `json:"external_url,omitempty" maxLength:"2048" doc:"The address to try ('' = the saved one)"`
	}
}

// BrowserTestResult is whether an address leads to a browser.
type BrowserTestResult struct {
	OK      bool   `json:"ok"`
	Browser string `json:"browser" doc:"Its product and version ('' = not reached)"`
	Error   string `json:"error" doc:"Why not ('' = ok); never repeats the address"`
}

type browserTestOutput struct{ Body BrowserTestResult }

type browserSiteInput struct {
	PID  string `path:"pid" maxLength:"64"`
	Site string `path:"site" maxLength:"255"`
}

func (a *API) registerBrowsers(api huma.API, r gin.IRoutes) {
	t := "browsers"
	gone := status(http.StatusNoContent)
	huma.Register(api, op("conversation-browsers", "GET", "/api/conversations/{cid}/browsers", t,
		summary("The browsers a conversation can use, with its tabs (503 browser_unavailable: this console has none)")), a.listBrowsers)
	huma.Register(api, op("create-browser", "POST", "/api/conversations/{cid}/browsers", t, status(http.StatusCreated),
		summary("A separate or incognito browser for the conversation; phase queued when every slot is taken")), a.createBrowser)
	huma.Register(api, op("open-browser", "POST", "/api/browsers/{id}/open", t,
		summary("Start an idle or failed browser again (one that runs: nothing)")), a.openBrowser)
	huma.Register(api, op("close-browser", "DELETE", "/api/browsers/{id}", t, gone,
		summary("Close a browser and its tabs; only the project's keeps its sign-ins")), a.closeBrowser)
	huma.Register(api, op("create-browser-tab", "POST", "/api/browsers/{id}/tabs", t, status(http.StatusCreated),
		summary("Open a tab of the user's own (409 browser_not_running)")), a.createBrowserTab)
	huma.Register(api, op("close-browser-tab", "DELETE", "/api/browsers/{id}/tabs/{tab}", t, gone,
		summary("Close a tab")), a.closeBrowserTab)
	httpapi.Socket(r, "/api/browsers/:id/tabs/:tab/view", a.viewBrowserTab) // WebSocket, browsers/view.go

	huma.Register(api, op("project-browser", "GET", "/api/projects/{pid}/browser", t,
		summary("The project's browser settings")), a.projectBrowser)
	huma.Register(api, op("save-project-browser", "PUT", "/api/projects/{pid}/browser", t,
		summary("Change the project's browser settings; running browsers keep theirs")), a.saveProjectBrowser)
	huma.Register(api, op("test-project-browser", "POST", "/api/projects/{pid}/browser/test", t,
		summary("Try the address of the project's own browser")), a.testProjectBrowser)
	huma.Register(api, op("forget-browser-site", "DELETE", "/api/projects/{pid}/browser/sites/{site}", t, gone,
		summary("Sign the project's browser out of a host")), a.forgetBrowserSite)
	huma.Register(api, op("forget-browser-sites", "DELETE", "/api/projects/{pid}/browser/sites", t, gone,
		summary("Sign the project's browser out everywhere")), a.forgetBrowserSites)

	// The daemon's (docs/v2/browser.md §5): the first with the node token, the others with the session key.
	r.POST("/nodes/browser/keys", notYetRaw)
	r.GET("/nodes/browser/cdp", notYetRaw)
	r.GET("/nodes/browser/streams/:id", notYetRaw)
	r.POST("/nodes/browser/files", notYetRaw)
	r.GET("/nodes/browser/files/:guid", notYetRaw)
}

// notYetRaw stands in for the daemon's handlers until they exist (#191).
func notYetRaw(c *gin.Context) { c.String(http.StatusNotImplemented, "not implemented") }
