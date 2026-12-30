// Package hubtest is an in-memory browser hub and page for the tests of what uses them.
package hubtest

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/touwaeriol/agent-teams/server/internal/browserhub"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Hub is a browserhub.Browsers over the real tables: its browsers start at once, its tabs are map
// entries. Set the fields before use.
type Hub struct {
	DB   store.DB
	Down bool // no browser service
	Full bool // every slot is taken: Ensure queues
	// Default is what SessionBrowser finds for a session that chose none.
	Default func(ctx context.Context, sessionID string) (browsers.Browser, error)
	// External answers TestExternal.
	External func(address string) (string, error)
	// SignInErr is what SignedIn fails with.
	SignInErr error

	mu       sync.Mutex
	pages    map[string]map[string]browserhub.PageInfo
	attach   map[string]*Page
	uses     map[string]browsers.Browser
	tabs     map[string]browsers.Tab
	forgot   []string
	signedIn []string
	tabNo    int
}

var _ browserhub.Browsers = (*Hub)(nil)

// Available implements browserhub.Browsers.
func (h *Hub) Available(context.Context) bool { return !h.Down }

// Ensure implements browserhub.Browsers.
func (h *Hub) Ensure(ctx context.Context, b browsers.Browser) (browsers.Browser, error) {
	b.Phase = browsers.PhaseLive
	if h.Full {
		b.Phase = browsers.PhaseQueued
	}
	return b, browsers.SetPhase(ctx, h.DB, b.ID, b.Phase, "")
}

// Close implements browserhub.Browsers.
func (h *Hub) Close(ctx context.Context, b browsers.Browser) error {
	h.mu.Lock()
	delete(h.pages, b.ID)
	h.mu.Unlock()
	return browsers.Close(ctx, h.DB, b.UserID, b.ID)
}

// ForgetProfile implements browserhub.Browsers.
func (h *Hub) ForgetProfile(_ context.Context, _, projectID string) error {
	h.record("profile " + projectID)
	return nil
}

// ForgetSite implements browserhub.Browsers.
func (h *Hub) ForgetSite(_ context.Context, _, _, site string) error {
	h.record("site " + site)
	return nil
}

// ExternalChanged implements browserhub.Browsers.
func (h *Hub) ExternalChanged(_ context.Context, _, projectID string) {
	h.record("address of " + projectID)
}

func (h *Hub) record(what string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.forgot = append(h.forgot, what)
}

// Forgotten lists the ForgetProfile, ForgetSite and ExternalChanged calls.
func (h *Hub) Forgotten() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.forgot)
}

// TestExternal implements browserhub.Browsers.
func (h *Hub) TestExternal(_ context.Context, address string) (string, error) {
	return h.External(address)
}

// SessionBrowser implements browserhub.Browsers.
func (h *Hub) SessionBrowser(ctx context.Context, sessionID string) (browsers.Browser, error) {
	if b, ok := h.Used(sessionID); ok {
		return b, nil
	}
	if h.Default == nil {
		return browsers.Browser{}, browsers.ErrNotFound
	}
	return h.Default(ctx, sessionID)
}

// UseBrowser implements browserhub.Browsers.
func (h *Hub) UseBrowser(_ context.Context, sessionID string, b browsers.Browser) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.uses == nil {
		h.uses = map[string]browsers.Browser{}
	}
	h.uses[sessionID] = b
	return nil
}

// Used is the browser the session switched to.
func (h *Hub) Used(sessionID string) (browsers.Browser, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b, ok := h.uses[sessionID]
	return b, ok
}

// SessionTab implements browserhub.Browsers.
func (h *Hub) SessionTab(_ context.Context, sessionID string) (browsers.Tab, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.tabs[sessionID]
	if !ok {
		return browsers.Tab{}, browsers.ErrNotFound
	}
	return t, nil
}

// SignedIn implements browserhub.Browsers.
func (h *Hub) SignedIn(_ context.Context, browserID, targetID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.signedIn = append(h.signedIn, browserID+" "+targetID)
	return h.SignInErr
}

// SignIns lists the SignedIn calls, "browser tab" each.
func (h *Hub) SignIns() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.signedIn)
}

// Pages implements browserhub.Browsers.
func (h *Hub) Pages(_ context.Context, browserID string) (map[string]browserhub.PageInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return maps.Clone(h.pages[browserID]), nil
}

// OpenTab implements browserhub.Browsers.
func (h *Hub) OpenTab(ctx context.Context, t browsers.Tab, url string) (browsers.Tab, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tabNo++
	t.TargetID = fmt.Sprintf("T%d", h.tabNo)
	if err := browsers.AddTab(ctx, h.DB, t); err != nil {
		return t, err
	}
	if h.pages == nil {
		h.pages, h.tabs = map[string]map[string]browserhub.PageInfo{}, map[string]browsers.Tab{}
	}
	if h.pages[t.BrowserID] == nil {
		h.pages[t.BrowserID] = map[string]browserhub.PageInfo{}
	}
	h.pages[t.BrowserID][t.TargetID] = browserhub.PageInfo{URL: url, Title: "page " + t.TargetID, Busy: t.SessionID != nil}
	if t.SessionID != nil {
		h.tabs[*t.SessionID] = t
	}
	return t, nil
}

// CloseTab implements browserhub.Browsers.
func (h *Hub) CloseTab(ctx context.Context, browserID, targetID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.pages[browserID], targetID)
	return browsers.DropTab(ctx, h.DB, browserID, targetID)
}

// Attach implements browserhub.Browsers: every tab has one Page, see PageOf.
func (h *Hub) Attach(_ context.Context, browserID, targetID string) (browserhub.Page, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.pages[browserID][targetID]; !ok {
		return nil, browsers.ErrNotRunning
	}
	return h.page(targetID), nil
}

// PageOf is the Page Attach hands out for a tab.
func (h *Hub) PageOf(targetID string) *Page {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.page(targetID)
}

func (h *Hub) page(targetID string) *Page {
	if h.attach == nil {
		h.attach = map[string]*Page{}
	}
	if h.attach[targetID] == nil {
		h.attach[targetID] = NewPage()
	}
	return h.attach[targetID]
}

// Call is a command a Page got.
type Call struct {
	Method string
	Params string // JSON
	Typed  bool   // through Type
}

// Page is a browserhub.Page that records its calls and answers from Results.
type Page struct {
	mu      sync.Mutex
	results map[string]any
	calls   []Call
	closed  bool
	events  chan browserhub.Event
}

var _ browserhub.Page = (*Page)(nil)

// NewPage is a page with an empty tab's history.
func NewPage() *Page {
	return &Page{events: make(chan browserhub.Event), results: map[string]any{
		"Page.getNavigationHistory": map[string]any{"currentIndex": 0, "entries": []map[string]any{{"id": 1, "url": "about:blank", "title": ""}}}}}
}

// Answer sets what a method answers from now on.
func (p *Page) Answer(method string, result any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.results[method] = result
}

// Emit delivers an event; it returns once the view took it.
func (p *Page) Emit(method string, params any) {
	raw, _ := json.Marshal(params)
	p.events <- browserhub.Event{Method: method, Params: raw}
}

// Gone ends the events as a closed tab does.
func (p *Page) Gone() { close(p.events) }

// Calls returns the commands so far, all or those of the methods.
func (p *Page) Calls(methods ...string) []Call {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(p.calls), func(c Call) bool { return len(methods) > 0 && !slices.Contains(methods, c.Method) })
}

// Closed reports whether the view let go of the page.
func (p *Page) Closed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

func (p *Page) call(method string, params any, typed bool) any {
	raw, _ := json.Marshal(params)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, Call{Method: method, Params: string(raw), Typed: typed})
	return p.results[method]
}

// Call implements browserhub.Page.
func (p *Page) Call(_ context.Context, method string, params, out any) error {
	result := p.call(method, params, false)
	if out == nil || result == nil {
		return nil
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// Type implements browserhub.Page.
func (p *Page) Type(_ context.Context, method string, params any) error {
	p.call(method, params, true)
	return nil
}

// Events implements browserhub.Page.
func (p *Page) Events() <-chan browserhub.Event { return p.events }

// Close implements browserhub.Page.
func (p *Page) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
}
