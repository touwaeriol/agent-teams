package browserview

import (
	"context"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// Limits of the user's input.
const (
	callTimeout     = 10 * time.Second // a page that hangs must not hold the view for ever
	navigateTimeout = 60 * time.Second // Page.navigate answers when the site does
	queuedMoves     = 8                // mouse moves are dropped while this many inputs wait
)

type mouseEvent struct {
	Type       string  `json:"type"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Modifiers  int     `json:"modifiers"`
	Button     string  `json:"button,omitempty"`
	Buttons    int     `json:"buttons"`
	ClickCount int     `json:"clickCount,omitempty"`
	DeltaX     float64 `json:"deltaX"`
	DeltaY     float64 `json:"deltaY"`
}

var mouseTypes = map[string]string{"move": "mouseMoved", "down": "mousePressed", "up": "mouseReleased"}

// buttonBits are MouseEvent.buttons.
var buttonBits = map[string]int{"left": 1, "right": 2, "middle": 4}

func mouseOf(in browsers.ViewInput) mouseEvent {
	e := mouseEvent{Type: mouseTypes[in.Action], X: in.X, Y: in.Y, Modifiers: in.Modifiers & allMods, Button: "none"}
	if bit, ok := buttonBits[in.Button]; ok {
		e.Button = in.Button
		if in.Action != "up" {
			e.Buttons = bit
		}
	}
	if in.Action != "move" {
		e.ClickCount = min(max(in.Clicks, 1), 3)
	}
	return e
}

// inputs are what each input of the user does (ParseInput let no other type through).
var inputs = map[string]func(*view, context.Context, browsers.ViewInput){
	browsers.InputMouse: func(v *view, ctx context.Context, in browsers.ViewInput) {
		v.call(ctx, "Input.dispatchMouseEvent", mouseOf(in))
	},
	browsers.InputWheel: func(v *view, ctx context.Context, in browsers.ViewInput) {
		v.call(ctx, "Input.dispatchMouseEvent", mouseEvent{Type: "mouseWheel", X: in.X, Y: in.Y, Modifiers: in.Modifiers & allMods,
			DeltaX: in.DX, DeltaY: in.DY})
	},
	browsers.InputKey: func(v *view, ctx context.Context, in browsers.ViewInput) {
		if e, ok := keyOf(in); ok {
			v.typed(ctx, "Input.dispatchKeyEvent", e)
		}
	},
	browsers.InputText: func(v *view, ctx context.Context, in browsers.ViewInput) {
		if in.Text != "" {
			v.typed(ctx, "Input.insertText", map[string]string{"text": in.Text})
		}
	},
	browsers.InputNavigate: (*view).navigate,
	browsers.InputBack:     func(v *view, ctx context.Context, _ browsers.ViewInput) { v.step(ctx, -1) },
	browsers.InputForward:  func(v *view, ctx context.Context, _ browsers.ViewInput) { v.step(ctx, 1) },
	browsers.InputReload:   func(v *view, ctx context.Context, _ browsers.ViewInput) { v.call(ctx, "Page.reload", nil) },
	browsers.InputSize: func(v *view, ctx context.Context, in browsers.ViewInput) {
		if in.Width > 0 && in.Height > 0 {
			v.resize(ctx, in.Width, in.Height)
		}
	},
}

// call sends a command; one that fails is only named in the log, its params may be what the user typed.
func (v *view) call(ctx context.Context, method string, params any) bool {
	return v.do(ctx, method, callTimeout, func(ctx context.Context) error { return v.page.Call(ctx, method, params, nil) })
}

func (v *view) typed(ctx context.Context, method string, params any) bool {
	return v.do(ctx, method, callTimeout, func(ctx context.Context) error { return v.page.Type(ctx, method, params) })
}

func (v *view) do(ctx context.Context, method string, limit time.Duration, fn func(context.Context) error) bool {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	err := fn(ctx)
	if err != nil {
		v.log.Debug("browser view: command failed", "method", method)
	}
	return err == nil
}

// navigate does not wait for the site, so the user can still stop at or leave a slow one.
func (v *view) navigate(ctx context.Context, in browsers.ViewInput) {
	url := browsers.NodeURL(in.URL, v.address())
	if err := browsers.CheckPageURL(url); err != nil {
		v.refuse("bad_url", msg.Of(err))
		return
	}
	go v.do(ctx, "Page.navigate", navigateTimeout, func(ctx context.Context) error {
		return v.page.Call(ctx, "Page.navigate", map[string]string{"url": url}, nil)
	})
}

// step goes back or forward in the tab's history; at its end nothing happens.
func (v *view) step(ctx context.Context, by int) {
	h, ok := v.history(ctx)
	if at := h.Current + by; ok && at >= 0 && at < len(h.Entries) {
		v.call(ctx, "Page.navigateToHistoryEntry", map[string]int{"entryId": h.Entries[at].ID})
	}
}
