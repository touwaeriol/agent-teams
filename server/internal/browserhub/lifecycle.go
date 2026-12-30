package browserhub

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// Why a browser is failed or waits (at_browsers.error).
var (
	whyDisk     = browsers.ErrDiskLow.Error()
	whyShare    = browsers.ErrShare.Error()
	whyStart    = msg.K("浏览器启动失败，请稍后再试")
	whyLost     = msg.K("浏览器意外退出了，再次使用时会重新启动")
	whyExternal = msg.K("连不上项目填写的浏览器地址")
)

// Ensure implements Browsers. A start goes on in the background: the answer comes when it settled or
// after Config.EnsureWait, then with phase starting. One that failed comes back with phase failed
// and its reason, not as an error.
func (h *Hub) Ensure(ctx context.Context, b browsers.Browser) (browsers.Browser, error) {
	if !h.Available(ctx) {
		return b, browsers.ErrUnavailable
	}
	if l := h.running(b.ID); l != nil && !h.moved(ctx, l) {
		b.Phase, b.Error = browsers.PhaseLive, ""
		return b, nil
	}
	b, err := h.placed(ctx, b)
	if err != nil {
		return b, err
	}
	work := h.bringUp
	if !b.External {
		waiting, err := browsers.Queued(ctx, h.Store.Pool)
		if err != nil {
			return b, err
		}
		if i := slices.IndexFunc(waiting, func(first browsers.Browser) bool { return first.Error != whyShare || first.UserID == b.UserID }); i >= 0 {
			work = func(b browsers.Browser) { h.queue(b, waiting[i].Error) } // others were first
		}
	}
	t := time.NewTimer(h.cfg.EnsureWait)
	defer t.Stop()
	select {
	case <-h.single(b, work):
	case <-t.C:
	case <-ctx.Done():
		return b, ctx.Err()
	}
	return browsers.ByID(ctx, h.Store.Pool, b.ID)
}

// placed settles where the project's browser starts, as its settings say now; one that runs stays there.
func (h *Hub) placed(ctx context.Context, b browsers.Browser) (browsers.Browser, error) {
	now, err := browsers.ByID(ctx, h.Store.Pool, b.ID)
	if err != nil {
		return b, err // closed meanwhile: what was started is still b's
	}
	if b = now; b.Kind != browsers.KindProject || b.Phase == browsers.PhaseLive {
		return b, nil
	}
	set, err := browsers.SettingsOf(ctx, h.Store.Pool, b.UserID, b.ProjectID)
	if err != nil || (set.ExternalAt != nil) == b.External {
		return b, err
	}
	_ = h.stopContainer(b) // what is left of it
	b.External = set.ExternalAt != nil
	return b, browsers.SetExternalUse(ctx, h.Store.Pool, b.ID, b.External)
}

// queue puts a browser at the end of the queue; one that waits already keeps its place.
func (h *Hub) queue(b browsers.Browser, why string) {
	if b.Phase != browsers.PhaseQueued {
		h.enqueue(b, time.Now(), why)
	}
	h.kick()
}

func (h *Hub) enqueue(b browsers.Browser, since time.Time, why string) {
	ctx, cancel := background()
	defer cancel()
	if err := browsers.Queue(ctx, h.Store.Pool, b.ID, since, why); err != nil {
		h.Log.Warn("browser not queued", "browser_id", b.ID, "err", err)
	}
	h.changed(b, "", true)
}

// start starts a browser unless it is being started; the channel closes when that has settled.
func (h *Hub) start(b browsers.Browser) <-chan struct{} { return h.single(b, h.bringUp) }

// single runs work on a browser that is not connected, one at a time per browser: who comes
// meanwhile waits for the same. work gets the row as it is by then: the caller's may be from the
// middle of another try.
func (h *Hub) single(b browsers.Browser, work func(browsers.Browser)) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if done := h.starts[b.ID]; done != nil {
		return done
	}
	done := make(chan struct{})
	h.starts[b.ID] = done
	go func() {
		if now, ok := h.stopped(b.ID); ok {
			work(now)
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.starts, b.ID)
		close(done)
		close(h.settled)
		h.settled = make(chan struct{})
	}()
	return done
}

// stopped is the row of an open browser that is not connected.
func (h *Hub) stopped(id string) (browsers.Browser, bool) {
	if h.running(id) != nil {
		return browsers.Browser{}, false
	}
	ctx, cancel := background()
	defer cancel()
	b, err := browsers.ByID(ctx, h.Store.Pool, id)
	if err != nil && !errors.Is(err, browsers.ErrNotFound) {
		h.Log.Warn("browser not read", "browser_id", id, "err", err)
	}
	return b, err == nil
}

// bringUp starts the container, connects to it and records what came of it.
func (h *Hub) bringUp(b browsers.Browser) {
	if b.Phase == browsers.PhaseLive && h.regained(b) {
		return
	}
	since := time.Now()
	if b.Phase == browsers.PhaseQueued {
		since = b.LastUsedAt // keeps its place when there is still no slot
	}
	if h.setPhase(b, browsers.PhaseStarting, "") != nil {
		return // closed meanwhile
	}
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	b, err := h.placed(ctx, b) // the setting may have changed while it waited
	if err == nil && !h.admit(ctx, b, since) {
		return
	}
	defer h.dismiss(b.ID)
	if err == nil {
		err = h.launch(ctx, b)
	}
	switch {
	case err == nil:
		err = h.connect(ctx, b)
	case errors.Is(err, browsers.ErrFull):
		h.enqueue(b, since, "")
		return
	case errors.Is(err, browsers.ErrDiskLow):
		h.enqueue(b, since, whyDisk)
		return
	}
	if err == nil {
		return
	}
	h.Log.Warn("browser did not start", "browser_id", b.ID, "external", b.External, "err", err)
	_ = h.stopContainer(b)
	h.dismiss(b.ID)
	if errors.Is(h.setPhase(b, browsers.PhaseFailed, whyFailed(b, err)), browsers.ErrNotFound) {
		h.goneMeanwhile(b)
	}
}

// goneMeanwhile: the start may have made a deleted project's profile anew. A project that is still
// there keeps its own.
func (h *Hub) goneMeanwhile(b browsers.Browser) {
	if b.Kind != browsers.KindProject || b.External {
		return
	}
	ctx, cancel := background()
	defer cancel()
	if err := browsers.ProfileLeft(ctx, h.Store.Pool, b.ProjectID); err != nil {
		h.Log.Warn("browser profile of a deleted project not noted", "project_id", b.ProjectID, "err", err)
	}
	h.dropProfiles()
}

// admit lets a browser start unless its user runs as many as one may; then it is queued. An admitted
// one counts until dismiss: a row says "starting" before anything was started.
func (h *Hub) admit(ctx context.Context, b browsers.Browser, since time.Time) bool {
	h.shareMu.Lock()
	defer h.shareMu.Unlock()
	if h.shareFull(ctx, b) {
		h.enqueue(b, since, whyShare)
		return false
	}
	if !b.External {
		h.admitted[b.ID] = b.UserID
	}
	return true
}

func (h *Hub) dismiss(id string) {
	h.shareMu.Lock()
	defer h.shareMu.Unlock()
	delete(h.admitted, id)
}

// shareFull is called under shareMu.
func (h *Hub) shareFull(ctx context.Context, b browsers.Browser) bool {
	if b.External {
		return false
	}
	ids, err := browsers.Up(ctx, h.Store.Pool, b.UserID)
	if err != nil {
		h.Log.Warn("a user's running browsers not counted", "browser_id", b.ID, "err", err)
	}
	up := map[string]bool{}
	for _, id := range ids {
		up[id] = true
	}
	for id, user := range h.admitted {
		if user == b.UserID {
			up[id] = true
		}
	}
	delete(up, b.ID)
	return len(up) >= h.cfg.MaxPerUser
}

func whyFailed(b browsers.Browser, err error) string {
	switch {
	case errors.Is(err, browsers.ErrUnavailable):
		return browsers.ErrUnavailable.Error()
	case errors.Is(err, errExternalOff):
		return errExternalOff.Error()
	case b.External:
		return whyExternal
	}
	return whyStart
}

func (h *Hub) launch(ctx context.Context, b browsers.Browser) error {
	if b.External {
		return nil
	}
	spec, err := h.spec(b)
	if err != nil {
		return err
	}
	return h.Service.Start(ctx, b.ID, spec)
}

func (h *Hub) spec(b browsers.Browser) (browsers.Spec, error) {
	proxy, err := b.ProxyURL(h.Vault)
	if err != nil {
		return browsers.Spec{}, err
	}
	s := browsers.Spec{Lang: b.Setup.Language, TZ: b.Setup.Timezone, Width: b.Setup.Width, Height: b.Setup.Height,
		Mobile: b.Setup.Device == "phone", Proxy: proxy}
	if b.Kind == browsers.KindProject {
		s.Profile = browsers.Profile(b.ProjectID)
	}
	return s, nil
}

// connect opens the platform's connection to a browser that runs and marks it live.
func (h *Hub) connect(ctx context.Context, b browsers.Browser) error {
	ctx, cancel := context.WithTimeout(ctx, attachTimeout)
	defer cancel()
	address, err := h.address(ctx, b)
	if err != nil {
		return err
	}
	ws, err := h.dialCDP(ctx, b, address)
	if err != nil {
		return err
	}
	l := newLive(h, b, ws)
	l.address = address
	if err := l.setUp(ctx); err != nil {
		l.shut()
		return fmt.Errorf("set up: %w", err)
	}
	h.mu.Lock()
	h.live[b.ID] = l
	h.mu.Unlock()
	if err := h.setPhase(b, browsers.PhaseLive, ""); err != nil { // closed meanwhile
		h.mu.Lock()
		delete(h.live, b.ID)
		h.mu.Unlock()
		l.shut()
		return err
	}
	go h.whenGone(l)
	go h.moved(context.Background(), l) // the address may have changed while this one was connected to
	return nil
}

// address is where an external browser is, as the project's settings say now; "" for a container.
func (h *Hub) address(ctx context.Context, b browsers.Browser) (string, error) {
	if !b.External {
		return "", nil
	}
	return browsers.External(ctx, h.Store.Pool, h.Vault, b.UserID, b.ProjectID)
}

// dialCDP connects to the browser-level endpoint, wherever the browser runs.
func (h *Hub) dialCDP(ctx context.Context, b browsers.Browser, address string) (*websocket.Conn, error) {
	if !b.External {
		return h.Service.CDP(ctx, b.ID)
	}
	return h.dialExternal(ctx, address)
}

// ExternalChanged implements Browsers.
func (h *Hub) ExternalChanged(ctx context.Context, userID, projectID string) {
	b, err := browsers.OfProject(ctx, h.Store.Pool, userID, projectID)
	if err != nil {
		return // it has none
	}
	if l := h.running(b.ID); l != nil {
		h.moved(ctx, l)
	}
}

// moved lets go of an external browser that is not at the project's address any more. A container goes
// on until it is closed, also when the project names an address of its own. It waits for a start that
// goes on, so nothing in single may call it.
func (h *Hub) moved(ctx context.Context, l *live) bool {
	address, err := h.address(ctx, l.b)
	if err != nil || address == l.address {
		return false
	}
	h.mu.Lock()
	if starting := h.starts[l.b.ID]; starting != nil {
		h.mu.Unlock()
		<-starting
		h.mu.Lock()
	}
	mine := h.live[l.b.ID] == l
	if mine {
		delete(h.live, l.b.ID)
	}
	h.mu.Unlock()
	if !mine {
		return true
	}
	l.closeOwned()
	l.shut()
	<-h.single(l.b, func(b browsers.Browser) {
		if b.Phase == browsers.PhaseLive {
			_ = h.setPhase(b, browsers.PhaseIdle, "")
		}
	})
	return true
}

// whenGone looks after a browser whose connection broke by itself (the browser service restarted,
// Chrome died).
func (h *Hub) whenGone(l *live) {
	<-l.done()
	h.mu.Lock()
	if h.live[l.b.ID] == l {
		delete(h.live, l.b.ID)
	}
	h.mu.Unlock()
	if l.shut() {
		return // on purpose
	}
	h.Log.Info("browser connection lost", "browser_id", l.b.ID)
	h.single(l.b, h.regain)
}

// regain connects to a browser again that should still run, or records that it is lost.
func (h *Hub) regain(b browsers.Browser) {
	if !h.regained(b) {
		h.lost(b)
	}
}

const regainTries = 15

func (h *Hub) regained(b browsers.Browser) bool {
	for try := range regainTries {
		if try > 0 {
			time.Sleep(h.cfg.Reconnect)
		}
		err := h.revive(b)
		if err == nil {
			err = h.connect(context.Background(), b)
		}
		if err == nil {
			return true
		}
		if errors.Is(err, browsers.ErrNotFound) || b.External {
			return false
		}
	}
	return false
}

// revive reports whether the browser's container is there (ErrNotFound: it is not; an external one: it
// may). One with a proxy fails when the browser service restarts, which kept the proxy in memory
// only: started again as it is, never stopped first, it goes on where it was.
func (h *Hub) revive(b browsers.Browser) error {
	if b.External {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	list, err := h.Service.List(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(i browsers.Instance) bool { return i.ID == b.ID })
	switch {
	case i >= 0 && list[i].Phase == string(browsers.PhaseLive):
		return nil
	case i >= 0 && list[i].Phase == string(browsers.PhaseFailed) && b.Setup.Proxy != "":
		return h.launch(ctx, b)
	}
	return browsers.ErrNotFound
}

// lost records a browser that ended by itself, unless somebody closed or restarted it meanwhile.
func (h *Hub) lost(b browsers.Browser) {
	ctx, cancel := background()
	defer cancel()
	now, err := browsers.ByID(ctx, h.Store.Pool, b.ID)
	if err != nil || now.Phase != browsers.PhaseLive {
		return
	}
	_ = h.stopContainer(b)
	_ = h.setPhase(b, browsers.PhaseFailed, whyLost)
}

// setPhase records a phase and tells the pages; the tabs go with the container.
func (h *Hub) setPhase(b browsers.Browser, p browsers.Phase, why string) error {
	ctx, cancel := background()
	defer cancel()
	if p != browsers.PhaseLive {
		if err := browsers.DropTabs(ctx, h.Store.Pool, b.ID); err != nil {
			h.Log.Warn("browser tabs not dropped", "browser_id", b.ID, "err", err)
		}
	}
	err := browsers.SetPhase(ctx, h.Store.Pool, b.ID, p, why)
	if err != nil {
		if !errors.Is(err, browsers.ErrNotFound) {
			h.Log.Warn("browser phase", "browser_id", b.ID, "phase", p, "err", err)
		}
		return err
	}
	h.changed(b, "", true)
	if p == browsers.PhaseIdle || p == browsers.PhaseFailed {
		h.kick() // only now its place in the user's share is free
	}
	return nil
}

// halt disconnects a browser and stops its container.
func (h *Hub) halt(b browsers.Browser) error {
	h.mu.Lock()
	l := h.live[b.ID]
	delete(h.live, b.ID)
	h.mu.Unlock()
	if l != nil {
		if b.External {
			l.closeOwned()
		}
		l.shut()
	}
	return h.stopContainer(b)
}

func (h *Hub) stopContainer(b browsers.Browser) error {
	if b.External {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	err := h.Service.Stop(ctx, b.ID)
	if err != nil {
		h.Log.Warn("browser not stopped; the cleanup job tries again", "browser_id", b.ID, "err", err)
	}
	h.kick()
	return err
}

// Close implements Browsers.
func (h *Hub) Close(ctx context.Context, b browsers.Browser) error {
	err := browsers.Close(ctx, h.Store.Pool, b.UserID, b.ID)
	if err != nil {
		return err
	}
	_ = h.halt(b)
	h.changed(b, "", true)
	return nil
}

// ForgetProfile implements Browsers. An external browser keeps its cookies: they are not the
// platform's to delete, only the list of sites goes.
func (h *Hub) ForgetProfile(ctx context.Context, userID, projectID string) error {
	if !h.Available(ctx) {
		return browsers.ErrUnavailable
	}
	b, err := browsers.OfProject(ctx, h.Store.Pool, userID, projectID)
	if err == nil && b.Phase != browsers.PhaseIdle {
		if err := h.halt(b); err != nil {
			return err
		}
		_ = h.setPhase(b, browsers.PhaseIdle, "")
	}
	if err != nil && !errors.Is(err, browsers.ErrNotFound) {
		return err
	}
	if err := h.Service.DeleteProfile(ctx, browsers.Profile(projectID)); err != nil {
		return err
	}
	return browsers.ForgetSites(ctx, h.Store.Pool, userID, projectID)
}

// ProjectGone removes what a deleted project leaves with the browser service. What fails now (its
// container may still run) the cleanup job does.
func (h *Hub) ProjectGone(projectID string) {
	if !h.Offered() {
		return
	}
	h.mu.Lock()
	var own []browsers.Browser
	for _, l := range h.live {
		if l.b.ProjectID == projectID {
			own = append(own, l.b)
		}
	}
	h.mu.Unlock()
	for _, b := range own {
		_ = h.halt(b)
	}
	h.dropProfiles()
}

// dropProfiles removes the profiles of deleted projects and users.
func (h *Hub) dropProfiles() {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	left, err := browsers.LeftProfiles(ctx, h.Store.Pool)
	if err != nil {
		h.Log.Warn("browser profiles of deleted projects", "err", err)
	}
	for _, id := range left {
		err := h.Service.DeleteProfile(ctx, browsers.Profile(id))
		if err == nil {
			err = browsers.ProfileGone(ctx, h.Store.Pool, id)
		}
		if err != nil {
			h.Log.Warn("browser profile of a deleted project not removed yet", "project_id", id, "err", err)
		}
	}
}

// runQueue starts queued browsers in their order whenever a slot may be free.
func (h *Hub) runQueue(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.wake:
		}
		if err := h.startQueued(ctx); err != nil && ctx.Err() == nil {
			h.Log.Warn("queued browsers", "err", err)
		}
	}
}

func (h *Hub) startQueued(ctx context.Context) error {
	waiting, err := browsers.Queued(ctx, h.Store.Pool)
	if err != nil || len(waiting) == 0 || !h.Available(ctx) {
		return err
	}
	for _, b := range waiting {
		if b.Error == whyShare && h.shareStillFull(ctx, b) {
			continue // its user's own matter: others need not wait for it
		}
		select {
		case <-h.start(b):
		case <-ctx.Done():
			return nil
		}
		now, err := browsers.ByID(ctx, h.Store.Pool, b.ID)
		if err == nil && now.Phase == browsers.PhaseQueued && now.Error != whyShare {
			return nil // still full
		}
	}
	return nil
}

func (h *Hub) shareStillFull(ctx context.Context, b browsers.Browser) bool {
	h.shareMu.Lock()
	defer h.shareMu.Unlock()
	return h.shareFull(ctx, b)
}

// Sweep brings the rows and the containers in line and stops what nobody uses (the job browsers).
func (h *Hub) Sweep(ctx context.Context) (string, error) {
	if !h.Available(ctx) {
		return "", nil
	}
	list, err := h.Service.List(ctx) // before the rows: one that starts now is in neither or in both
	if err != nil {
		return "", err
	}
	rows, err := browsers.Open(ctx, h.Store.Pool)
	if err != nil {
		return "", err
	}
	asked, err := browsers.Asked(ctx, h.Store.Pool)
	if err != nil {
		return "", err
	}
	waits := map[string]bool{}
	for _, id := range asked {
		waits[id] = true
	}
	up := map[string]bool{}
	for _, i := range list {
		up[i.ID] = true
	}
	known := map[string]bool{}
	idle, orphans := 0, 0
	for _, b := range rows {
		known[b.ID] = true
		if up[b.ID] && h.leftover(b) {
			orphans++
		}
		h.settle(b)
		if !waits[b.ID] && h.goIdle(b) {
			idle++
		}
	}
	for _, i := range list {
		if !known[i.ID] {
			orphans++
			_ = h.stopContainer(browsers.Browser{ID: i.ID})
		}
	}
	h.dropProfiles()
	ended := h.sweepEnded(ctx)
	h.kick()
	return summary(idle, orphans, ended), nil
}

func summary(idle, orphans, ended int) string {
	var parts []string
	for _, p := range []struct {
		n    int
		what string
	}{{idle, "闲置关闭"}, {orphans, "清理无主容器"}, {ended, "收尾已结束的任务"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", p.what, p.n))
		}
	}
	return strings.Join(parts, "，")
}

// leftover stops the container of a browser that should have none: stopping it failed before. Not one
// that is being started.
func (h *Hub) leftover(b browsers.Browser) bool {
	spare := func(b browsers.Browser) bool {
		return b.External || b.Phase == browsers.PhaseIdle || b.Phase == browsers.PhaseFailed
	}
	if !spare(b) {
		return false
	}
	stop := func(browsers.Browser) { _ = h.stopContainer(browsers.Browser{ID: b.ID}) }
	if h.running(b.ID) != nil { // an external one, elsewhere
		stop(b)
		return true
	}
	<-h.single(b, func(now browsers.Browser) {
		if spare(now) {
			stop(now)
		}
	})
	return true
}

// settle makes a row and its container agree: after a restart of the console the browsers that run
// are taken over, and one whose container is gone is lost.
func (h *Hub) settle(b browsers.Browser) {
	h.mu.Lock()
	busy := h.live[b.ID] != nil || h.starts[b.ID] != nil
	h.mu.Unlock()
	if busy || (b.Phase != browsers.PhaseLive && b.Phase != browsers.PhaseStarting) {
		return
	}
	if b.Phase == browsers.PhaseStarting {
		h.start(b) // the console restarted in the middle; a container that runs is only connected to
		return
	}
	h.single(b, h.regain)
}

// goIdle stops a live browser nobody used for Config.IdleAfter.
func (h *Hub) goIdle(b browsers.Browser) bool {
	l := h.running(b.ID)
	if l == nil {
		return false
	}
	used, inUse := l.usage(time.Now())
	if used.Sub(b.LastUsedAt) > 30*time.Second {
		ctx, cancel := background()
		defer cancel()
		if err := browsers.Used(ctx, h.Store.Pool, b.ID, used); err != nil {
			h.Log.Warn("browser use not recorded", "browser_id", b.ID, "err", err)
		}
	}
	if inUse || time.Since(used) < h.cfg.IdleAfter {
		return false
	}
	if h.halt(b) != nil {
		return false
	}
	return h.setPhase(b, browsers.PhaseIdle, "") == nil
}

// sweepEnded finishes what ThreadEnded and sessionCut missed (a restart in between).
func (h *Hub) sweepEnded(ctx context.Context) int {
	n := 0
	ended, err := browsers.EndedConversations(ctx, h.Store.Pool)
	if err != nil {
		h.Log.Warn("browsers of ended tasks", "err", err)
	}
	for _, id := range ended {
		h.endConversation(ctx, id)
		n++
	}
	left, err := browsers.LeftoverTabs(ctx, h.Store.Pool)
	if err != nil {
		h.Log.Warn("browser tabs of ended sessions", "err", err)
	}
	for _, t := range left {
		h.dropTab(ctx, t)
	}
	return n
}

// ConversationEnded closes an ended task's or session's own browsers and its tabs in the project's.
func (h *Hub) ConversationEnded(ctx context.Context, conversationID string) {
	h.endConversation(context.WithoutCancel(ctx), conversationID)
}

func (h *Hub) endConversation(ctx context.Context, id string) {
	own, err := browsers.OwnOfConversation(ctx, h.Store.Pool, id)
	if err != nil {
		h.Log.Warn("browsers of an ended task", "conversation_id", id, "err", err)
	}
	for _, b := range own {
		if err := h.Close(ctx, b); err != nil && !errors.Is(err, browsers.ErrNotFound) {
			h.Log.Warn("browser of an ended task not closed", "browser_id", b.ID, "err", err)
		}
	}
	tabs, err := browsers.ConversationTabs(ctx, h.Store.Pool, id)
	if err != nil {
		h.Log.Warn("browser tabs of an ended task", "conversation_id", id, "err", err)
	}
	for _, t := range tabs {
		h.dropTab(ctx, t)
	}
}

// dropTab closes a tab if its browser runs, and forgets it.
func (h *Hub) dropTab(ctx context.Context, t browsers.Tab) {
	if err := h.CloseTab(ctx, t.BrowserID, t.TargetID); err == nil {
		return
	}
	if h.running(t.BrowserID) != nil {
		return // the next sweep tries again
	}
	if err := browsers.DropTab(ctx, h.Store.Pool, t.BrowserID, t.TargetID); err != nil {
		h.Log.Warn("browser tab not forgotten", "browser_id", t.BrowserID, "err", err)
	}
}
