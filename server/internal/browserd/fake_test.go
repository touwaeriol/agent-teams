package browserd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/egress"
	"github.com/touwaeriol/agent-teams/server/internal/browserd/shim"
	"github.com/touwaeriol/agent-teams/server/internal/browserd/sock"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// fakeDocker is the Docker API behind a unix socket. A started container is a fake Chrome
// listening at the cdp.sock of the directory its volume mount names.
type fakeDocker struct {
	dir string // what the socket volume holds

	mu         sync.Mutex
	containers map[string]*fakeContainer
	created    []string // raw bodies
	subnets    []string // nil: /networks fails
	events     chan string
	noChrome   bool              // containers exit at once
	written    map[string]int64  // disk writes by container name
	stopQuery  map[string]string // the last stop of each container
	streamEnd  chan struct{}     // ends the event stream once
	stuck      bool              // containers cannot be removed
	peak       int
	chrome     func(dir string) (stop func()) // starts a real one instead
}

type fakeContainer struct {
	container
	chrome *http.Server
	die    context.CancelFunc // Close leaves WebSockets open, a dead container does not
}

func newFakeDocker(t *testing.T, dir string) (*fakeDocker, string) {
	d := &fakeDocker{dir: dir, containers: map[string]*fakeContainer{}, subnets: []string{"172.42.0.0/16"}, events: make(chan string, 4),
		written: map[string]int64{}, stopQuery: map[string]string{}, streamEnd: make(chan struct{})}
	mux := http.NewServeMux()
	handle := func(pattern string, h http.HandlerFunc) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" "+dockerAPI+path, h)
	}
	handle("GET /containers/json", d.list)
	handle("POST /containers/create", d.create)
	handle("POST /containers/{name}/start", d.start)
	handle("POST /containers/{name}/stop", d.stop)
	handle("DELETE /containers/{name}", d.remove)
	handle("GET /containers/{name}/json", d.inspect)
	handle("GET /containers/{name}/stats", func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		fmt.Fprintf(w, `{"memory_stats":{"usage":1000,"stats":{"inactive_file":300}},"blkio_stats":{"io_service_bytes_recursive":[{"op":"read","value":9},{"op":"write","value":%d}]}}`,
			d.written[r.PathValue("name")])
	})
	handle("GET /networks", d.networks)
	handle("GET /events", d.stream)
	path := filepath.Join(filepath.Dir(dir), "docker.sock")
	l, err := sock.Listen(path, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() {
		srv.Close()
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, c := range d.containers {
			c.exit()
		}
	})
	return d, path
}

func dockerFail(w http.ResponseWriter, status int, message string) {
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"message":%q}`, message)
}

func (d *fakeDocker) list(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []container{}
	for _, c := range d.containers {
		if strings.Contains(r.URL.Query().Get("filters"), labelService+"="+c.Labels[labelService]) {
			out = append(out, c.container)
		}
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (d *fakeDocker) create(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var spec containerSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		dockerFail(w, 400, err.Error())
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	name := r.URL.Query().Get("name")
	if d.containers[name] != nil {
		dockerFail(w, 409, "name in use")
		return
	}
	d.created = append(d.created, string(raw))
	d.containers[name] = &fakeContainer{container: container{ID: name, Labels: spec.Labels, State: "created", Created: time.Now().Unix()}}
	d.peak = max(d.peak, len(d.containers))
	fmt.Fprintf(w, `{"Id":%q}`, name)
}

func (d *fakeDocker) start(w http.ResponseWriter, r *http.Request) {
	if body, _ := io.ReadAll(r.Body); len(body) > 0 {
		dockerFail(w, 400, "starting container with non-empty request body")
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.containers[r.PathValue("name")]
	if d.noChrome {
		c.State = "exited"
		return
	}
	dir := filepath.Join(d.dir, "browsers", c.Labels[labelID])
	if d.chrome != nil {
		c.State, c.chrome, c.die = "running", &http.Server{}, d.chrome(dir)
		return
	}
	l, err := sock.Listen(filepath.Join(dir, shim.CDPSocket), 0o600)
	if err != nil {
		dockerFail(w, 500, err.Error())
		return
	}
	c.State = "running"
	ctx, die := context.WithCancel(context.Background())
	c.die = die
	c.chrome = &http.Server{Handler: http.HandlerFunc(serveChrome), BaseContext: func(net.Listener) context.Context { return ctx }}
	go c.chrome.Serve(l)
}

func (c *fakeContainer) exit() {
	c.State = "exited"
	if c.chrome != nil {
		c.chrome.Close()
		c.die()
	}
}

func (d *fakeDocker) kill(name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.containers[name].exit()
}

func (d *fakeDocker) stop(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopQuery[r.PathValue("name")] = r.URL.RawQuery
	switch c := d.containers[r.PathValue("name")]; {
	case d.stuck:
		dockerFail(w, 500, "stuck")
	case c == nil:
		dockerFail(w, 404, "no such container")
	default:
		c.exit()
		w.WriteHeader(http.StatusNoContent)
	}
}

func (d *fakeDocker) remove(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	name := r.PathValue("name")
	if d.containers[name] == nil {
		dockerFail(w, 404, "no such container")
		return
	}
	d.containers[name].exit()
	delete(d.containers, name)
}

func (d *fakeDocker) inspect(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.containers[r.PathValue("name")]
	if c == nil {
		dockerFail(w, 404, "no such container")
		return
	}
	fmt.Fprintf(w, `{"State":{"Running":%v}}`, c.State == "running")
}

func (d *fakeDocker) setSubnets(list ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.subnets = list
}

func (d *fakeDocker) networks(w http.ResponseWriter, _ *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.subnets == nil {
		dockerFail(w, 500, "no networks today")
		return
	}
	list := []string{`{"Name":"none","IPAM":{"Config":null}}`}
	for _, s := range d.subnets {
		list = append(list, fmt.Sprintf(`{"IPAM":{"Config":[{"Subnet":%q}]}}`, s))
	}
	fmt.Fprintf(w, "[%s]", strings.Join(list, ","))
}

func (d *fakeDocker) stream(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	for {
		_ = http.NewResponseController(w).Flush()
		select {
		case e := <-d.events:
			fmt.Fprintln(w, e)
		case <-d.streamEnd:
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (d *fakeDocker) names() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for name := range d.containers {
		out = append(out, name)
	}
	return out
}

// serveChrome answers /json/version and echoes CDP messages.
func serveChrome(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/json/version" {
		fmt.Fprintf(w, `{"webSocketDebuggerUrl":"ws://%s/devtools/browser/abc"}`, r.Host)
		return
	}
	if r.URL.Path != "/devtools/browser/abc" {
		http.NotFound(w, r)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(-1)
	for {
		kind, data, err := c.Read(r.Context())
		if err != nil || c.Write(r.Context(), kind, data) != nil {
			return
		}
	}
}

// fakeEgress stands in for the egress proxy and keeps the last state.
type fakeEgress struct {
	mu    sync.Mutex
	state egress.State
}

func newFakeEgress(t *testing.T, dir string) *fakeEgress {
	f := &fakeEgress{}
	if err := os.MkdirAll(filepath.Join(dir, "egress"), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := sock.Listen(egress.ControlSocket(dir), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var st egress.State
		_ = json.NewDecoder(r.Body).Decode(&st)
		f.mu.Lock()
		f.state = st
		f.mu.Unlock()
		fmt.Fprint(w, "{}")
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return f
}

func (f *fakeEgress) last() egress.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *fakeEgress) browser(id string) (egress.Browser, bool) {
	for _, b := range f.last().Browsers {
		if b.ID == id {
			return b, true
		}
	}
	return egress.Browser{}, false
}

// bench is a browserd over fakes.
type bench struct {
	*Service
	docker *fakeDocker
	egress *fakeEgress
	cfg    Config
	api    *httptest.Server
	stop   context.CancelFunc
}

func newBench(t *testing.T, change ...func(*Config)) *bench {
	t.Helper()
	base, err := os.MkdirTemp("", "bd") // t.TempDir is too long for a socket path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	dir := filepath.Join(base, "run")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b := &bench{egress: newFakeEgress(t, dir)}
	var socket string
	b.docker, socket = newFakeDocker(t, dir)
	cfg, err := LoadConfig(dir, func(k string) string {
		return map[string]string{"BROWSER_IMAGE": "img:1", "BROWSER_DOCKER_SOCKET": socket, "BROWSER_DATA_DIR": filepath.Join(base, "data")}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Chown = func(string, int, int) error { return nil }
	cfg.Statfs = func(string) (space, error) { return space{free: 1 << 40, inodes: 100, inodesFree: 90}, nil }
	for _, f := range change {
		f(&cfg)
	}
	b.cfg = cfg
	b.restart(t)
	return b
}

// restart replaces browserd by a new process over the same machine.
func (b *bench) restart(t *testing.T) {
	t.Helper()
	if b.stop != nil {
		b.stop()
		b.api.Close()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s, err := New(ctx, b.cfg, slog.New(slog.NewTextHandler(t.Output(), nil)))
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(s.Handler())
	b.Service, b.api, b.stop = s, api, cancel
	t.Cleanup(func() { api.Close(); cancel(); s.work.Wait() })
}

// do calls the interface and returns the status and the body.
func (b *bench) do(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, b.api.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func (b *bench) open(t *testing.T, id, body string) browsers.Instance {
	t.Helper()
	code, raw := b.do(t, "PUT", "/browsers/"+id, body)
	var info browsers.Instance
	if err := json.Unmarshal([]byte(raw), &info); code != 200 || err != nil {
		t.Fatalf("PUT %s: %d %s", id, code, raw)
	}
	return info
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for start := time.Now(); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatalf("never: %s", what)
		}
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func (d *fakeDocker) write(id string, bytes int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.written["agent-teams-browser-"+id] = bytes
}

func (d *fakeDocker) stopped(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stopQuery["agent-teams-browser-"+id]
}
