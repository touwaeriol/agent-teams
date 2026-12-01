package httpapi

import (
	"bufio"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/touwaeriol/agent-teams/server/internal/config"
)

var bigJSON = `{"items":"` + strings.Repeat("abc", 1000) + `"}`

// rawGet sends GET with exactly the given headers (no transparent gzip from the transport).
func rawGet(t *testing.T, url string, headers ...string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := (&http.Client{Transport: &http.Transport{DisableCompression: true}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func gunzip(t *testing.T, r io.Reader) string {
	t.Helper()
	zr, err := gzip.NewReader(r)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(zr)
	return string(b)
}

func jsonHandler(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	})
}

func TestCompressesJSONForClientsThatAcceptGzip(t *testing.T) {
	srv := httptest.NewServer(compressing(jsonHandler(bigJSON)))
	defer srv.Close()
	res := rawGet(t, srv.URL+"/api/projects/p/threads", "Accept-Encoding", "gzip, deflate, br, zstd")
	if res.Header.Get("Content-Encoding") != "gzip" || !strings.Contains(res.Header.Get("Vary"), "Accept-Encoding") {
		t.Fatalf("headers = %v", res.Header)
	}
	if got := gunzip(t, res.Body); got != bigJSON {
		t.Fatalf("body = %.40q", got)
	}
}

func TestLeavesSmallBodiesAndPlainClientsUncompressed(t *testing.T) {
	srv := httptest.NewServer(compressing(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := bigJSON
		if r.URL.Path == "/small" {
			body = `{"ok":true}`
		}
		jsonHandler(body).ServeHTTP(w, r)
	})))
	defer srv.Close()
	for _, c := range []struct{ path, accept, want string }{
		{"/small", "gzip", `{"ok":true}`},
		{"/big", "", bigJSON},
		{"/big", "identity", bigJSON},
	} {
		res := rawGet(t, srv.URL+c.path, "Accept-Encoding", c.accept)
		b, _ := io.ReadAll(res.Body)
		if res.Header.Get("Content-Encoding") != "" || string(b) != c.want {
			t.Fatalf("%s %q: encoding %q, %d bytes", c.path, c.accept, res.Header.Get("Content-Encoding"), len(b))
		}
	}
}

func TestExcludedRequestsAreNotCompressed(t *testing.T) {
	srv := httptest.NewServer(compressing(jsonHandler(bigJSON)))
	defer srv.Close()
	for _, c := range []struct{ path, header, value string }{
		{"/nodes/attachments/img_1", "", ""},
		{"/node/dist/agent-teams-node-1.0.0.tgz", "", ""},
		{"/files/p/d/index.html", "", ""},
		{"/api/attachments/img_1", "", ""},
		{"/api/projects/p/files/download", "", ""},
		{"/api/projects/p/threads", "Range", "bytes=0-10"},
	} {
		headers := []string{"Accept-Encoding", "gzip"}
		if c.header != "" {
			headers = append(headers, c.header, c.value)
		}
		if res := rawGet(t, srv.URL+c.path, headers...); res.Header.Get("Content-Encoding") != "" {
			t.Fatalf("%s %s: compressed", c.path, c.header)
		}
	}
	for _, ct := range []string{"image/png", "application/zip", "application/octet-stream"} {
		res := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/x", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		compressing(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", ct)
			_, _ = io.WriteString(w, bigJSON)
		})).ServeHTTP(res, req)
		if res.Header().Get("Content-Encoding") != "" {
			t.Fatalf("%s: compressed", ct)
		}
	}
}

// SSE goes out frame by frame: the client reads each frame while the handler still holds the stream open.
func TestEventStreamsAreFlushedFrameByFrame(t *testing.T) {
	next := make(chan struct{})
	srv := httptest.NewServer(compressing(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := range 3 {
			_, _ = io.WriteString(w, "event: x\ndata: "+strings.Repeat("y", 10*i)+"\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-next:
			case <-r.Context().Done():
				return
			}
		}
	})))
	t.Cleanup(srv.Close) // after the response bodies are closed (cleanups run last first)
	// Both by address (…/events) and by type alone (another path, no Accept header).
	for _, c := range []struct{ path, accept string }{{"/api/projects/p/events", "text/event-stream"}, {"/api/other", ""}} {
		res := rawGet(t, srv.URL+c.path, "Accept-Encoding", "gzip", "Accept", c.accept)
		if res.Header.Get("Content-Encoding") != "" {
			t.Fatalf("%s: compressed", c.path)
		}
		lines := bufio.NewReader(res.Body)
		for i := range 3 {
			done := make(chan string, 1)
			go func() {
				l, _ := lines.ReadString('\n')
				_, _ = lines.ReadString('\n')
				_, _ = lines.ReadString('\n')
				done <- l
			}()
			select {
			case l := <-done:
				if l != "event: x\n" {
					t.Fatalf("%s frame %d = %q", c.path, i, l)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("%s: frame %d not flushed", c.path, i)
			}
			next <- struct{}{}
		}
	}
}

func TestWebSocketUpgradePassesThrough(t *testing.T) {
	srv := httptest.NewServer(compressing(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		typ, msg, err := c.Read(r.Context())
		if err == nil {
			_ = c.Write(r.Context(), typ, msg)
		}
	})))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, path := range []string{"/nodes/connect", "/api/voice/stream", "/api/other"} {
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+path, &websocket.DialOptions{HTTPHeader: http.Header{"Accept-Encoding": {"gzip"}}})
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		_ = c.Write(ctx, websocket.MessageText, []byte(bigJSON))
		if _, msg, err := c.Read(ctx); err != nil || string(msg) != bigJSON {
			t.Fatalf("%s: echo %v", path, err)
		}
		_ = c.Close(websocket.StatusNormalClosure, "")
	}
}

func TestStaticAssetsCachingAndGzip(t *testing.T) {
	dir := t.TempDir()
	js := "console.log(1);" + strings.Repeat("let a = 1;\n", 400)
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>app</html>"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "assets", "index-abc123.js"), []byte(js), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "assets", "tiny-abc.js"), []byte("x"), 0o644)
	s := &Server{cfg: config.Config{WebDir: dir}}
	srv := httptest.NewServer(compressing(http.HandlerFunc(s.static)))
	defer srv.Close()

	for range 2 { // the second answer comes from the cache
		res := rawGet(t, srv.URL+"/assets/index-abc123.js", "Accept-Encoding", "gzip")
		if res.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" || res.Header.Get("Content-Encoding") != "gzip" ||
			!strings.HasPrefix(res.Header.Get("Content-Type"), "text/javascript") || !strings.Contains(res.Header.Get("Vary"), "Accept-Encoding") {
			t.Fatalf("asset headers = %v", res.Header)
		}
		if got := gunzip(t, res.Body); got != js {
			t.Fatalf("asset body %d bytes", len(got))
		}
	}
	if _, ok := s.assets.m.Load(filepath.Join(dir, "assets", "index-abc123.js")); !ok {
		t.Fatal("gzip not cached")
	}
	res := rawGet(t, srv.URL+"/assets/index-abc123.js")
	if b, _ := io.ReadAll(res.Body); res.Header.Get("Content-Encoding") != "" || string(b) != js {
		t.Fatalf("plain client: %v", res.Header)
	}
	res = rawGet(t, srv.URL+"/assets/index-abc123.js", "Accept-Encoding", "gzip", "Range", "bytes=0-6")
	if b, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusPartialContent || string(b) != "console" {
		t.Fatalf("range = %d %q", res.StatusCode, b)
	}
	if res := rawGet(t, srv.URL+"/assets/tiny-abc.js", "Accept-Encoding", "gzip"); res.Header.Get("Content-Encoding") != "" {
		t.Fatal("tiny asset compressed")
	}
	for _, path := range []string{"/", "/projects/p/threads/3"} {
		if res := rawGet(t, srv.URL+path, "Accept-Encoding", "gzip"); res.Header.Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s cache = %q", path, res.Header.Get("Cache-Control"))
		}
	}
	// A build dropped the chunk an old page asks for: still the JSON 404 the page's reload fallback relies on.
	if res := rawGet(t, srv.URL+"/assets/gone-old.js", "Accept-Encoding", "gzip"); res.StatusCode != 404 || res.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("missing asset = %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
}

func TestIndexRevalidatesWithETag(t *testing.T) {
	dir := t.TempDir()
	index := filepath.Join(dir, "index.html")
	page := "<html>" + strings.Repeat("<p>app</p>", 200) + "</html>"
	_ = os.WriteFile(index, []byte(page), 0o644)
	s := &Server{cfg: config.Config{WebDir: dir}}
	srv := httptest.NewServer(compressing(http.HandlerFunc(s.static)))
	defer srv.Close()

	for _, enc := range []string{"gzip", "identity"} {
		res := rawGet(t, srv.URL+"/projects/p", "Accept-Encoding", enc)
		tag := res.Header.Get("ETag")
		if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "no-cache" || !strings.HasPrefix(tag, `"`) ||
			strings.HasSuffix(tag, `-gzip"`) != (enc == "gzip") {
			t.Fatalf("%s: %d %v", enc, res.StatusCode, res.Header)
		}
		if body, _ := io.ReadAll(res.Body); enc == "identity" && string(body) != page {
			t.Fatalf("%s body %d bytes", enc, len(body))
		}
		res = rawGet(t, srv.URL+"/", "Accept-Encoding", enc, "If-None-Match", tag)
		if body, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusNotModified || len(body) != 0 || res.Header.Get("ETag") != tag {
			t.Fatalf("%s revalidate: %d %q %v", enc, res.StatusCode, body, res.Header)
		}
	}

	// A new build: the old ETag no longer matches, the page comes back in full.
	old := rawGet(t, srv.URL+"/", "Accept-Encoding", "gzip").Header.Get("ETag")
	_ = os.WriteFile(index, []byte(page+"<!-- v2 -->"), 0o644)
	_ = os.Chtimes(index, time.Now().Add(time.Minute), time.Now().Add(time.Minute))
	res := rawGet(t, srv.URL+"/", "Accept-Encoding", "gzip", "If-None-Match", old)
	if tag := res.Header.Get("ETag"); res.StatusCode != 200 || tag == old || gunzip(t, res.Body) != page+"<!-- v2 -->" {
		t.Fatalf("new build: %d %s", res.StatusCode, tag)
	}
}
