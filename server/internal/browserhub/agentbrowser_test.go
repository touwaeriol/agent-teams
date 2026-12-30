package browserhub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// daemon is a node's local CDP address (node/src/browser): it joins agent-browser to the hub with the
// session's key and sends the files a page is given ahead.
func (w *world) daemon(session string) (address string) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		down, err := websocket.Accept(rw, r, nil)
		if err != nil {
			return
		}
		defer down.CloseNow()
		up, _, err := websocket.Dial(w.ctx, w.url("/cdp"), bearer(w.key(session)))
		if err != nil {
			return
		}
		defer up.CloseNow()
		down.SetReadLimit(browsers.MaxMessage)
		up.SetReadLimit(browsers.MaxMessage)
		go func() {
			defer down.CloseNow()
			for {
				_, raw, err := up.Read(w.ctx)
				if err != nil || down.Write(w.ctx, websocket.MessageText, raw) != nil {
					return
				}
			}
		}()
		for {
			_, raw, err := down.Read(w.ctx)
			if err != nil || up.Write(w.ctx, websocket.MessageText, w.sendFiles(session, raw)) != nil {
				return
			}
		}
	}))
	w.t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/secret/devtools/browser/" + session
}

func (w *world) sendFiles(session string, raw []byte) []byte {
	var m message
	if json.Unmarshal(raw, &m) != nil || m.Method != "DOM.setFileInputFiles" {
		return raw
	}
	var p map[string]any
	_ = json.Unmarshal(m.Params, &p)
	files, _ := p["files"].([]any)
	for i, f := range files {
		r, err := os.Open(f.(string))
		if err != nil {
			return raw
		}
		up, err := w.hub.Upload(w.ctx, w.access(session), filepath.Base(f.(string)), r)
		_ = r.Close()
		if err != nil {
			return raw
		}
		files[i] = up.Path
	}
	m.Params = asJSON(p)
	return asJSON(m)
}

// TestAgentBrowser runs the employees' tool itself (AGENT_BROWSER_BIN) against the hub and a real
// Chromium.
func TestAgentBrowser(t *testing.T) {
	bin := os.Getenv("AGENT_BROWSER_BIN")
	if bin == "" {
		t.Skip("AGENT_BROWSER_BIN not set")
	}
	w, _, id := realWorld(t)
	home, err := os.MkdirTemp("", "ab")
	ok(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	try := func(session, address string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(w.ctx, 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = append(os.Environ(), "HOME="+home, "AGENT_BROWSER_SOCKET_DIR="+home, "AGENT_BROWSER_CDP="+address,
			"AGENT_BROWSER_SESSION="+session, "AGENT_BROWSER_PIN_TAB=1", "AGENT_BROWSER_NO_VERSION_CHECK=1", "NO_PROXY=127.0.0.1,localhost")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	employee := func(session string) func(want string, args ...string) {
		address := w.daemon(session)
		t.Cleanup(func() { _, _ = try(session, address, "close") })
		return func(want string, args ...string) {
			t.Helper()
			out, err := try(session, address, args...)
			if err != nil || !strings.Contains(out, want) {
				t.Errorf("%s %v: %v\n%s\nwant %q", session, args, err, out, want)
			}
		}
	}
	one, two := employee("s1"), employee("s2")
	var both sync.WaitGroup
	for name, run := range map[string]func(string, ...string){"one": one, "two": two} {
		both.Go(func() {
			run("", "open", "http://localhost:3000/")
			run(name, "get", "title")
			run("localhost:3000", "read")
			run("", "snapshot", "-i")
			run("", "screenshot", filepath.Join(home, name+".png"))
			run("api of "+name, "eval", `fetch("http://localhost:8080/api").then(r=>r.text())`)
			run(HostLabel(nodesOf[map[string]string{"one": "s1", "two": "s2"}[name]]), "tab", "list")
		})
	}
	both.Wait()
	if t.Failed() {
		return
	}
	file := filepath.Join(home, "note.txt")
	ok(t, os.WriteFile(file, []byte("from the node"), 0o600))
	one("", "upload", "#f", file)
	one("from the node", "eval", `document.getElementById("f").files[0].text()`)
	one("", "click", "#pop")
	one("popup", "tab", "list")
	two("two", "get", "title")

	// The tool closes; the tabs stay, and its next command finds them.
	one("", "close")
	one("one", "get", "title")
	pages, err := w.hub.Pages(w.ctx, id)
	if err != nil || len(pages) < 3 {
		t.Fatalf("pages %v %v", pages, err)
	}
	w.hub.running(id).cdp.close() // the console lost the browser for a moment
	eventually(t, "the console to be back", func() bool { return w.hub.running(id) != nil })
	two("two", "get", "title")
	for _, l := range strings.Split(w.log.String(), "\n") {
		// session.status is no CDP: the tool asks whether a hosted browser is behind the address.
		if strings.Contains(l, "command refused") && !strings.Contains(l, "session.status") {
			t.Errorf("agent-browser needs a command the relay refuses: %s", l)
		}
	}
}
