// Package browserhub runs the employees' browsers (docs/v2/browser.md): it starts and queues the
// containers, holds one CDP connection of the platform's own per running browser, relays each
// session's CDP to its own tabs only, and carries localhost to the employee's node.
package browserhub

import (
	"context"
	"encoding/json"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// Browsers is what the REST layer, the tools and the live view use of the hub.
type Browsers interface {
	// Available reports whether this console has a browser service that answers (cached a few seconds).
	Available(ctx context.Context) bool
	// Ensure starts the browser unless it runs; with every slot taken it is left queued (no error).
	Ensure(ctx context.Context, b browsers.Browser) (browsers.Browser, error)
	// Close stops the container and closes the row; the project's profile stays.
	Close(ctx context.Context, b browsers.Browser) error
	// ForgetProfile stops the project's browser and removes its sign-ins.
	ForgetProfile(ctx context.Context, userID, projectID string) error
	// ForgetSite clears one host's cookies and storage in the project's browser, starting it if needed.
	ForgetSite(ctx context.Context, userID, projectID, site string) error
	// ExternalChanged lets go of the project's own browser when its address was changed or removed: the
	// next use starts where the settings say now.
	ExternalChanged(ctx context.Context, userID, projectID string)
	// TestExternal tries an external CDP address; product is what the browser calls itself.
	TestExternal(ctx context.Context, address string) (product string, err error)

	// SessionBrowser is the browser the session's commands go to now (creating the default one's row).
	SessionBrowser(ctx context.Context, sessionID string) (browsers.Browser, error)
	// UseBrowser points the session's next commands at another browser and drops its CDP connection.
	UseBrowser(ctx context.Context, sessionID string, b browsers.Browser) error
	// SessionTab is the tab the session worked in last; ErrNotFound when it has none.
	SessionTab(ctx context.Context, sessionID string) (browsers.Tab, error)
	// SignedIn records the host the tab is on as signed in to (the project's browser only; anything else: nothing).
	SignedIn(ctx context.Context, browserID, targetID string) error

	// Pages lists the running browser's tabs by target id (empty when it does not run).
	Pages(ctx context.Context, browserID string) (map[string]PageInfo, error)
	// OpenTab opens a tab for t's owner (t.TargetID is filled in) and records it.
	OpenTab(ctx context.Context, t browsers.Tab, url string) (browsers.Tab, error)
	CloseTab(ctx context.Context, browserID, targetID string) error
	// Attach opens a CDP session on a tab for the live view; Page.Close ends it.
	Attach(ctx context.Context, browserID, targetID string) (Page, error)
}

// PageInfo is a tab as the browser sees it now.
type PageInfo struct {
	Title, URL string
	Busy       bool // an employee's command was in flight in the last few seconds
}

// Page is a CDP session of the platform on one tab.
type Page interface {
	// Call sends a command and decodes its result into out (nil = ignored).
	Call(ctx context.Context, method string, params, out any) error
	// Type is Call for the user's keyboard input: it waits its turn while an employee's command is
	// in flight in the tab, at most a moment, so the two do not mix.
	Type(ctx context.Context, method string, params any) error
	// Events are the tab's CDP events; closed when the tab, the browser or the session ends.
	Events() <-chan Event
	Close()
}

// Event is a CDP event.
type Event struct {
	Method string
	Params json.RawMessage
}
