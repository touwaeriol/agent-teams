package browserhub

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

var (
	// ErrNoLocal: localhost in a tab that belongs to no single node.
	ErrNoLocal = msg.Err("不知道 localhost 是哪台机器：请在员工打开的标签页里访问")
)

// page is a view's CDP session on a tab.
type page struct {
	live    *live
	target  string
	session string
	typing  sync.Mutex // keeps what the user types in order

	mu     sync.Mutex
	ended  bool
	events chan Event
}

var _ Page = (*page)(nil)

// Pages implements Browsers.
func (h *Hub) Pages(ctx context.Context, browserID string) (map[string]PageInfo, error) {
	out := map[string]PageInfo{}
	l := h.running(browserID)
	if l == nil {
		return out, nil
	}
	l.readTitles(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()
	for id, t := range l.tabs {
		if t.owned {
			out[id] = PageInfo{Title: t.info.Title, URL: t.info.URL, Busy: t.commands > 0 || time.Since(t.lastUse) < busyFor}
		}
	}
	return out, nil
}

// readTitles asks for the pages' titles: Chrome announces an address that changed, not a title. Without an
// answer the last ones stay.
func (l *live) readTitles(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, titlesWait)
	defer cancel()
	var out struct{ TargetInfos []targetInfo }
	if l.cdp.call(ctx, "", "Target.getTargets", nil, &out) != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, i := range out.TargetInfos {
		if t := l.tabs[i.TargetID]; t != nil {
			t.info.Title = i.Title
		}
	}
}

// pageAddress checks an address a user sends a tab to and names the node when it is localhost.
func (l *live) pageAddress(ctx context.Context, owner browsers.Tab, url string) (string, error) {
	u, err := checkURL(url)
	if err != nil {
		return "", browsers.ErrBadURL
	}
	if !bareLocal(u.Hostname()) || l.b.External {
		return url, nil
	}
	label := l.labelFor(ctx, owner)
	if label == "" {
		return "", ErrNoLocal
	}
	return withLabel(url, label), nil
}

// OpenTab implements Browsers.
func (h *Hub) OpenTab(ctx context.Context, t browsers.Tab, url string) (browsers.Tab, error) {
	l := h.running(t.BrowserID)
	if l == nil {
		return t, browsers.ErrNotRunning
	}
	if url == "" {
		url = "about:blank"
	}
	url, err := l.pageAddress(ctx, t, url)
	if err != nil {
		return t, err
	}
	var out struct{ TargetID string }
	if err := l.cdp.call(ctx, "", "Target.createTarget", map[string]any{"url": url}, &out); err != nil {
		return t, gone(err)
	}
	l.touch()
	t.TargetID = out.TargetID
	if err := browsers.AddTab(ctx, h.Store.Pool, t); err != nil { // the caller reads it back at once
		return t, err
	}
	l.claim(t.TargetID, t)
	return t, nil
}

func gone(err error) error {
	if errors.Is(err, errGone) {
		return browsers.ErrNotRunning
	}
	return err
}

// CloseTab implements Browsers.
func (h *Hub) CloseTab(ctx context.Context, browserID, targetID string) error {
	l := h.running(browserID)
	if l == nil {
		return browsers.ErrNotRunning
	}
	if _, ok := l.ownerOf(targetID); !ok {
		return browsers.ErrNotFound
	}
	if err := l.cdp.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": targetID}, nil); err != nil {
		return gone(err)
	}
	l.await(ctx, ownerWait, func() bool { return l.tabs[targetID] == nil })
	return nil
}

// Attach implements Browsers.
func (h *Hub) Attach(ctx context.Context, browserID, targetID string) (Page, error) {
	l := h.running(browserID)
	if l == nil {
		return nil, browsers.ErrNotRunning
	}
	if _, ok := l.ownerOf(targetID); !ok {
		return nil, browsers.ErrNotFound
	}
	// The platform's own session comes first, so that attached can tell the two apart.
	l.await(ctx, ownerWait, func() bool { t := l.tabs[targetID]; return t == nil || t.session != "" })
	l.mu.Lock()
	l.attaching[targetID]++
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.attaching[targetID]--; l.attaching[targetID] == 0 {
			delete(l.attaching, targetID)
		}
	}()
	var out struct{ SessionID string }
	err := l.cdp.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": targetID, "flatten": true}, &out)
	if err != nil {
		return nil, gone(err)
	}
	return l.view(targetID, out.SessionID)
}

// view registers the page of a CDP session on a tab.
func (l *live) view(targetID, session string) (Page, error) {
	p := &page{live: l, target: targetID, session: session, events: make(chan Event, pageEvents)}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tabs[targetID] == nil {
		return nil, browsers.ErrNotFound
	}
	select {
	case <-l.done(): // over has been here: nobody would end the page
		return nil, browsers.ErrNotRunning
	default:
	}
	l.pages[p.session] = p
	l.used = time.Now()
	return p, nil
}

func (p *page) Events() <-chan Event { return p.events }

// hear hands an event on; a view that does not keep up loses some rather than hold up the browser.
func (p *page) hear(m message) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ended {
		return
	}
	select {
	case p.events <- Event{Method: m.Method, Params: m.Params}:
	default:
		p.live.hub.Log.Debug("browser view behind", "browser_id", p.live.b.ID, "event", m.Method)
	}
}

func (p *page) end() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.ended {
		p.ended = true
		close(p.events)
	}
}

func (p *page) Close() {
	l := p.live
	l.mu.Lock()
	delete(l.pages, p.session)
	l.used = time.Now()
	l.mu.Unlock()
	p.end()
	l.cdp.post("", "Target.detachFromTarget", map[string]any{"sessionId": p.session})
}

// Call implements Page. An address the user enters is checked like an employee's.
func (p *page) Call(ctx context.Context, method string, params, out any) error {
	if method == "Page.navigate" {
		checked, err := p.navigation(ctx, params)
		if err != nil {
			return err
		}
		params = checked
	}
	return gone(p.live.cdp.call(ctx, p.session, method, params, out))
}

func (p *page) navigation(ctx context.Context, params any) (map[string]any, error) {
	var in map[string]any
	if err := json.Unmarshal(asJSON(params), &in); err != nil {
		return nil, err
	}
	url, _ := in["url"].(string)
	owner, _ := p.live.ownerOf(p.target)
	url, err := p.live.pageAddress(ctx, owner, url)
	in["url"] = url
	return in, err
}

// Type implements Page.
func (p *page) Type(ctx context.Context, method string, params any) error {
	p.typing.Lock()
	defer p.typing.Unlock()
	p.live.handsFree(ctx, p.target)
	return p.Call(ctx, method, params, nil)
}

// SignedIn implements Browsers: the user finished a login request in this tab, so the site it shows
// now counts as signed in. That is all the platform records: the host, and only for the project's
// browser, the one that remembers.
func (h *Hub) SignedIn(ctx context.Context, browserID, targetID string) error {
	l := h.running(browserID)
	if l == nil || l.b.Kind != browsers.KindProject {
		return nil
	}
	l.mu.Lock()
	t := l.tabs[targetID]
	url := ""
	if t != nil && t.owned {
		url = t.info.URL
	}
	l.mu.Unlock()
	u, err := checkURL(url)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || labelOf(u.Hostname()) != "" || bareLocal(u.Hostname()) {
		return nil
	}
	if err := browsers.SignedIn(ctx, h.Store.Pool, l.b.ProjectID, u.Hostname()); err != nil {
		return err
	}
	h.changed(l.b, "", true)
	return nil
}

// ForgetSite implements Browsers.
func (h *Hub) ForgetSite(ctx context.Context, userID, projectID, site string) error {
	b, err := browsers.OfProject(ctx, h.Store.Pool, userID, projectID)
	if errors.Is(err, browsers.ErrNotFound) { // closed since: its profile is still there
		b, err = browsers.ProjectBrowser(ctx, h.Store.Pool, userID, projectID)
	}
	if err != nil {
		return err
	}
	l, err := h.ready(ctx, func(context.Context) (browsers.Browser, error) { return b, nil })
	if errors.Is(err, errSlow) || errors.Is(err, errStart) {
		return browsers.ErrNotRunning
	}
	if err != nil {
		return err
	}
	if err := l.forget(ctx, site); err != nil {
		return gone(err)
	}
	return browsers.ForgetSite(ctx, h.Store.Pool, userID, projectID, site)
}

type cookie struct {
	Name   string `json:"name"`
	Domain string `json:"domain"`
	Path   string `json:"path"`
}

// forget deletes a host's cookies, those of its parent and sub domains included (that is where
// sign-ins live), and its storage, from a page of the platform's own.
func (l *live) forget(ctx context.Context, site string) error {
	var tab struct{ TargetID string }
	if err := l.cdp.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &tab); err != nil {
		return err
	}
	defer l.cdp.post("", "Target.closeTarget", map[string]any{"targetId": tab.TargetID})
	session := ""
	if !l.await(ctx, attachTimeout, func() bool { session = l.tabOf(tab.TargetID).session; return session != "" }) {
		return errGone
	}
	var jar struct{ Cookies []cookie }
	if err := l.cdp.call(ctx, session, "Storage.getCookies", nil, &jar); err != nil {
		return err
	}
	for _, c := range jar.Cookies {
		if !sameSite(c.Domain, site) {
			continue
		}
		if err := l.cdp.call(ctx, session, "Network.deleteCookies", c, nil); err != nil {
			return err
		}
	}
	for _, scheme := range []string{"https://", "http://"} {
		clear := map[string]any{"origin": scheme + site, "storageTypes": "all"}
		if err := l.cdp.call(ctx, session, "Storage.clearDataForOrigin", clear, nil); err != nil {
			return err
		}
	}
	return nil
}

// sameSite reports whether a cookie's domain is the host, above it or below it.
func sameSite(domain, host string) bool {
	domain = strings.TrimPrefix(domain, ".")
	return domain == host || strings.HasSuffix(host, "."+domain) || strings.HasSuffix(domain, "."+host)
}
