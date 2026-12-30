package browserhub

import (
	"encoding/json"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// What an employee's CDP client may send (docs/v2/browser.md §8): commands with a rule here, and on a
// page's session those of pageDomains.

// verdict is what becomes of a command: an answer of the relay's own, or on to Chrome as it is now.
type verdict struct {
	result any    // answered with this
	refuse string // or with this error
}

var pass = verdict{}

func refuse(why string) verdict { return verdict{refuse: why} }
func answer(result any) verdict { return verdict{result: result} }

type rule func(r *relay, m *message) verdict

const (
	noTarget  = "No target with given id found" // Chrome's words: another's tab does not exist
	noSession = "Session with given id not found."
	noUpload  = "This file was not uploaded by this session"
	noLocal   = "localhost of your machine cannot be opened in the project's own (external) browser: switch with use_browser to a task browser"
	noFiles   = "Files cannot be uploaded to the project's own (external) browser: switch with use_browser to a task browser"
)

func allow(*relay, *message) verdict { return pass }

func done(*relay, *message) verdict { return answer(struct{}{}) }

// pageDomains stay within the page they are sent to. They are what agent-browser and Playwright use
// (TestAgentBrowserCommands, TestPlaywright), and Performance. Others reach past the page there too:
// Tracing and ServiceWorker tell of every tab, Storage and CacheStorage take any origin.
var pageDomains = map[string]bool{"Accessibility": true, "CSS": true, "DOM": true, "DOMSnapshot": true, "Debugger": true,
	"Emulation": true, "Fetch": true, "IO": true, "Input": true, "Log": true, "Network": true, "Page": true, "Performance": true,
	"Profiler": true, "Runtime": true, "WebMCP": true}

var rules = map[string]rule{
	"Browser.getVersion": allow,
	"Browser.close":      done, // the browser is shared: closing means disconnecting
	// The platform keeps the download setting; the events come through live.download.
	"Browser.setDownloadBehavior": wantDownloads,
	"Page.setDownloadBehavior":    done,
	"Browser.getWindowForTarget":  ownTarget,
	"Browser.getWindowBounds":     ownWindow,
	"Browser.setWindowBounds":     both(ownWindow, sharedWindow),
	"Browser.setContentsSize":     both(ownWindow, sharedWindow),
	"Browser.grantPermissions":    allow,
	"Browser.setPermission":       allow,

	"Target.setDiscoverTargets": tellTargets,
	"Target.getBrowserContexts": allow,
	"Target.getTargets":         allow, // the answer is filtered
	"Target.getTargetInfo":      ownTarget,
	"Target.activateTarget":     ownTarget,
	"Target.closeTarget":        ownTarget,
	"Target.setAutoAttach":      flat,
	"Target.attachToTarget":     both(ownTarget, flat),
	"Target.autoAttachRelated":  ownTarget,
	"Target.detachFromTarget":   ownChild,
	"Target.createTarget":       createTarget,

	"Storage.getCookies":   allow,
	"Storage.setCookies":   allow,
	"Storage.clearCookies": allow,

	"Page.navigate":               navigate,
	"DOM.setFileInputFiles":       ownFiles("files"),
	"Input.dispatchDragEvent":     ownFiles("data", "files"),
	"HeapProfiler.collectGarbage": allow, // a snapshot would hold the pages of the same process
}

// judge applies the rules to a command. It may change the command.
func (r *relay) judge(m *message) verdict {
	if m.SessionID != "" && !r.hasChild(m.SessionID) {
		return refuse(noSession)
	}
	if rule := rules[m.Method]; rule != nil {
		return rule(r, m)
	}
	domain, _, _ := strings.Cut(m.Method, ".")
	if m.SessionID == "" || !pageDomains[domain] {
		return refuse(clip(m.Method) + " is not allowed in a shared browser")
	}
	return pass
}

func both(a, b rule) rule {
	return func(r *relay, m *message) verdict {
		if v := a(r, m); v != pass {
			return v
		}
		return b(r, m)
	}
}

// ownTarget: the target named, if one is, must be the session's.
func ownTarget(r *relay, m *message) verdict {
	if id := field[string](m.params(), "targetId"); id != "" && !r.mine(id) {
		return refuse(noTarget)
	}
	return pass
}

// ownWindow: window ids are small numbers anybody can guess, so only those Chrome named for a tab of
// the session.
func ownWindow(r *relay, m *message) verdict {
	if !r.hasWindow(field[int64](m.params(), "windowId")) {
		return refuse("Browser window not found")
	}
	return pass
}

// sharedWindow: the tabs of several tasks may be in one window of the project's browser, whose size
// is nobody's to change; a page's own size is Emulation's.
func sharedWindow(r *relay, _ *message) verdict {
	if r.live.b.Kind == browsers.KindProject {
		return answer(struct{}{})
	}
	return pass
}

// tellTargets: on a page's session Chrome would tell of every tab, and nobody needs it there.
func tellTargets(_ *relay, m *message) verdict {
	if m.SessionID != "" {
		return answer(struct{}{})
	}
	return pass
}

func ownChild(r *relay, m *message) verdict {
	if !r.hasChild(field[string](m.params(), "sessionId")) {
		return refuse(noSession)
	}
	return pass
}

// flat: the old way of attaching wraps messages in messages, which the relay does not look into.
func flat(_ *relay, m *message) verdict {
	p := m.params()
	off := m.Method == "Target.setAutoAttach" && !field[bool](p, "autoAttach")
	if !off && !field[bool](p, "flatten") {
		return refuse(m.Method + " needs flatten: true")
	}
	return pass
}

func wantDownloads(r *relay, m *message) verdict {
	r.listenDownloads(field[bool](m.params(), "eventsEnabled"), m.SessionID)
	return answer(struct{}{})
}

func navigate(r *relay, m *message) verdict { return r.address(m) }

func createTarget(r *relay, m *message) verdict {
	if v := r.address(m, "forTab", "browserContextId"); v != pass {
		return v
	}
	r.creates()
	return pass
}

// address checks the url of a command and names the employee's node when it is localhost; drop are
// params left out.
func (r *relay) address(m *message, drop ...string) verdict {
	p := m.params()
	var url string
	if json.Unmarshal(p["url"], &url) != nil {
		return refuse(errBadURL.Error())
	}
	if url == "" && m.Method == "Target.createTarget" {
		url = "about:blank"
	}
	u, err := checkURL(url)
	if err != nil {
		return refuse(err.Error())
	}
	if bareLocal(u.Hostname()) || labelOf(u.Hostname()) != "" {
		if r.live.b.External {
			return refuse(noLocal)
		}
		url = withLabel(url, r.sess.label())
	}
	p["url"] = asJSON(url)
	for _, k := range drop {
		delete(p, k)
	}
	m.Params = asJSON(p)
	return pass
}

// ownFiles: the paths at that place in the params must be uploads of the session. Any other path
// would hand the page a file of the container.
func ownFiles(at ...string) rule {
	return func(r *relay, m *message) verdict {
		levels := []fields{m.params()}
		last := len(at) - 1
		for i, key := range at[:last] {
			levels = append(levels, field[fields](levels[i], key))
		}
		raw := levels[last][at[last]]
		if len(raw) == 0 {
			return pass
		}
		var paths []string
		if json.Unmarshal(raw, &paths) != nil {
			return refuse(noUpload)
		}
		if len(paths) > 0 && r.live.b.External {
			return refuse(noFiles)
		}
		for _, p := range paths {
			if !r.uploaded(p) {
				return refuse(noUpload)
			}
		}
		inner := asJSON(paths)
		for i := last; i >= 0; i-- { // the names inside, once each too
			levels[i][at[i]] = inner
			inner = asJSON(levels[i])
		}
		m.Params = inner
		return pass
	}
}

// clip shortens what a client wrote before it is logged or repeated.
func clip(s string) string {
	const most = 100
	if len(s) > most {
		return strings.ToValidUTF8(s[:most], "") + "…"
	}
	return s
}

// handsOn are the commands of a click or a fill: the user's keys wait for them.
func handsOn(method string) bool {
	return strings.HasPrefix(method, "Input.") || method == "DOM.focus" || method == "Runtime.callFunctionOn"
}
