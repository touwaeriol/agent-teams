package browserhub

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// ownIDs is where the ids of commands the relay adds begin; a client's stay below.
const ownIDs = 1 << 30

// relay carries an employee's CDP connection to its browser and shows it only its own tabs. Each has
// a connection to Chrome of its own, so CDP sessions never mix.
type relay struct {
	live *live
	sess employee
	down *websocket.Conn // the daemon: read here, written to through out
	out  *outbox
	up   *websocket.Conn // Chrome

	mu        sync.Mutex
	next      int64             // ids of the relay's own commands
	waiting   map[int64]waiting // the client's commands without an answer
	children  map[string]string // CDP session → the page it belongs to
	targets   map[string]bool   // targets attached in the session's pages (frames, workers)
	windows   map[int64]bool    // windows of the session's tabs
	shown     map[string]bool   // targets the client was told of
	creating  int               // createTarget without an answer
	held      []message         // events about unknown targets meanwhile
	downloads bool              // the client asked for download events
	dlSession string            // on this session
}

type waiting struct {
	method string
	target string // the page it was sent to, or names
	end    func()
}

// ServeCDP carries the CDP connection of the access's session until either side ends it. The browser
// starts at the first command: agent-browser waits 30 s for an answer to that, but 2 s for its probe.
func (h *Hub) ServeCDP(w http.ResponseWriter, r *http.Request, a Access) {
	leave, err := h.enter(a.emp.ID)
	if err != nil {
		Refuse(w, err)
		return
	}
	defer leave()
	down, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	defer down.CloseNow()
	down.SetReadLimit(browsers.MaxMessage)
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	release := h.hold(&conn{Access: a, relay: true, cut: func(reason string) {
		_ = down.Close(websocket.StatusGoingAway, reason)
		cancel()
	}})
	defer release()

	first, err := firstCommand(ctx, down)
	if err != nil {
		return
	}
	l, err := h.ready(ctx, func(ctx context.Context) (browsers.Browser, error) { return h.SessionBrowser(ctx, a.emp.ID) })
	if err != nil {
		h.refuseAll(ctx, down, first, err)
		return
	}
	up, err := h.dialCDP(ctx, l.b, l.address)
	if err != nil {
		h.refuseAll(ctx, down, first, err)
		return
	}
	defer up.CloseNow()
	rl := &relay{live: l, sess: a.emp, down: down, out: newOutbox(down), up: up, next: ownIDs, waiting: map[int64]waiting{}, children: map[string]string{},
		targets: map[string]bool{}, windows: map[int64]bool{}, shown: map[string]bool{}}
	defer func() {
		_ = down.CloseNow()
		rl.out.finish()
	}()
	if !l.join(rl) {
		h.refuseAll(ctx, down, first, browsers.ErrNotRunning)
		return
	}
	defer l.leave(rl)
	go func() {
		rl.fromChrome(ctx)
		rl.out.finish() // what Chrome said last arrives
		_ = down.Close(websocket.StatusGoingAway, "the browser stopped")
		cancel()
	}()
	rl.fromClient(ctx, first)
}

// maxCDP is how many CDP connections a session may have: each can hold messages of MaxMessage.
const maxCDP = 8

// errMany: the session has maxCDP connections.
var errMany = errors.New("too many browser connections")

func (h *Hub) enter(sessionID string) (leave func(), err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cdps[sessionID] >= maxCDP {
		return nil, errMany
	}
	h.cdps[sessionID]++
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.cdps[sessionID]--; h.cdps[sessionID] == 0 {
			delete(h.cdps, sessionID)
		}
	}, nil
}

// probe is what agent-browser asks first, to find out whether a hosted browser of another kind is there.
const probe = "session.status"

// firstCommand reads the first command that needs the browser; the probe gets Chrome's answer at once.
func firstCommand(ctx context.Context, down *websocket.Conn) ([]byte, error) {
	for {
		_, raw, err := down.Read(ctx)
		var m message
		if err != nil || json.Unmarshal(raw, &m) != nil || m.Method != probe {
			return raw, err
		}
		no := message{ID: m.ID, Error: &cdpError{Code: -32601, Message: "'" + probe + "' wasn't found"}}
		if err := down.Write(ctx, websocket.MessageText, asJSON(no)); err != nil {
			return nil, err
		}
	}
}

func (l *live) join(r *relay) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-l.done():
		return false
	default:
	}
	l.relays[r] = struct{}{}
	return true
}

func (l *live) leave(r *relay) {
	l.mu.Lock()
	delete(l.relays, r)
	l.mu.Unlock()
	r.mu.Lock()
	left := slices.Collect(maps.Values(r.waiting))
	r.waiting = map[int64]waiting{}
	r.mu.Unlock()
	for _, w := range left {
		w.end()
	}
}

// ready waits until the browser pick names runs, starting it: at most Config.ReadyWait.
func (h *Hub) ready(ctx context.Context, pick func(context.Context) (browsers.Browser, error)) (*live, error) {
	wait, cancel := context.WithTimeout(ctx, h.cfg.ReadyWait)
	defer cancel()
	var queued error
	for {
		h.mu.Lock()
		settled := h.settled
		h.mu.Unlock()
		b, err := pick(wait)
		if err == nil {
			b, err = h.Ensure(wait, b)
		}
		if l := h.running(b.ID); err == nil && l != nil {
			return l, nil
		}
		if err != nil && wait.Err() == nil {
			return nil, err
		}
		if b.Phase == browsers.PhaseFailed {
			return nil, errStart
		}
		switch {
		case b.Phase == browsers.PhaseQueued && b.Error == whyDisk:
			queued = browsers.ErrDiskLow
		case b.Phase == browsers.PhaseQueued && b.Error == whyShare:
			queued = browsers.ErrShare
		case b.Phase == browsers.PhaseQueued:
			queued = browsers.ErrFull
		}
		select {
		case <-settled:
		case <-time.After(time.Second):
		case <-wait.Done():
			switch {
			case ctx.Err() != nil:
				return nil, ctx.Err()
			case queued != nil:
				return nil, queued
			}
			return nil, errSlow
		}
	}
}

var (
	errStart = errors.New("browser did not start")
	errSlow  = errors.New("browser still starting")
)

// tellEmployee is an error in words an employee can act on.
func tellEmployee(err error) string {
	switch {
	case errors.Is(err, browsers.ErrFull):
		return "All browser slots are in use. This browser is queued and starts when one is free: run the command again in a minute."
	case errors.Is(err, browsers.ErrShare):
		return "The user already runs as many browsers as one user may. This browser is queued and starts when another of theirs is closed or idles: try again in a few minutes, or use the project's browser (use_browser project)."
	case errors.Is(err, browsers.ErrDiskLow):
		return "The browsers' machine is short of disk space. This browser is queued and starts once there is some: try again in a few minutes, or go on without it."
	case errors.Is(err, errSlow):
		return "The browser is still starting: run the command again in a few seconds."
	case errors.Is(err, errStart):
		return "The browser did not start. Run the command again to retry; if it keeps failing, tell the user."
	case errors.Is(err, browsers.ErrUnavailable):
		return "The browser service is not reachable right now: try again later."
	}
	return "The browser is not available: run the command again."
}

// refuseAll answers what the client sends with the reason there is no browser, then hangs up: a
// connection that just breaks would not say why.
func (h *Hub) refuseAll(ctx context.Context, down *websocket.Conn, first []byte, err error) {
	h.Log.Info("browser not ready for a session", "err", err)
	why := tellEmployee(err)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for raw := first; ; {
		var m message
		if json.Unmarshal(raw, &m) == nil && m.ID != 0 {
			_ = writeMessage(down, message{ID: m.ID, SessionID: m.SessionID, Error: &cdpError{Code: -32000, Message: why}})
		}
		var err error
		if _, raw, err = down.Read(ctx); err != nil {
			break
		}
	}
	_ = down.Close(websocket.StatusTryAgainLater, "no browser")
}

func (r *relay) cut(reason string) {
	go func() { _ = r.down.Close(websocket.StatusGoingAway, reason) }()
}

// ---- client → Chrome ----

func (r *relay) fromClient(ctx context.Context, first []byte) {
	for raw := first; ; {
		if !r.command(raw) {
			return
		}
		var err error
		if _, raw, err = r.down.Read(ctx); err != nil {
			return
		}
	}
}

// command passes one command on, or answers it; false ends the connection.
func (r *relay) command(raw []byte) bool {
	m, ok := parseCommand(raw)
	if !ok {
		return r.say(message{ID: m.ID, Error: &cdpError{Code: -32600, Message: "Not a CDP command"}}) == nil
	}
	if r.waitsFor(m.ID) { // its answer would be taken for the other's
		return r.reply(m, refuse("A command with this id is still waiting for its answer")) == nil
	}
	v := r.judge(&m)
	if v != pass {
		return r.reply(m, v) == nil
	}
	target := r.targetOf(m)
	w := waiting{method: m.Method, target: target, end: r.live.begin(target, m.Method)}
	r.mu.Lock()
	r.waiting[m.ID] = w
	r.mu.Unlock()
	if target != "" {
		r.live.hub.worked(r.sess.ID, target)
	}
	return writeMessage(r.up, m) == nil
}

func (r *relay) waitsFor(id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.waiting[id]
	return ok
}

// pass hands a message to the client, as it is; say encodes it first. Neither waits for the client.
func (r *relay) pass(raw []byte) error {
	err := r.out.put(raw)
	if errors.Is(err, errOutboxFull) {
		r.live.hub.Log.Warn("a session's browser connection was cut: it does not take its data", "session_id", r.sess.ID)
	}
	return err
}

func (r *relay) say(m message) error { return r.pass(asJSON(m)) }

func (r *relay) reply(m message, v verdict) error {
	out := message{ID: m.ID, SessionID: m.SessionID}
	if v.refuse != "" {
		r.live.hub.Log.Info("browser command refused", "session_id", r.sess.ID, "method", clip(m.Method))
		out.Error = &cdpError{Code: -32000, Message: v.refuse}
	} else {
		out.Result = asJSON(v.result)
	}
	return r.say(out)
}

// targetOf is the page a command is about.
func (r *relay) targetOf(m message) string {
	r.mu.Lock()
	page := r.children[m.SessionID]
	r.mu.Unlock()
	if page != "" {
		return page
	}
	return field[string](m.params(), "targetId")
}

// worked remembers the tab a session works in.
func (h *Hub) worked(sessionID, targetID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.last[sessionID] = targetID
}

func (r *relay) mine(targetID string) bool {
	r.mu.Lock()
	sub := r.targets[targetID]
	r.mu.Unlock()
	return sub || r.live.owns(r.sess.ID, targetID)
}

func (r *relay) hasChild(session string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.children[session]
	return ok
}

func (r *relay) hasWindow(id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.windows[id]
}

func (r *relay) creates() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.creating++
}

func (r *relay) listenDownloads(on bool, session string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.downloads, r.dlSession = on, session
}

func (r *relay) uploaded(path string) bool {
	r.live.mu.Lock()
	defer r.live.mu.Unlock()
	return r.live.uploads[path] == r.sess.ID
}

// ---- Chrome → client ----

func (r *relay) fromChrome(ctx context.Context) {
	for {
		_, raw, err := r.up.Read(ctx)
		if err != nil {
			return
		}
		if id, ok := answerID(raw); ok {
			if !r.answered(id, raw) {
				return
			}
			continue
		}
		var m message
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if m.ID != 0 {
			if !r.answered(m.ID, raw) {
				return
			}
			continue
		}
		if r.show(m) && r.pass(raw) != nil {
			return
		}
	}
}

// answered hands an answer to the client. Few need a look inside.
func (r *relay) answered(id int64, raw []byte) bool {
	r.mu.Lock()
	w, ok := r.waiting[id]
	delete(r.waiting, id)
	r.mu.Unlock()
	if !ok {
		return true // to a command of the relay's own
	}
	w.end()
	look := answers[w.method]
	if look == nil {
		return r.pass(raw) == nil
	}
	var m message
	if json.Unmarshal(raw, &m) != nil {
		return true
	}
	for _, e := range look(r, w, &m) {
		if r.show(e) && r.say(e) != nil {
			return false
		}
	}
	return r.say(m) == nil
}

// answers are the commands whose answers the relay learns from or changes; what they return are held
// events to look at again.
var answers = map[string]func(r *relay, w waiting, m *message) []message{
	"Target.createTarget":        (*relay).created,
	"Target.getTargets":          (*relay).listed,
	"Browser.getWindowForTarget": (*relay).window,
}

func (r *relay) created(_ waiting, m *message) []message {
	var p struct{ TargetID string }
	if m.Error == nil && json.Unmarshal(m.Result, &p) == nil {
		r.live.claim(p.TargetID, r.sess.tab())
		r.live.hub.worked(r.sess.ID, p.TargetID)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.creating--
	held := r.held
	r.held = nil
	return held
}

func (r *relay) listed(_ waiting, m *message) []message {
	var p struct {
		TargetInfos []json.RawMessage `json:"targetInfos"`
	}
	if m.Error != nil || json.Unmarshal(m.Result, &p) != nil {
		return nil
	}
	p.TargetInfos = slices.DeleteFunc(p.TargetInfos, func(raw json.RawMessage) bool {
		var t targetInfo
		return json.Unmarshal(raw, &t) != nil || !r.mine(t.TargetID)
	})
	m.Result = asJSON(p)
	return nil
}

func (r *relay) window(_ waiting, m *message) []message {
	var p struct{ WindowID int64 }
	if m.Error == nil && json.Unmarshal(m.Result, &p) == nil {
		r.mu.Lock()
		r.windows[p.WindowID] = true
		r.mu.Unlock()
	}
	return nil
}

type targetEvent struct {
	SessionID          string
	TargetID           string
	TargetInfo         targetInfo
	WaitingForDebugger bool
}

// show decides whether the client hears an event.
func (r *relay) show(m message) bool {
	look := events[m.Method]
	if look == nil {
		return m.SessionID == "" || r.hasChild(m.SessionID) || r.holdToo(m)
	}
	var p targetEvent
	if json.Unmarshal(m.Params, &p) != nil {
		return false
	}
	return look(r, m, p)
}

func never(*relay, message, targetEvent) bool { return false }

var events = map[string]func(r *relay, m message, p targetEvent) bool{
	"Target.targetCreated":             (*relay).sawTarget,
	"Target.targetInfoChanged":         (*relay).sawTarget,
	"Target.targetDestroyed":           (*relay).lostTarget,
	"Target.targetCrashed":             (*relay).lostTarget,
	"Target.attachedToTarget":          (*relay).attached,
	"Target.detachedFromTarget":        (*relay).detached,
	"Browser.downloadWillBegin":        never, // live.download sends them
	"Browser.downloadProgress":         never,
	"Target.receivedMessageFromTarget": never,
}

// belongs reports whether a target is the session's. One nobody owns yet may turn out to be: while
// a createTarget is on its way the event is held until its answer (Chrome sends the event first).
func (r *relay) belongs(m message, t targetInfo) bool {
	r.live.note(t) // a popup is its opener's
	if r.mine(t.TargetID) {
		return true
	}
	if _, known := r.live.ownerOf(t.TargetID); known || t.Type != "page" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.creating > 0 {
		r.held = append(r.held, m)
	}
	return false
}

func (r *relay) sawTarget(m message, p targetEvent) bool {
	if !r.belongs(m, p.TargetInfo) {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.shown[p.TargetInfo.TargetID] = true
	return true
}

func (r *relay) lostTarget(_ message, p targetEvent) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	shown := r.shown[p.TargetID]
	delete(r.shown, p.TargetID)
	delete(r.targets, p.TargetID)
	return shown
}

func (r *relay) attached(m message, p targetEvent) bool {
	id := p.TargetInfo.TargetID
	if m.SessionID != "" && p.TargetInfo.Type != "page" { // a frame or worker in a page
		r.mu.Lock()
		defer r.mu.Unlock()
		page, ok := r.children[m.SessionID]
		if ok {
			r.children[p.SessionID], r.targets[id] = page, true
		}
		return ok
	}
	if r.belongs(m, p.TargetInfo) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.children[p.SessionID] = id
		return true
	}
	r.mu.Lock()
	held := r.isHeld(p.SessionID)
	r.mu.Unlock()
	if !held {
		r.letGo(m.SessionID, p)
	}
	return false
}

// holdToo keeps an event of a session whose attachment is held; it always answers false.
func (r *relay) holdToo(m message) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.isHeld(m.SessionID) {
		r.held = append(r.held, m)
	}
	return false
}

// isHeld is called under mu.
func (r *relay) isHeld(session string) bool {
	return slices.ContainsFunc(r.held, func(m message) bool {
		var p targetEvent
		return m.Method == "Target.attachedToTarget" && json.Unmarshal(m.Params, &p) == nil && p.SessionID == session
	})
}

// letGo detaches from another's target. One that waits for its debuggers has to be told to go on
// first, or its page would hang.
func (r *relay) letGo(session string, p targetEvent) {
	if p.WaitingForDebugger {
		r.own(p.SessionID, "Runtime.runIfWaitingForDebugger", nil)
	}
	r.own(session, "Target.detachFromTarget", map[string]any{"sessionId": p.SessionID})
}

// own sends a command of the relay's own; its answer goes nowhere.
func (r *relay) own(session, method string, params any) {
	r.mu.Lock()
	r.next++
	id := r.next
	r.mu.Unlock()
	_ = writeMessage(r.up, message{ID: id, Method: method, Params: asJSON(params), SessionID: session})
}

func (r *relay) detached(_ message, p targetEvent) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.children[p.SessionID]
	delete(r.children, p.SessionID)
	return ok
}

// download takes a download event of the session's page. It is called on the platform's reader, so
// nothing in it may wait.
func (r *relay) download(m message) {
	r.mu.Lock()
	on := r.downloads
	m.SessionID = r.dlSession
	r.mu.Unlock()
	if !on {
		return
	}
	_ = r.say(m)
}
