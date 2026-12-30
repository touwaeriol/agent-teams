package browserhub

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

const (
	busyFor      = 3 * time.Second        // a tab counts as worked in this long after a command
	handsQuiet   = 150 * time.Millisecond // between the commands of one fill or click
	handsStuck   = time.Second            // a click that opened a dialog is never answered
	typingWait   = 500 * time.Millisecond
	ownerWait    = 2 * time.Second // a page asks for localhost before it is known whose it is
	titlesWait   = 2 * time.Second
	hintEvery    = 2 * time.Second
	pageEvents   = 256
	pendingWrite = 1024
)

// targetInfo is what CDP says of a target.
type targetInfo struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	OpenerID string `json:"openerId"`
}

// tab is a page of a running browser.
type tab struct {
	info    targetInfo
	owned   bool // false: nobody's (Chrome's first page, the platform's own); no session sees it
	owner   browsers.Tab
	session string // the platform's CDP session on it

	commands int // of employees, without an answer yet
	lastUse  time.Time
	hands    int // the ones among them that click or type
	lastHand time.Time
}

// live is a running browser: the platform's own CDP connection to it, whose its tabs are, and who
// uses it. The platform's connection sees everything; it assigns popups to their opener's owner,
// sends localhost to the right node (rewrite.go), keeps the download setting and carries the views.
type live struct {
	hub     *Hub
	b       browsers.Browser
	cdp     *cdpClient
	work    chan func() // database writes and notices, in order, off the CDP reader
	flushed chan struct{}

	mu        sync.Mutex
	closing   bool
	address   string // an external browser's, as it was connected to: never log it
	tabs      map[string]*tab
	turn      chan struct{}       // closed and replaced when a tab gets an owner or a session, or goes
	sessions  map[string]string   // platform CDP session → its page's target id
	frames    map[string]string   // frame → its page's target id
	attaching map[string]int      // views being attached, by target id
	pages     map[string]*page    // views, by CDP session
	relays    map[*relay]struct{} // employees' connections
	uploads   map[string]string   // path in the container → the session that uploaded it
	downloads map[string]string   // guid → the session whose page downloads it
	hints     map[string]bool     // conversations whose tabs changed their title or address
	used      time.Time
	commands  int
	lastStart time.Time
}

func newLive(h *Hub, b browsers.Browser, ws *websocket.Conn) *live {
	l := &live{hub: h, b: b, cdp: newCDPClient(ws), work: make(chan func(), pendingWrite), flushed: make(chan struct{}),
		tabs: map[string]*tab{}, turn: make(chan struct{}), sessions: map[string]string{}, frames: map[string]string{},
		attaching: map[string]int{}, pages: map[string]*page{}, relays: map[*relay]struct{}{}, uploads: map[string]string{},
		downloads: map[string]string{}, hints: map[string]bool{}, used: b.LastUsedAt}
	go l.write()
	go func() {
		l.cdp.read(l.event)
		l.over()
	}()
	return l
}

func (l *live) done() <-chan struct{} { return l.cdp.done }

// shut ends the connection and waits for what is still to be written; it reports whether that had
// been asked before.
func (l *live) shut() bool {
	l.mu.Lock()
	before := l.closing
	l.closing = true
	l.mu.Unlock()
	l.cdp.close()
	<-l.flushed
	return before
}

// over lets go of everything that hung on the connection.
func (l *live) over() {
	l.mu.Lock()
	pages, relays := l.pages, l.relays
	l.pages, l.relays = map[string]*page{}, map[*relay]struct{}{}
	l.signal()
	l.mu.Unlock()
	for _, p := range pages {
		p.end()
	}
	for r := range relays {
		r.cut("the browser stopped")
	}
}

// write runs the queued writes and tells the pages about changed titles now and then.
func (l *live) write() {
	defer close(l.flushed)
	t := time.NewTicker(hintEvery)
	defer t.Stop()
	for {
		select {
		case fn := <-l.work:
			fn()
		case <-t.C:
			l.mu.Lock()
			hints := l.hints
			l.hints = map[string]bool{}
			l.mu.Unlock()
			for c := range hints {
				l.hub.changed(l.b, c, false)
			}
		case <-l.done():
			for {
				select {
				case fn := <-l.work:
					fn()
				default:
					return
				}
			}
		}
	}
}

func (l *live) later(fn func()) {
	select {
	case l.work <- fn:
	case <-l.flushed:
	}
}

// signal wakes who waits for a tab to change (under mu).
func (l *live) signal() {
	close(l.turn)
	l.turn = make(chan struct{})
}

// setUp makes the connection see every target and restores whose the tabs are.
func (l *live) setUp(ctx context.Context) error {
	rows, err := browsers.Tabs(ctx, l.hub.Store.Pool, l.b.ID)
	if err != nil {
		return err
	}
	l.mu.Lock()
	for _, t := range rows {
		l.tabs[t.TargetID] = &tab{info: targetInfo{TargetID: t.TargetID, Type: "page"}, owned: true, owner: t}
	}
	l.mu.Unlock()
	if err := l.cdp.call(ctx, "", "Target.setDiscoverTargets", map[string]any{"discover": true}, nil); err != nil {
		return err
	}
	var now struct{ TargetInfos []targetInfo }
	if err := l.cdp.call(ctx, "", "Target.getTargets", nil, &now); err != nil {
		return err
	}
	l.forgetMissing(rows, now.TargetInfos)
	if !l.b.External { // the user's own Chrome keeps its download setting
		set := map[string]any{"behavior": "allowAndName", "downloadPath": l.hub.cfg.DownloadDir, "eventsEnabled": true}
		if err := l.cdp.call(ctx, "", "Browser.setDownloadBehavior", set, nil); err != nil {
			return err
		}
	}
	return l.cdp.call(ctx, "", "Target.setAutoAttach", l.autoAttach(), nil)
}

func (l *live) autoAttach() map[string]any {
	return map[string]any{"autoAttach": true, "waitForDebuggerOnStart": !l.b.External, "flatten": true}
}

func (l *live) forgetMissing(rows []browsers.Tab, now []targetInfo) {
	there := map[string]bool{}
	for _, t := range now {
		there[t.TargetID] = true
	}
	for _, t := range rows {
		if !there[t.TargetID] {
			l.gone(t.TargetID)
		}
	}
}

// event handles what the platform's own connection hears. It runs on the reader: nothing in it may
// wait for the browser.
func (l *live) event(m message) {
	l.mu.Lock()
	view := l.pages[m.SessionID]
	l.mu.Unlock()
	if view != nil && m.SessionID != "" {
		view.hear(m)
		return
	}
	switch m.Method {
	case "Target.targetCreated", "Target.targetInfoChanged":
		var p struct{ TargetInfo targetInfo }
		if json.Unmarshal(m.Params, &p) == nil {
			l.note(p.TargetInfo)
		}
	case "Target.targetDestroyed":
		var p struct{ TargetID string }
		if json.Unmarshal(m.Params, &p) == nil {
			l.gone(p.TargetID)
		}
	case "Target.attachedToTarget":
		l.attached(m)
	case "Target.detachedFromTarget":
		l.detached(m)
	case "Page.frameAttached", "Page.frameDetached":
		l.frame(m)
	case "Fetch.requestPaused":
		l.paused(m)
	case "Browser.downloadWillBegin", "Browser.downloadProgress":
		l.download(m)
	}
}

// tabOf is the entry of a target, made if needed (under mu).
func (l *live) tabOf(id string) *tab {
	t := l.tabs[id]
	if t == nil {
		t = &tab{info: targetInfo{TargetID: id, Type: "page"}}
		l.tabs[id] = t
	}
	return t
}

// note takes in what a page is now; one opened by an owned page belongs to the same owner.
func (l *live) note(info targetInfo) {
	if info.Type != "page" {
		return
	}
	l.mu.Lock()
	t := l.tabOf(info.TargetID)
	changed := t.owned && (t.info.Title != info.Title || t.info.URL != info.URL)
	t.info = info
	if changed {
		l.hints[t.owner.ConversationID] = true
	}
	opener := l.tabs[info.OpenerID]
	adopt := !t.owned && opener != nil && opener.owned
	var owner browsers.Tab
	if adopt {
		owner = opener.owner
	}
	l.mu.Unlock()
	if adopt {
		l.claim(info.TargetID, owner)
	}
}

// claim records whose a tab is; the first owner stays.
func (l *live) claim(targetID string, owner browsers.Tab) {
	owner.BrowserID, owner.TargetID = l.b.ID, targetID
	l.mu.Lock()
	t := l.tabOf(targetID)
	if t.owned {
		l.mu.Unlock()
		return
	}
	t.owned, t.owner = true, owner
	session := t.session
	l.signal()
	l.mu.Unlock()
	if l.b.External && session != "" {
		l.keepAwake(session)
	}
	l.later(func() {
		ctx, cancel := background()
		defer cancel()
		err := browsers.AddTab(ctx, l.hub.Store.Pool, owner)
		if err == nil && owner.SessionID != nil {
			err = l.hub.EmployeeTab(ctx, owner)
		}
		if err != nil {
			l.hub.Log.Warn("browser tab not recorded", "browser_id", l.b.ID, "err", err)
		}
		l.hub.changed(l.b, owner.ConversationID, true)
	})
}

// keepAwake makes a page run and paint as if it were in front: Chrome stops the ones behind.
func (l *live) keepAwake(session string) {
	l.cdp.post(session, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true})
}

func (l *live) gone(targetID string) {
	l.mu.Lock()
	t := l.tabs[targetID]
	delete(l.tabs, targetID)
	for frame, page := range l.frames {
		if page == targetID {
			delete(l.frames, frame)
		}
	}
	if t != nil {
		l.commands -= t.commands
		l.signal()
	}
	l.mu.Unlock()
	if t == nil || !t.owned {
		return
	}
	l.later(func() {
		ctx, cancel := background()
		defer cancel()
		if err := browsers.DropTab(ctx, l.hub.Store.Pool, l.b.ID, targetID); err != nil {
			l.hub.Log.Warn("browser tab not forgotten", "browser_id", l.b.ID, "err", err)
		}
		l.hub.changed(l.b, t.owner.ConversationID, true)
	})
}

// attached sets up a page, or a frame or worker in one, that Chrome attached to the platform's
// connection, then lets it run.
func (l *live) attached(m message) {
	var p struct {
		SessionID  string
		TargetInfo targetInfo
	}
	if json.Unmarshal(m.Params, &p) != nil {
		return
	}
	top := m.SessionID == ""
	l.mu.Lock()
	if top && l.attaching[p.TargetInfo.TargetID] > 0 && l.tabOf(p.TargetInfo.TargetID).session != "" {
		l.mu.Unlock()
		return // a view's
	}
	root := p.TargetInfo.TargetID
	if !top {
		root = l.sessions[m.SessionID]
	}
	l.sessions[p.SessionID] = root
	owned := false
	if top && p.TargetInfo.Type == "page" {
		t := l.tabOf(root)
		t.session, owned = p.SessionID, t.owned
		l.signal()
	}
	l.mu.Unlock()

	if p.TargetInfo.Type == "page" || p.TargetInfo.Type == "iframe" {
		l.cdp.post(p.SessionID, "Target.setAutoAttach", l.autoAttach())
		l.cdp.post(p.SessionID, "Page.enable", nil)
		if p.TargetInfo.Type == "page" && (owned || !l.b.External) {
			l.keepAwake(p.SessionID)
		}
		if !l.b.External {
			l.watchLocalhost(p.SessionID)
		}
		go l.readFrames(p.SessionID, root)
	}
	l.cdp.post(p.SessionID, "Runtime.runIfWaitingForDebugger", nil)
}

type frameTree struct {
	Frame       struct{ ID string }
	ChildFrames []frameTree
}

func (t frameTree) each(fn func(id string)) {
	fn(t.Frame.ID)
	for _, c := range t.ChildFrames {
		c.each(fn)
	}
}

// readFrames learns the frames a page had before the platform listened (after a restart).
func (l *live) readFrames(session, root string) {
	ctx, cancel := context.WithTimeout(context.Background(), attachTimeout)
	defer cancel()
	var out struct{ FrameTree frameTree }
	if l.cdp.call(ctx, session, "Page.getFrameTree", nil, &out) != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tabs[root] != nil {
		out.FrameTree.each(func(id string) { l.frames[id] = root })
	}
}

func (l *live) detached(m message) {
	var p struct{ SessionID string }
	if json.Unmarshal(m.Params, &p) != nil {
		return
	}
	l.mu.Lock()
	view := l.pages[p.SessionID]
	delete(l.pages, p.SessionID)
	delete(l.sessions, p.SessionID)
	l.mu.Unlock()
	if view != nil {
		view.end()
	}
}

func (l *live) frame(m message) {
	var p struct{ FrameID, Reason string }
	if json.Unmarshal(m.Params, &p) != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case m.Method == "Page.frameAttached":
		l.frames[p.FrameID] = l.sessions[m.SessionID]
	case p.Reason != "swap": // swapped: the same frame in another process
		delete(l.frames, p.FrameID)
	}
}

// download passes a download's events on to the session whose page started it, if it asked for them.
func (l *live) download(m message) {
	var p struct{ FrameID, GUID string }
	if json.Unmarshal(m.Params, &p) != nil {
		return
	}
	l.mu.Lock()
	if m.Method == "Browser.downloadWillBegin" {
		page := p.FrameID
		if root := l.frames[page]; root != "" {
			page = root
		}
		if t := l.tabs[page]; t != nil && t.owned && t.owner.SessionID != nil {
			l.downloads[p.GUID] = *t.owner.SessionID
		}
	}
	session := l.downloads[p.GUID]
	var to []*relay
	for r := range l.relays {
		if session != "" && r.sess.ID == session {
			to = append(to, r)
		}
	}
	l.mu.Unlock()
	for _, r := range to {
		r.download(m)
	}
}

// ownerOf is whose a tab is.
func (l *live) ownerOf(targetID string) (browsers.Tab, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.tabs[targetID]
	if t == nil || !t.owned {
		return browsers.Tab{}, false
	}
	return t.owner, true
}

// owns reports whether the tab is the employee session's.
func (l *live) owns(sessionID, targetID string) bool {
	o, ok := l.ownerOf(targetID)
	return ok && o.SessionID != nil && *o.SessionID == sessionID
}

// await waits until cond (called under mu) holds, at most d.
func (l *live) await(ctx context.Context, d time.Duration, cond func() bool) bool {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	for {
		l.mu.Lock()
		ok, turn := cond(), l.turn
		l.mu.Unlock()
		if ok {
			return true
		}
		select {
		case <-turn:
		case <-l.done():
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// begin counts an employee's command in a tab; the returned function ends it.
func (l *live) begin(targetID, method string) func() {
	hand := handsOn(method)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.used, l.lastStart = now, now
	t := l.tabs[targetID]
	if t == nil {
		return func() {}
	}
	l.commands++
	t.commands++
	t.lastUse = now
	if hand {
		t.hands++
		t.lastHand = now
	}
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.tabs[targetID] != t {
			return // gone, and its commands with it
		}
		now := time.Now()
		l.used, t.lastUse = now, now
		l.commands--
		t.commands--
		if hand {
			t.hands--
			t.lastHand = now
		}
	}
}

// touch notes that somebody uses the browser now.
func (l *live) touch() {
	l.mu.Lock()
	l.used = time.Now()
	l.mu.Unlock()
}

// usage is when the browser was last used and whether it is in use: a view is open, or a command
// has no answer yet.
func (l *live) usage(now time.Time) (time.Time, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.used, len(l.pages) > 0 || (l.commands > 0 && now.Sub(l.lastStart) < l.hub.cfg.Stuck)
}

// handsFree waits, for a moment at most, until no employee is in the middle of a click or a fill in
// the tab.
func (l *live) handsFree(ctx context.Context, targetID string) {
	deadline := time.Now().Add(typingWait)
	for time.Now().Before(deadline) && l.handling(targetID, time.Now()) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(handsQuiet / 5):
		}
	}
}

func (l *live) handling(targetID string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.tabs[targetID]
	if t == nil {
		return false
	}
	since := now.Sub(t.lastHand)
	return since < handsQuiet || (t.hands > 0 && since < handsStuck)
}

// closeOwned closes the tabs the platform's users opened (an external browser goes on without them).
func (l *live) closeOwned() {
	l.mu.Lock()
	var ids []string
	for id, t := range l.tabs {
		if t.owned {
			ids = append(ids, id)
		}
	}
	l.mu.Unlock()
	ctx, cancel := background()
	defer cancel()
	for _, id := range ids {
		_ = l.cdp.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": id}, nil)
	}
}
