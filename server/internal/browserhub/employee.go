package browserhub

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// employee is an agent session as the hub sees it: where it runs, for whom, and whose page it is on.
type employee struct {
	ID             string
	Name           string // lead, a2, dev-1…
	NodeID         string
	UserID         string
	ProjectID      string
	ConversationID string
	ThreadID       *string // nil: the coordinator
	Gen            int
	Ended          bool
}

func (e employee) label() string { return HostLabel(e.NodeID) }

// tab is what a tab the employee opens is recorded as.
func (e employee) tab() browsers.Tab {
	return browsers.Tab{SessionID: &e.ID, ConversationID: e.ConversationID, OwnerLabel: e.Name}
}

func (h *Hub) employee(ctx context.Context, sessionID string) (employee, error) {
	x, err := h.Store.SSHSession(ctx, sessionID)
	if err != nil {
		return employee{}, err
	}
	e := employee{ID: x.SessionID, Name: x.Employee, NodeID: x.NodeID, UserID: x.UserID, ProjectID: x.ProjectID,
		ConversationID: x.ThreadID, Gen: x.OpenGen, Ended: x.Ended()}
	if x.ThreadID != "" {
		e.ThreadID = &x.ThreadID
		return e, nil
	}
	err = store.QueryRow(ctx, h.Store.Pool, `SELECT id FROM at_conversations WHERE project_id = $1 AND kind = 'coordinator'
		ORDER BY created_at LIMIT 1`, x.ProjectID).Scan(&e.ConversationID)
	return e, store.MapErr(err)
}

// seenSession is an employee looked up a moment ago: a local page asks for a hundred files.
type seenSession struct {
	employee
	until time.Time
}

const seenFor = 3 * time.Second

func (h *Hub) recentEmployee(ctx context.Context, sessionID string) (employee, error) {
	now := time.Now()
	h.mu.Lock()
	s, ok := h.seen[sessionID]
	h.mu.Unlock()
	if ok && now.Before(s.until) {
		return s.employee, nil
	}
	e, err := h.employee(ctx, sessionID)
	if err != nil {
		return e, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, old := range h.seen {
		if now.After(old.until) {
			delete(h.seen, id)
		}
	}
	h.seen[sessionID] = seenSession{e, now.Add(seenFor)}
	return e, nil
}

func choiceKey(sessionID string) string { return "browser:session:" + sessionID }

// SessionBrowser implements Browsers: the one the session chose or began with, whatever the
// project's setting says since; else the default for its task.
func (h *Hub) SessionBrowser(ctx context.Context, sessionID string) (browsers.Browser, error) {
	e, err := h.employee(ctx, sessionID)
	if err != nil {
		return browsers.Browser{}, err
	}
	if e.Ended {
		return browsers.Browser{}, browsers.ErrNotFound
	}
	b, err := h.chosen(ctx, e)
	if !errors.Is(err, browsers.ErrNotFound) {
		return b, err
	}
	if b, err = h.defaultBrowser(ctx, e); err != nil {
		return b, err
	}
	return b, h.choose(ctx, e, b)
}

func (h *Hub) choose(ctx context.Context, e employee, b browsers.Browser) error {
	return h.KV.Set(ctx, choiceKey(e.ID), b.ID, choiceTTL)
}

// chosen is the browser a session works in already, ErrNotFound when it has none that is open.
func (h *Hub) chosen(ctx context.Context, e employee) (browsers.Browser, error) {
	id, ok, err := h.KV.Get(ctx, choiceKey(e.ID))
	if err != nil {
		return browsers.Browser{}, err
	}
	if !ok { // the cache was emptied: its tabs tell
		tabs, err := browsers.TabsOfSession(ctx, h.Store.Pool, e.ID)
		if err != nil || len(tabs) == 0 {
			return browsers.Browser{}, cmpErr(err, browsers.ErrNotFound)
		}
		id = tabs[len(tabs)-1].BrowserID
	}
	b, err := browsers.Get(ctx, h.Store.Pool, e.UserID, id)
	if err == nil && !e.mayUse(b) {
		err = browsers.ErrNotFound
	}
	return b, err
}

func cmpErr(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}

// mayUse: the project's browser, or one of the employee's own task or session.
func (e employee) mayUse(b browsers.Browser) bool {
	if b.UserID != e.UserID || b.ProjectID != e.ProjectID {
		return false
	}
	return b.ConversationID == nil || *b.ConversationID == e.ConversationID
}

func (h *Hub) defaultBrowser(ctx context.Context, e employee) (browsers.Browser, error) {
	kind, err := h.defaultKind(ctx, e)
	if err != nil {
		return browsers.Browser{}, err
	}
	if kind == browsers.KindProject {
		return browsers.ProjectBrowser(ctx, h.Store.Pool, e.UserID, e.ProjectID)
	}
	return browsers.OwnBrowser(ctx, h.Store.Pool, browsers.Browser{UserID: e.UserID, ProjectID: e.ProjectID, Kind: kind,
		ConversationID: &e.ConversationID, ThreadID: e.ThreadID})
}

// defaultKind: a plain session always has its own, a task what the project says.
func (h *Hub) defaultKind(ctx context.Context, e employee) (browsers.Kind, error) {
	if e.ThreadID != nil {
		t, err := core.ThreadByID(ctx, h.Store.Pool, *e.ThreadID)
		if err != nil {
			return "", err
		}
		if t.Solo() {
			return browsers.KindSession, nil
		}
	}
	set, err := browsers.SettingsOf(ctx, h.Store.Pool, e.UserID, e.ProjectID)
	return set.Default, err
}

// UseBrowser implements Browsers.
func (h *Hub) UseBrowser(ctx context.Context, sessionID string, b browsers.Browser) error {
	e, err := h.employee(ctx, sessionID)
	if err != nil {
		return err
	}
	if e.Ended || !e.mayUse(b) {
		return browsers.ErrNotFound
	}
	if err := h.choose(ctx, e, b); err != nil {
		return err
	}
	h.mu.Lock()
	delete(h.last, sessionID)
	h.mu.Unlock()
	h.cutWhere("the session switched browsers", func(c *conn) bool { return c.relay && c.emp.ID == sessionID })
	return nil
}

// SessionTab implements Browsers.
func (h *Hub) SessionTab(ctx context.Context, sessionID string) (browsers.Tab, error) {
	h.mu.Lock()
	last := h.last[sessionID]
	h.mu.Unlock()
	tabs, err := browsers.TabsOfSession(ctx, h.Store.Pool, sessionID)
	if err != nil {
		return browsers.Tab{}, err
	}
	if len(tabs) == 0 {
		return browsers.Tab{}, browsers.ErrNotFound
	}
	if i := slices.IndexFunc(tabs, func(t browsers.Tab) bool { return t.TargetID == last }); i >= 0 {
		return tabs[i], nil
	}
	return tabs[len(tabs)-1], nil
}

// sessionCut closes the tabs of a session that is over (a new generation of one keeps them).
func (h *Hub) sessionCut(ctx context.Context, sessionID string) {
	e, err := h.employee(ctx, sessionID)
	if err != nil && !errors.Is(err, browsers.ErrNotFound) {
		return
	}
	if err == nil {
		s, err := core.SessionByID(ctx, h.Store.Pool, e.ID)
		if err != nil || s.State != "closed" {
			return // crashed: it opens again
		}
	}
	h.mu.Lock()
	delete(h.last, sessionID)
	delete(h.seen, sessionID)
	h.mu.Unlock()
	_ = h.KV.Del(ctx, choiceKey(sessionID))
	tabs, err := browsers.TabsOfSession(ctx, h.Store.Pool, sessionID)
	if err != nil {
		h.Log.Warn("browser tabs of an ended session", "session_id", sessionID, "err", err)
	}
	for _, t := range tabs {
		h.dropTab(ctx, t)
	}
}
