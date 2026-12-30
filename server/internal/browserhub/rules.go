package browserhub

import (
	"encoding/json"
	"strings"
)

// What an employee's CDP client may send (docs/v2/browser.md §8). Commands about the browser as a
// whole need a rule here; commands about a page (sent on its session) pass unless they have one.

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

// guarded are the domains that reach past one page: without a rule their commands are refused on a
// page's session too, where Chrome accepts some of them.
var guarded = map[string]bool{"Browser": true, "Target": true, "SystemInfo": true, "Extensions": true, "PWA": true,
	"Cast": true, "Tethering": true, "DeviceAccess": true, "BluetoothEmulation": true, "FedCm": true, "Memory": true}

var rules = map[string]rule{
	"Browser.getVersion": allow,
	"Browser.close":      done, // the browser is shared: closing means disconnecting
	// The platform keeps the download setting; the events come through live.download.
	"Browser.setDownloadBehavior": wantDownloads,
	"Page.setDownloadBehavior":    done,
	"Browser.getWindowForTarget":  ownTarget,
	"Browser.getWindowBounds":     allow,
	"Browser.setWindowBounds":     ownWindow,
	"Browser.setContentsSize":     ownWindow,
	"Browser.grantPermissions":    allow,
	"Browser.setPermission":       allow,

	"Target.setDiscoverTargets": allow,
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

	"Page.navigate":           navigate,
	"DOM.setFileInputFiles":   ownFiles("files"),
	"Input.dispatchDragEvent": ownFiles("data", "files"),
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
	if m.SessionID == "" || guarded[domain] {
		return refuse(m.Method + " is not allowed in a shared browser")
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
	var p struct{ TargetID string }
	_ = json.Unmarshal(m.Params, &p)
	if p.TargetID != "" && !r.mine(p.TargetID) {
		return refuse(noTarget)
	}
	return pass
}

// ownWindow: window ids are small numbers anybody can guess, so only those Chrome named for a tab of
// the session.
func ownWindow(r *relay, m *message) verdict {
	var p struct{ WindowID int64 }
	_ = json.Unmarshal(m.Params, &p)
	if !r.hasWindow(p.WindowID) {
		return refuse("Browser window not found")
	}
	return pass
}

func ownChild(r *relay, m *message) verdict {
	var p struct{ SessionID string }
	_ = json.Unmarshal(m.Params, &p)
	if !r.hasChild(p.SessionID) {
		return refuse(noSession)
	}
	return pass
}

// flat: the old way of attaching wraps messages in messages, which the relay does not look into.
func flat(_ *relay, m *message) verdict {
	var p struct{ AutoAttach, Flatten *bool }
	_ = json.Unmarshal(m.Params, &p)
	off := p.AutoAttach != nil && !*p.AutoAttach
	if !off && (p.Flatten == nil || !*p.Flatten) {
		return refuse(m.Method + " needs flatten: true")
	}
	return pass
}

func wantDownloads(r *relay, m *message) verdict {
	var p struct{ EventsEnabled bool }
	_ = json.Unmarshal(m.Params, &p)
	r.listenDownloads(p.EventsEnabled, m.SessionID)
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
	var p map[string]json.RawMessage
	var url string
	if json.Unmarshal(m.Params, &p) != nil || json.Unmarshal(p["url"], &url) != nil {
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
		raw := m.Params
		for _, k := range at {
			var level map[string]json.RawMessage
			_ = json.Unmarshal(raw, &level)
			raw = level[k]
		}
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
		return pass
	}
}

// handsOn are the commands of a click or a fill: the user's keys wait for them.
func handsOn(method string) bool {
	return strings.HasPrefix(method, "Input.") || method == "DOM.focus" || method == "Runtime.callFunctionOn"
}
