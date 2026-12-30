package engine_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browserhub"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browsers/browserstest"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// realNode starts the daemon of /node (with a fake Claude) for the token; what it prints of the first
// session is the employee's shell.
func realNode(t *testing.T, url, token string) func() (cwd string, env []string) {
	t.Helper()
	root, err := filepath.Abs("../../../node")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "nd")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", filepath.Join(root, "node_modules/tsx/dist/cli.mjs"), filepath.Join(root, "test/helpers/e2e-daemon.ts"))
	cmd.Dir, cmd.Stderr = root, os.Stderr
	cmd.Env = append(os.Environ(), "AT_URL="+url, "AT_TOKEN="+token, "AT_DIR="+dir, "ANTHROPIC_API_KEY=not-used") // the fake Claude counts as signed in
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		kill := time.AfterFunc(15*time.Second, func() { _ = cmd.Process.Kill() })
		_ = cmd.Wait()
		kill.Stop()
		_ = os.RemoveAll(dir)
	})
	type shell struct {
		Cwd string
		Env map[string]string
	}
	opened := make(chan shell, 10)
	go func() {
		lines := bufio.NewScanner(out)
		lines.Buffer(nil, 1<<20)
		for lines.Scan() {
			var s shell
			if json.Unmarshal(lines.Bytes(), &s) == nil {
				opened <- s
			}
		}
	}()
	return func() (string, []string) {
		t.Helper()
		select {
		case s := <-opened:
			var env []string
			for k, v := range s.Env {
				env = append(env, k+"="+v)
			}
			return s.Cwd, env
		case <-time.After(30 * time.Second):
			t.Fatal("the daemon opened no session")
			return "", nil
		}
	}
}

// TestBrowserEndToEnd: agent-browser → the real daemon → this console → a real Chromium, whose
// localhost comes back to the node; the user helps, watches and types. Needs AT_E2E_NODE=1, node/node_modules and a Chromium; the
// daemon downloads agent-browser unless AT_E2E_TOOLS names a directory that has it. AT_E2E_OUT names a
// directory for a picture of the view.
func TestBrowserEndToEnd(t *testing.T) {
	if os.Getenv("AT_E2E_NODE") == "" {
		t.Skip("AT_E2E_NODE not set")
	}
	w := newWorldWith(t, nil, func(e *engine.Engine) {
		d := e.Browsers.Deps
		chrome := browserstest.StartChrome(t, &browserstest.Fake{}, "<title>evil</title>")
		d.Service, d.Cfg.Dir, d.Cfg.DownloadDir = chrome, chrome.Dir, chrome.Downloads()
		e.Browsers = browserhub.New(d)
		e.Tools.Browsers = e.Browsers
	})
	eventually(t, "the browser service", func() bool { return w.e.Browsers.Available(w.ctx) })
	b := w.signUp("e2e@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "real"}, &node)
	b.must(200, "GET", "/api/roles", nil, nil)
	session := realNode(t, "ws"+strings.TrimPrefix(w.srv.URL, "http")+"/nodes/connect", node.Token)
	eventually(t, "the node to connect", func() bool { return w.e.Gateway.Online(node.Node.ID) })
	var created struct {
		ThreadID string `json:"thread_id"`
	}
	b.must(201, "POST", "/api/sessions", map[string]any{"message": "hi", "role": "dev", "node_id": node.Node.ID, "repos": []string{}}, &created)
	cwd, env := session()

	app := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file" {
			rw.Header().Set("Content-Disposition", `attachment; filename="report.txt"`)
			_, _ = io.WriteString(rw, strings.Repeat("0123456789", 100_000))
			return
		}
		rw.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(rw, `<title>app</title><input id=t oninput="document.title='typed:'+this.value" style="position:fixed;left:0;top:200px;width:300px;height:100px"><p>host %s</p><a id=d href=/file>get</a>
			<input type=file id=f onchange="this.files[0].text().then(t=>document.title=this.files[0].name+':'+t)">`, r.Host)
	}))
	t.Cleanup(app.Close)
	local := strings.Replace(app.URL, "127.0.0.1", "localhost", 1)
	run := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(w.ctx, 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", append([]string{"-c", `exec agent-browser "$@"`, "sh"}, args...)...)
		cmd.Dir, cmd.Env = cwd, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	has := func(got, want string) {
		t.Helper()
		if !strings.Contains(got, want) {
			t.Fatalf("got %q, want %q in it", got, want)
		}
	}
	run("open", local)
	has(run("read"), "host "+strings.TrimPrefix(local, "http://"))
	if err := os.WriteFile(filepath.Join(cwd, "up.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("upload", "#f", "up.txt")
	eventually(t, "the page to read the file", func() bool { return strings.Contains(run("get", "title"), "up.txt:hello") })
	run("click", "#d")
	run("wait", "--download")
	got, err := os.ReadFile(filepath.Join(cwd, ".browser-downloads", "report.txt"))
	if err != nil || len(got) != 1_000_000 {
		t.Fatalf("downloaded %d bytes, %v", len(got), err)
	}

	path := "/api/conversations/" + created.ThreadID
	var list orchapi.ConversationBrowsers
	b.must(200, "GET", path+"/browsers", nil, &list)
	if len(list.Browsers) != 1 || len(list.Browsers[0].Tabs) == 0 {
		t.Fatalf("browsers %+v", list)
	}
	has(fmt.Sprintf("%+v", list.Browsers[0].Tabs), local)
	has(fmt.Sprintf("%+v", list.Browsers[0].Tabs), "up.txt:hello")
	var page struct{ Items []core.MessageView }
	b.must(200, "GET", path+"/messages", nil, &page)
	if cards := ofKind(page.Items, orchestrator.CardBrowser); len(cards) != 1 {
		t.Fatalf("cards %+v", cards)
	}

	browser := list.Browsers[0]
	tab := browser.Tabs[len(browser.Tabs)-1]
	for _, x := range browser.Tabs {
		if x.URL != "about:blank" {
			tab = x
		}
	}

	// The employee asks for help and waits until the user has answered.
	b.must(202, "POST", path+"/messages", map[string]any{"content": `use request_browser_help {"reason":"log in please","what":"login"}`}, nil)
	question := ""
	eventually(t, "the request for help", func() bool {
		b.must(200, "GET", path+"/browsers", nil, &list)
		for _, x := range list.Browsers[0].Tabs {
			if x.Asking != nil {
				question = x.Asking.QuestionID
			}
		}
		return question != ""
	})
	said := func(what string) bool {
		b.must(200, "GET", path+"/messages", nil, &page)
		return slices.ContainsFunc(page.Items, func(m core.MessageView) bool { return m.Role == "leader" && strings.Contains(m.Content, what) })
	}
	time.Sleep(time.Second)
	if said("tool ok") || said("tool error") {
		t.Fatal("the call did not wait")
	}

	// Meanwhile the user looks at the tab and types into it.
	view, _, err := websocket.Dial(w.ctx, "ws"+strings.TrimPrefix(w.srv.URL, "http")+"/api/browsers/"+browser.ID+"/tabs/"+tab.ID+"/view",
		&websocket.DialOptions{HTTPClient: &http.Client{Jar: b.http.Jar}, Subprotocols: []string{browsers.ViewProtocol, "csrf." + b.csrf()}})
	if err != nil {
		t.Fatal(err)
	}
	defer view.CloseNow()
	view.SetReadLimit(browsers.MaxMessage)
	watch := watchView(w.ctx, view)
	eventually(t, "a picture", func() bool { _, _, n := watch(); return n > 0 })
	for _, in := range []browsers.ViewInput{
		{Type: "mouse", Action: "down", X: 50, Y: 250, Button: "left", Clicks: 1}, {Type: "mouse", Action: "up", X: 50, Y: 250, Button: "left", Clicks: 1},
		{Type: "key", Action: "down", Key: "a", Code: "KeyA", KeyCode: 65}, {Type: "key", Action: "up", Key: "a", Code: "KeyA", KeyCode: 65},
		{Type: "text", Text: "你好"},
	} {
		raw, _ := json.Marshal(in)
		if err := view.Write(w.ctx, websocket.MessageText, raw); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the user's typing in the view's title", func() bool { m, _, _ := watch(); return m.Title == "typed:a你好" && m.URL == local+"/" })
	has(run("get", "title"), "typed:a你好") // and the employee sees it
	if out := os.Getenv("AT_E2E_OUT"); out != "" {
		_, picture, _ := watch()
		_ = os.WriteFile(filepath.Join(out, "view.jpg"), picture.JPEG, 0o644)
	}

	b.must(200, "POST", path+"/questions/"+question+"/answer", map[string]string{"answer": "done"}, nil)
	eventually(t, "the call to return", func() bool { return said("tool ok: The user says it is done.") })

	// The end of the session takes everything along: browser, tabs, view, the tool's process and files.
	socks := ""
	for _, v := range env {
		if dir, ok := strings.CutPrefix(v, "AGENT_BROWSER_SOCKET_DIR="); ok {
			socks = dir
		}
	}
	pid := 0
	if files, _ := filepath.Glob(filepath.Join(socks, "*.pid")); len(files) == 1 {
		raw, _ := os.ReadFile(files[0])
		pid, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
	}
	if pid == 0 || syscall.Kill(pid, 0) != nil {
		t.Fatalf("no agent-browser process in %q", socks)
	}
	b.must(200, "POST", "/api/threads/"+created.ThreadID+"/archive", nil, nil)
	eventually(t, "the session's browser to close", func() bool {
		_, err := browsers.ByID(w.ctx, w.e.Core.Pool, browser.ID)
		return errors.Is(err, browsers.ErrNotFound)
	})
	eventually(t, "the view to be told", func() bool { m, _, _ := watch(); return m.Type == browsers.ViewClosed }) // the tab or the browser, whichever went first
	m, _, _ := watch()
	t.Logf("view closed: %s", m.Code)
	eventually(t, "agent-browser to end", func() bool { return syscall.Kill(pid, 0) != nil })
	eventually(t, "its directory to go", func() bool { _, err := os.Stat(socks); return os.IsNotExist(err) })
	if tabs, err := browsers.Tabs(w.ctx, w.e.Core.Pool, browser.ID); err != nil || len(tabs) != 0 {
		t.Fatalf("tabs left %v %v", tabs, err)
	}
}

// watchView reads a view: the last state or goodbye, the last picture and how many there were.
func watchView(ctx context.Context, view *websocket.Conn) func() (browsers.ViewMessage, browsers.Frame, int) {
	var mu sync.Mutex
	var last browsers.ViewMessage
	var picture browsers.Frame
	pictures := 0
	go func() {
		for {
			kind, raw, err := view.Read(ctx)
			if err != nil {
				return
			}
			mu.Lock()
			if f, err := browsers.DecodeFrame(raw); kind == websocket.MessageBinary && err == nil {
				picture, pictures = f, pictures+1
			} else if kind == websocket.MessageText {
				_ = json.Unmarshal(raw, &last)
			}
			mu.Unlock()
		}
	}()
	return func() (browsers.ViewMessage, browsers.Frame, int) {
		mu.Lock()
		defer mu.Unlock()
		return last, picture, pictures
	}
}
