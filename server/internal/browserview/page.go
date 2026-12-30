package browserview

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"

	"github.com/touwaeriol/agent-teams/server/internal/browserhub"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// The picture: its size until the page says how large it shows it, its limits and its quality.
const (
	defaultWidth, defaultHeight = 1280, 800
	minSide, maxSide            = 64, 3840
	jpegQuality                 = 60
)

type screencastFrame struct {
	Data     []byte `json:"data"` // base64 in the event
	Metadata struct {
		OffsetTop       float32 `json:"offsetTop"`
		PageScaleFactor float32 `json:"pageScaleFactor"`
		DeviceWidth     float32 `json:"deviceWidth"`
		DeviceHeight    float32 `json:"deviceHeight"`
	} `json:"metadata"`
	SessionID int `json:"sessionId"`
}

// navigations are the events after which address, title or history may be others.
var navigations = map[string]bool{"Page.frameNavigated": true, "Page.navigatedWithinDocument": true, "Page.domContentEventFired": true,
	"Page.loadEventFired": true}

// events handles the page's events; true = they ended, the tab is gone.
func (v *view) events(ctx context.Context) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case e, ok := <-v.page.Events():
			if !ok {
				return ctx.Err() == nil
			}
			v.event(ctx, e)
		}
	}
}

func (v *view) event(ctx context.Context, e browserhub.Event) {
	switch e.Method {
	case "Page.screencastFrame":
		v.picture(ctx, e.Params)
	case "Page.frameStartedLoading", "Page.frameStoppedLoading":
		v.setLoading(e.Params, e.Method == "Page.frameStartedLoading")
	case "Page.javascriptDialogOpening":
		v.dialog(ctx, e.Params)
	default:
		if navigations[e.Method] {
			v.changed()
		}
	}
}

// picture acknowledges a frame at once, so Chrome's pace does not depend on the user's connection,
// and leaves it for send. Its own goroutine: the answer comes over the events this one reads.
func (v *view) picture(ctx context.Context, params json.RawMessage) {
	var f screencastFrame
	if json.Unmarshal(params, &f) != nil {
		return
	}
	go v.call(ctx, "Page.screencastFrameAck", map[string]int{"sessionId": f.SessionID})
	size, err := jpeg.DecodeConfig(bytes.NewReader(f.Data))
	if err != nil {
		return
	}
	m := f.Metadata
	frame := browsers.Frame{Width: uint16(size.Width), Height: uint16(size.Height), DeviceWidth: m.DeviceWidth, DeviceHeight: m.DeviceHeight,
		OffsetTop: m.OffsetTop, PageScale: m.PageScaleFactor, JPEG: f.Data}.Encode()
	v.mu.Lock()
	v.frame = frame
	v.mu.Unlock()
	poke(v.wake)
}

// setLoading follows the page itself, whose frame has the tab's id; a frame inside it loads unseen.
func (v *view) setLoading(params json.RawMessage, loading bool) {
	var p struct {
		FrameID string `json:"frameId"`
	}
	if json.Unmarshal(params, &p) != nil || p.FrameID != v.opts.TargetID {
		return
	}
	v.mu.Lock()
	v.loading = loading
	v.mu.Unlock()
	v.changed()
}

// dialog answers the page's alert, confirm or prompt in the user's own tab: the picture does not
// show it and the page stands still until someone does. In an employee's tab that is the employee.
func (v *view) dialog(ctx context.Context, params json.RawMessage) {
	var p struct{ Type, Message string }
	if !v.opts.OwnTab || json.Unmarshal(params, &p) != nil {
		return
	}
	said := clip(p.Message)
	accept := p.Type == "alert" || p.Type == "beforeunload"
	go v.call(ctx, "Page.handleJavaScriptDialog", map[string]bool{"accept": accept})
	switch p.Type {
	case "alert":
		v.refuse("dialog", msg.T("网页提示：{text}", "text", said))
	case "confirm", "prompt":
		v.refuse("dialog", msg.T("网页要你确认，这里还不能回答，已经取消：{text}", "text", said))
	}
}

// maxDialogText is how much of a dialog's text the user is told.
const maxDialogText = 300

func clip(s string) string {
	if r := []rune(s); len(r) > maxDialogText {
		return string(r[:maxDialogText]) + "…"
	}
	return s
}

// resize restarts the screencast for the size the picture is shown at.
func (v *view) resize(ctx context.Context, width, height int) {
	width, height = min(max(width, minSide), maxSide), min(max(height, minSide), maxSide)
	if width == v.width && height == v.height {
		return
	}
	if v.width > 0 {
		v.call(ctx, "Page.stopScreencast", nil)
	}
	v.width, v.height = width, height
	v.call(ctx, "Page.startScreencast", map[string]any{"format": "jpeg", "quality": jpegQuality, "maxWidth": width, "maxHeight": height})
}

// history is Page.getNavigationHistory.
type history struct {
	Current int `json:"currentIndex"`
	Entries []struct {
		ID    int    `json:"id"`
		URL   string `json:"url"`
		Title string `json:"title"`
	} `json:"entries"`
}

func (v *view) history(ctx context.Context) (history, bool) {
	var h history
	ok := v.do(ctx, "Page.getNavigationHistory", callTimeout, func(ctx context.Context) error {
		return v.page.Call(ctx, "Page.getNavigationHistory", nil, &h)
	})
	return h, ok && h.Current >= 0 && h.Current < len(h.Entries)
}

// watchState sends the tab's state when it changed: at once after a navigation, else within stateEvery.
func (v *view) watchState(ctx context.Context) {
	go every(ctx, stateEvery, func() bool { v.changed(); return true })
	for {
		select {
		case <-ctx.Done():
			return
		case <-v.refresh:
			v.updateState(ctx)
		}
	}
}

func (v *view) updateState(ctx context.Context) {
	h, ok := v.history(ctx)
	if !ok {
		return
	}
	at := h.Entries[h.Current]
	v.mu.Lock()
	defer v.mu.Unlock()
	v.url = at.URL
	next := browsers.ViewMessage{Type: browsers.ViewState, URL: browsers.ShownURL(at.URL), Title: at.Title, Loading: v.loading,
		CanBack: h.Current > 0, CanForward: h.Current < len(h.Entries)-1}
	if next == v.state {
		return
	}
	v.state = next
	v.messages = append(v.messages, next)
	poke(v.wake)
}

// address is where the tab is now, as the browser has it.
func (v *view) address() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.url
}
