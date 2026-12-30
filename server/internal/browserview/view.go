// Package browserview is the live view of a browser tab (docs/v2/browser.md §7): Chrome's screencast
// to the user's page as binary frames, the tab's state as JSON, and the user's mouse, keyboard and
// navigation back. Each view has its own CDP session, so several people can watch one tab.
package browserview

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browserhub"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// Timing; variables so that tests can shorten them.
var (
	PingEvery    = 30 * time.Second
	writeTimeout = 30 * time.Second
	// stateEvery re-reads the tab's state: no CDP event tells a page changed its title.
	stateEvery = 2 * time.Second
	stopWithin = 2 * time.Second
)

// maxWaiting is how many messages wait for a slow user before refusals are dropped.
const maxWaiting = 16

// Options are what a view needs besides the connection and the page.
type Options struct {
	Log *slog.Logger
	// TargetID is the tab's.
	TargetID string
	// OwnTab: the user opened the tab, so nobody else answers its dialogs.
	OwnTab bool
	// Used is called while the user operates the page, at most once per PingEvery.
	Used func(ctx context.Context)
	// Allowed reports whether the user is still signed in; nil = yes. Asked every PingEvery.
	Allowed func(ctx context.Context) bool
	// Closed says why the page went away: a Closed* code.
	Closed func(ctx context.Context) string
}

// view is one running live view.
type view struct {
	conn *websocket.Conn
	page browserhub.Page
	log  *slog.Logger
	opts Options

	mu       sync.Mutex
	frame    []byte // the newest one not sent yet
	messages []browsers.ViewMessage
	state    browsers.ViewMessage // the last one queued
	loading  bool
	url      string // as the browser has it (state's is ShownURL)
	used     bool

	wake    chan struct{} // something to send
	refresh chan struct{} // the state may have changed
	width   int           // the picture's limits, by the input goroutine only
	height  int
}

// Serve runs the view until the user leaves or the tab goes away; it closes both ends.
func Serve(ctx context.Context, conn *websocket.Conn, page browserhub.Page, o Options) {
	v := &view{conn: conn, page: page, log: o.Log, opts: o, wake: make(chan struct{}, 1), refresh: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(ctx)
	defer page.Close()
	defer conn.CloseNow()
	conn.SetReadLimit(browsers.MaxInput)

	var wg sync.WaitGroup
	run := func(fn func(context.Context)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer cancel()
			fn(ctx)
		}()
	}
	run(func(ctx context.Context) {
		if v.events(ctx) {
			v.goodbye(ctx) // before ctx ends: ending a read closes the connection
		}
	})
	run(v.send)
	run(v.watchState)
	run(v.keepAlive)
	run(v.receive)
	wg.Wait()

	end, done := context.WithTimeout(context.WithoutCancel(ctx), stopWithin)
	defer done()
	_ = page.Call(end, "Page.stopScreencast", nil, nil)
}

// goodbye tells the user why the page went away.
func (v *view) goodbye(ctx context.Context) {
	v.write(ctx, browsers.ViewMessage{Type: browsers.ViewClosed, Code: v.opts.Closed(ctx)})
	_ = v.conn.Close(websocket.StatusNormalClosure, "")
}

// receive reads the user's input; a second goroutine does it in order, so that leaving is noticed
// while the page is slow.
func (v *view) receive(ctx context.Context) {
	queue := make(chan browsers.ViewInput, 256)
	done := make(chan struct{})
	go func() {
		defer close(done)
		v.perform(ctx, queue)
	}()
	defer func() { <-done }()
	defer close(queue)
	for {
		kind, raw, err := v.conn.Read(ctx)
		if err != nil {
			return
		}
		in, err := browsers.ParseInput(raw)
		if kind != websocket.MessageText || err != nil {
			v.refuse("bad_input", msg.T("看不懂这个操作，请刷新页面"))
			continue
		}
		if in.Type == browsers.InputMouse && in.Action == "move" && len(queue) >= queuedMoves {
			continue
		}
		select {
		case queue <- in:
		case <-ctx.Done():
			return
		}
	}
}

func (v *view) perform(ctx context.Context, queue <-chan browsers.ViewInput) {
	v.call(ctx, "Page.enable", nil)
	v.resize(ctx, defaultWidth, defaultHeight)
	v.changed()
	for in := range queue {
		if ctx.Err() != nil {
			continue // the user left: what is still queued is dropped
		}
		if in.Type != browsers.InputSize {
			v.markUsed()
		}
		inputs[in.Type](v, ctx, in)
	}
}

func (v *view) markUsed() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.used = true
}

// keepAlive notices a user who is gone without a goodbye or signed out, and reports use.
func (v *view) keepAlive(ctx context.Context) {
	every(ctx, PingEvery, func() bool {
		v.mu.Lock()
		used := v.used
		v.used = false
		v.mu.Unlock()
		if used && v.opts.Used != nil {
			v.opts.Used(ctx)
		}
		if v.opts.Allowed != nil && !v.opts.Allowed(ctx) {
			_ = v.conn.Close(websocket.StatusPolicyViolation, "signed out")
			return false
		}
		pctx, cancel := context.WithTimeout(ctx, PingEvery)
		defer cancel()
		return v.conn.Ping(pctx) == nil
	})
}

// every calls fn until it returns false or ctx ends.
func every(ctx context.Context, d time.Duration, fn func() bool) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if !fn() {
				return
			}
		}
	}
}

// send writes what is waiting: messages in order, then the newest frame. A user who cannot keep up
// misses the frames between.
func (v *view) send(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-v.wake:
		}
		messages, frame := v.take()
		for _, m := range messages {
			if !v.write(ctx, m) {
				return
			}
		}
		if frame != nil && !v.writeRaw(ctx, websocket.MessageBinary, frame) {
			return
		}
	}
}

func (v *view) take() ([]browsers.ViewMessage, []byte) {
	v.mu.Lock()
	defer v.mu.Unlock()
	messages, frame := v.messages, v.frame
	v.messages, v.frame = nil, nil
	return messages, frame
}

func (v *view) write(ctx context.Context, m browsers.ViewMessage) bool {
	raw, err := json.Marshal(m)
	return err == nil && v.writeRaw(ctx, websocket.MessageText, raw)
}

func (v *view) writeRaw(ctx context.Context, kind websocket.MessageType, raw []byte) bool {
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return v.conn.Write(ctx, kind, raw) == nil
}

// refuse tells the user why the last input did nothing.
func (v *view) refuse(code string, why msg.Text) {
	v.mu.Lock()
	if len(v.messages) < maxWaiting {
		v.messages = append(v.messages, browsers.ViewMessage{Type: browsers.ViewError, Code: code, Message: why.String(), Text: &why})
	}
	v.mu.Unlock()
	poke(v.wake)
}

func (v *view) changed() { poke(v.refresh) }

func poke(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default: // already due
	}
}

// Refuse ends a view whose page could not be reached, the way one that lost it ends.
func Refuse(ctx context.Context, conn *websocket.Conn, code string) {
	v := &view{conn: conn, opts: Options{Closed: func(context.Context) string { return code }}}
	v.goodbye(ctx)
	conn.CloseNow()
}
