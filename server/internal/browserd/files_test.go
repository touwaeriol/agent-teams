package browserd

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/shim"
	"github.com/touwaeriol/agent-teams/server/internal/browserd/sock"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

func TestUpload(t *testing.T) {
	b := newBench(t)
	b.open(t, "br_1", `{}`)
	code, body := b.do(t, "POST", "/browsers/br_1/files?name="+url.QueryEscape("报告 1.pdf"), "content")
	var got struct{ Path string }
	if err := json.Unmarshal([]byte(body), &got); code != 200 || err != nil {
		t.Fatalf("%d %s", code, body)
	}
	inside, ok := strings.CutPrefix(got.Path, shim.Root+"/files/up/")
	if !ok || filepath.Base(inside) != "报告 1.pdf" {
		t.Fatalf("path %q", got.Path)
	}
	if raw, err := os.ReadFile(filepath.Join(b.browserDir("br_1"), uploadDir, inside)); string(raw) != "content" {
		t.Errorf("%q %v", raw, err)
	}
	for _, name := range []string{"", "..", "../x", "a/b", `a\b`, "a\nb", strings.Repeat("x", 201), "\xff"} {
		if code, _ := b.do(t, "POST", "/browsers/br_1/files?name="+url.QueryEscape(name), "x"); code != 400 {
			t.Errorf("%q: %d", name, code)
		}
	}
	if code, body := b.do(t, "POST", "/browsers/br_2/files?name=x", "x"); code != 404 || !strings.Contains(body, `"code":"not_running"`) {
		t.Errorf("unknown browser: %d", code)
	}
}

func TestDownload(t *testing.T) {
	b := newBench(t)
	b.open(t, "br_1", `{}`)
	down := filepath.Join(b.browserDir("br_1"), downloadDir)
	secret := filepath.Join(b.cfg.Dir, "secret")
	for path, content := range map[string]string{filepath.Join(down, "guid-1"): "data", secret: "secret"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if code, body := b.do(t, "GET", "/browsers/br_1/files/guid-1", ""); code != 200 || body != "data" {
		t.Errorf("%d %s", code, body)
	}
	// What a taken-over container could plant.
	plant := func(name string, err error) {
		if err != nil {
			t.Fatal(name, err)
		}
	}
	plant("absolute", os.Symlink(secret, filepath.Join(down, "absolute")))
	plant("relative", os.Symlink("../../../../secret", filepath.Join(down, "relative")))
	plant("fifo", syscall.Mkfifo(filepath.Join(down, "fifo"), 0o600))
	plant("dir", os.Mkdir(filepath.Join(down, "dir"), 0o700))
	for _, name := range []string{"absolute", "relative", "fifo", "dir", "missing"} {
		if code, body := b.do(t, "GET", "/browsers/br_1/files/"+name, ""); code != 404 || !strings.Contains(body, `"code":"not_found"`) {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	for _, name := range []string{"guid-1", "absolute", "missing"} {
		if code, _ := b.do(t, "DELETE", "/browsers/br_1/files/"+name, ""); code != 204 || exists(filepath.Join(down, name)) {
			t.Errorf("DELETE %s: %d", name, code)
		}
	}
	// A sparse file claims any size at no cost.
	if err := os.Truncate(plantFile(t, filepath.Join(down, "sparse")), browsers.MaxFile+1); err != nil {
		t.Fatal(err)
	}
	if code, body := b.do(t, "GET", "/browsers/br_1/files/sparse", ""); code != 413 || !strings.Contains(body, "too_large") {
		t.Errorf("sparse: %d %.80s", code, body)
	}
	if !exists(secret) {
		t.Error("a link was followed")
	}
}

func TestCDPSocketIsNotFollowed(t *testing.T) {
	b := newBench(t)
	b.open(t, "br_1", `{}`)
	target := filepath.Join(b.cfg.Dir, "other.sock") // as docker.sock would be
	l, err := sock.Listen(target, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	path := filepath.Join(b.browserDir("br_1"), shim.CDPSocket)
	if c, err := b.dialCDP("br_1"); err != nil {
		t.Fatal(err)
	} else {
		c.Close()
	}
	for _, link := range []string{target, "../../../other.sock", "../egress.sock"} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(link, path); err != nil {
			t.Fatal(err)
		}
		var c net.Conn
		if c, err = b.dialCDP("br_1"); err == nil {
			c.Close()
			t.Errorf("followed a link to %s", link)
		}
	}
}

func TestCDPRelay(t *testing.T) {
	b := newBench(t)
	b.open(t, "br_1", `{}`)
	dial := func() *websocket.Conn {
		c, _, err := websocket.Dial(t.Context(), b.api.URL+"/browsers/br_1/cdp", nil)
		if err != nil {
			t.Fatal(err)
		}
		c.SetReadLimit(-1)
		return c
	}
	c := dial()
	defer c.CloseNow()
	for _, msg := range [][]byte{[]byte(`{"id":1}`), bytes.Repeat([]byte("x"), 5<<20)} {
		if err := c.Write(t.Context(), websocket.MessageText, msg); err != nil {
			t.Fatal(err)
		}
		if _, got, err := c.Read(t.Context()); err != nil || !bytes.Equal(got, msg) {
			t.Fatalf("%d bytes back, %v", len(got), err)
		}
	}
	tooBig := dial()
	defer tooBig.CloseNow()
	_ = tooBig.Write(t.Context(), websocket.MessageText, make([]byte, browsers.MaxMessage+1))
	if _, _, err := tooBig.Read(t.Context()); err == nil {
		t.Error("a message over the limit was passed on")
	}
	if code, _ := b.do(t, http.MethodDelete, "/browsers/br_1", ""); code != 204 {
		t.Fatal(code)
	}
	if _, _, err := c.Read(t.Context()); err == nil {
		t.Error("the connection outlived the browser")
	}
}

func plantFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLargeMessagesShareTheirBuffers(t *testing.T) {
	b := newBench(t)
	b.open(t, "br_1", `{}`)
	b.open(t, "br_2", `{}`)
	send := func(id string, size int) error {
		c, _, err := websocket.Dial(t.Context(), b.api.URL+"/browsers/"+id+"/cdp", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		c.SetReadLimit(-1)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		if err := c.Write(ctx, websocket.MessageText, make([]byte, size)); err != nil {
			return err
		}
		_, got, err := c.Read(ctx)
		if err == nil && len(got) != size {
			t.Errorf("%d bytes back", len(got))
		}
		return err
	}
	const large = smallMessage + 1
	// br_1 is in the middle of a large message: it waits, others do not.
	_, done, err := b.largeBuffer(t.Context(), b.running("br_1"))
	if err != nil {
		t.Fatal(err)
	}
	if send("br_1", large) == nil {
		t.Error("br_1 got a second buffer")
	}
	if err := send("br_1", smallMessage); err != nil {
		t.Errorf("a small message had to wait: %v", err)
	}
	if err := send("br_2", large); err != nil {
		t.Errorf("br_2 had to wait for br_1: %v", err)
	}
	done()
	if err := send("br_1", large); err != nil {
		t.Errorf("the buffer did not come back: %v", err)
	}
	var taken [][]byte
	for range largeMessageCount {
		taken = append(taken, <-b.largeMessages)
	}
	if send("br_2", large) == nil {
		t.Error("more large messages than buffers")
	}
	for _, buf := range taken {
		b.largeMessages <- buf
	}
}
