package browserhub

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// A page's requests to localhost are sent to the name of its owner's node before they leave the
// page, so that nodes keep apart cookies, storage and cache. What slips through (a service worker)
// the proxy judges by its Origin and Referer (loopback.go).

var localPatterns = func() []map[string]string {
	var out []map[string]string
	for _, scheme := range []string{"http://", "https://"} {
		for _, host := range []string{"localhost", "127.0.0.1", "[[]::1[]]"} {
			out = append(out, map[string]string{"urlPattern": scheme + host + ":*"}, map[string]string{"urlPattern": scheme + host + "/*"})
		}
	}
	return out
}()

// socketScript renames localhost in the WebSocket addresses of a node's local pages: CDP cannot
// change them on the way.
const socketScript = `(()=>{const h=location.hostname;if(!h.endsWith(".localhost"))return;const W=WebSocket;` +
	`globalThis.WebSocket=new Proxy(W,{construct(t,[u,...a],n){try{const x=new URL(u,location.href);` +
	`if(/^(localhost|127\.0\.0\.1|\[::1\])$/.test(x.hostname)){x.hostname=h;u=x.href}}catch{}` +
	`return Reflect.construct(t,[u,...a],n)}})})()`

func (l *live) watchLocalhost(session string) {
	l.cdp.post(session, "Fetch.enable", map[string]any{"patterns": localPatterns})
	l.cdp.post(session, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": socketScript, "runImmediately": true})
}

type pausedRequest struct {
	RequestID    string
	Request      struct{ URL string }
	ResourceType string
}

// paused answers a request to localhost that waits in the page.
func (l *live) paused(m message) {
	var p pausedRequest
	if json.Unmarshal(m.Params, &p) != nil {
		return
	}
	l.mu.Lock()
	root := l.sessions[m.SessionID]
	l.mu.Unlock()
	if !bareLocal(hostOf(p.Request.URL)) { // localhost.example.com
		l.cdp.post(m.SessionID, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID})
		return
	}
	go l.rename(m.SessionID, root, p) // it may have to wait for an owner
}

func (l *live) rename(session, root string, p pausedRequest) {
	ctx, cancel := background()
	defer cancel()
	l.await(ctx, ownerWait, func() bool { t := l.tabs[root]; return t == nil || t.owned })
	owner, _ := l.ownerOf(root)
	label := l.labelFor(ctx, owner)
	switch {
	case label == "":
		l.cdp.post(session, "Fetch.failRequest", map[string]any{"requestId": p.RequestID, "errorReason": "BlockedByClient"})
	case p.ResourceType == "Document": // a redirect: the address of the page has to change
		l.cdp.post(session, "Fetch.fulfillRequest", map[string]any{"requestId": p.RequestID, "responseCode": http.StatusTemporaryRedirect,
			"responseHeaders": []map[string]string{{"name": "Location", "value": withLabel(p.Request.URL, label)}}})
	default:
		l.cdp.post(session, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID, "url": withLabel(p.Request.URL, label)})
	}
}

// labelFor is the host label localhost means in a tab: its employee's node; in the user's own tab
// the node of the task's employees when they are all on one. "" = cannot tell.
func (l *live) labelFor(ctx context.Context, owner browsers.Tab) string {
	if owner.SessionID != nil {
		e, err := l.hub.recentEmployee(ctx, *owner.SessionID)
		if err != nil || e.NodeID == "" {
			return ""
		}
		return e.label()
	}
	label := ""
	for _, e := range l.employees(ctx) {
		switch {
		case e.ConversationID != owner.ConversationID || e.label() == label:
		case label != "":
			return ""
		default:
			label = e.label()
		}
	}
	return label
}

// employees are the live sessions that use the browser: connected to it or with a tab in it.
func (l *live) employees(ctx context.Context) []employee {
	ids := map[string]bool{}
	l.mu.Lock()
	for r := range l.relays {
		ids[r.sess.ID] = true
	}
	for _, t := range l.tabs {
		if t.owned && t.owner.SessionID != nil {
			ids[*t.owner.SessionID] = true
		}
	}
	l.mu.Unlock()
	var out []employee
	for id := range ids {
		e, err := l.hub.recentEmployee(ctx, id)
		if err == nil && !e.Ended && e.NodeID != "" && e.UserID == l.b.UserID {
			out = append(out, e)
		}
	}
	return out
}

// nodeOf finds a session of the node with that host label among the ones using the browser. Only
// their nodes can be reached from it: this is what keeps a page from another's machine.
func (l *live) nodeOf(ctx context.Context, label string) (employee, bool) {
	if label == "" {
		return employee{}, false
	}
	for _, e := range l.employees(ctx) {
		if e.label() == label {
			return e, true
		}
	}
	return employee{}, false
}
