// Package browsers is the platform's side of the employees' browsers (docs/v2/browser.md): which
// browsers, tabs and signed-in sites exist and whose they are (at_browsers, at_browser_tabs,
// at_browser_sites), a project's browser settings, the browser service that runs the containers
// (Service) and the live view's wire format (view.go).
package browsers

import (
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Kind is who shares a browser and whether it remembers sign-ins.
type Kind string

// Browser kinds (at_browsers.kind).
const (
	KindProject   Kind = "project"   // one per project, shared by its tasks, keeps its profile
	KindTask      Kind = "task"      // of one task, forgotten when it closes; a task may have several
	KindSession   Kind = "session"   // one per plain session
	KindIncognito Kind = "incognito" // like task, always starts empty
)

// Phase is where a browser is in its life (at_browsers.phase).
type Phase string

// Browser phases. An idle one was closed for want of use and starts again on demand; a closed one
// (closed_at) is gone.
const (
	PhaseStarting Phase = "starting"
	PhaseQueued   Phase = "queued" // every slot is taken: starts when one is free
	PhaseLive     Phase = "live"
	PhaseIdle     Phase = "idle"
	PhaseFailed   Phase = "failed"
)

// What a help request asks for (at_questions.detail.browser.what).
const (
	HelpLogin   = "login"
	HelpCaptcha = "captcha"
	HelpConfirm = "confirm"
	HelpOther   = "other"
)

var (
	// ErrUnavailable: this installation has no browser service, or it does not answer.
	ErrUnavailable = msg.Err("浏览器服务没有启用，或暂时连不上")
	// ErrFull: every browser slot is taken.
	ErrFull = msg.Err("浏览器都在使用中，请稍后再试")
	// ErrDiskLow: the browsers' machine is short of disk space; nothing new starts until it has some again.
	ErrDiskLow = msg.Err("磁盘空间不足，稍后自动启动")
	// ErrShare: the user runs as many browsers as one user may.
	ErrShare = msg.Err("你同时运行的浏览器已到上限，关掉一个或等它闲置后会自动打开")
	// ErrNotRunning: the browser has no running container (queued, idle, failed or lost).
	ErrNotRunning = msg.Err("浏览器没有在运行")
	// ErrBadProxy: a proxy address that cannot be used; it never repeats the address.
	ErrBadProxy = msg.Err("代理地址不对：要写成 http、https、socks5 或 socks5h 开头的完整地址")
	// ErrNotFound: no such browser, tab or file, or not the caller's.
	ErrNotFound = store.ErrNotFound
	// ErrExists: the project or session already has its browser.
	ErrExists = store.ErrConflict
)

// BrowserSetup is what the user chose for a browser of their own. Zero values mean the default.
type BrowserSetup struct {
	Language string `json:"language,omitempty" maxLength:"35" doc:"BCP 47 tag such as ja-JP ('' = the service's default)"`
	Timezone string `json:"timezone,omitempty" maxLength:"64" doc:"IANA name such as Asia/Tokyo ('' = the service's default)"`
	Device   string `json:"device,omitempty" enum:"desktop,phone" doc:"phone: touch, a mobile user agent and layout (default desktop)"`
	Width    int    `json:"width,omitempty" minimum:"320" maximum:"3840" doc:"Page width in CSS pixels (default by device)"`
	Height   int    `json:"height,omitempty" minimum:"320" maximum:"2160" doc:"Page height in CSS pixels (default by device)"`
	Proxy    string `json:"proxy,omitempty" maxLength:"500" doc:"http, https, socks5 or socks5h URL, used as written. A password in it is stored sealed and never returned"`
}

// Browser is a row of at_browsers.
type Browser struct {
	ID        string
	UserID    string
	ProjectID string
	// ThreadID and ConversationID are nil for the project's browser.
	ThreadID       *string
	ConversationID *string
	Kind           Kind
	Name           string
	Phase          Phase
	Error          string
	Setup          BrowserSetup // Proxy without its password; ProxyURL opens the whole address
	External       bool         // the project's own CDP address instead of a container
	LastUsedAt     time.Time
	CreatedAt      time.Time
	ClosedAt       *time.Time

	proxySealed []byte
}

// Tab is a row of at_browser_tabs: whose a browser tab is.
type Tab struct {
	BrowserID string
	TargetID  string
	// SessionID is nil for a tab the user opened.
	SessionID      *string
	ConversationID string
	OwnerLabel     string // who the views name: lead, a2, dev-1…; '' = the user
	CreatedAt      time.Time
}

// BrowserSite is a host the project's browser is signed in to.
type BrowserSite struct {
	Site       string    `json:"site"`
	SignedInAt time.Time `json:"signed_in_at"`
}

// Settings are a project's browser settings.
type Settings struct {
	Default    Kind       // KindProject or KindTask: what a new task's employees use
	ExternalAt *time.Time // when the external browser's address was saved; nil = none
}

// HelpRequest is detail.browser of the question request_browser_help asks.
type HelpRequest struct {
	BrowserID string `json:"browser_id"`
	TargetID  string `json:"target_id"`
	What      string `json:"what" enum:"login,captcha,confirm,other"`
}
