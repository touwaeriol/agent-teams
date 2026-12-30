package browsers_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// TestClient speaks docs/v2/browser.md §4 to a service behind a unix socket.
func TestClient(t *testing.T) {
	dir, err := os.MkdirTemp("", "bd")
	ok(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	c, ctx := browsers.NewClient(dir), context.Background()
	is(t, c.Healthy(ctx), browsers.ErrUnavailable) // no socket
	_, err = c.List(ctx)
	is(t, err, browsers.ErrUnavailable)

	var spec browsers.Spec
	fail := func(w http.ResponseWriter, status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "detail": "d"})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /browsers", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"id":"br_1","phase":"live","started_at":"2026-12-30T00:00:00Z","mem":5,"download_dir":"/x"}]`)
	})
	mux.HandleFunc("PUT /browsers/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "br_full" {
			fail(w, http.StatusConflict, "full")
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&spec)
	})
	mux.HandleFunc("DELETE /browsers/{id}", func(w http.ResponseWriter, _ *http.Request) { fail(w, http.StatusNotFound, "not_running") })
	mux.HandleFunc("DELETE /profiles/{p}", func(w http.ResponseWriter, _ *http.Request) { fail(w, http.StatusConflict, "profile_busy") })
	mux.HandleFunc("GET /browsers/{id}/cdp", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "br_1" {
			fail(w, http.StatusNotFound, "not_running")
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = ws.Write(r.Context(), websocket.MessageText, []byte(strings.Repeat("x", 1<<20)))
		_, _, _ = ws.Read(r.Context())
	})
	mux.HandleFunc("POST /browsers/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.NewEncoder(w).Encode(map[string]string{"path": "/up/" + r.URL.Query().Get("name") + "/" + string(raw)})
	})
	mux.HandleFunc("GET /browsers/{id}/files/{guid}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("guid") != "g/1" {
			fail(w, http.StatusNotFound, "not_found")
			return
		}
		_, _ = io.WriteString(w, "data")
	})
	l, err := net.Listen("unix", filepath.Join(dir, browsers.ServiceSocket))
	ok(t, err)
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })

	ok(t, c.Healthy(ctx))
	list, err := c.List(ctx)
	if err != nil || len(list) != 1 || list[0].ID != "br_1" || list[0].Mem != 5 {
		t.Fatalf("%+v %v", list, err)
	}
	want := browsers.Spec{Profile: "p-1", Lang: "ja-JP", Proxy: "http://u:p@h:1", Mobile: true}
	ok(t, c.Start(ctx, "br_1", want))
	if spec != want {
		t.Fatalf("spec %+v", spec)
	}
	is(t, c.Start(ctx, "br_full", want), browsers.ErrFull)
	ok(t, c.Stop(ctx, "br_1")) // gone already
	if err := c.DeleteProfile(ctx, "p-1"); err == nil || !strings.Contains(err.Error(), "profile_busy") {
		t.Fatalf("busy profile: %v", err)
	}
	ws, err := c.CDP(ctx, "br_1")
	ok(t, err)
	if _, big, err := ws.Read(ctx); err != nil || len(big) != 1<<20 {
		t.Fatalf("read %d bytes: %v", len(big), err)
	}
	_ = ws.CloseNow()
	_, err = c.CDP(ctx, "br_2")
	is(t, err, browsers.ErrNotRunning)
	path, err := c.Upload(ctx, "br_1", "a b&c.txt", strings.NewReader("hi"))
	if err != nil || path != "/up/a b&c.txt/hi" {
		t.Fatalf("%q %v", path, err)
	}
	r, err := c.Download(ctx, "br_1", "g/1")
	ok(t, err)
	defer r.Close()
	if raw, _ := io.ReadAll(r); string(raw) != "data" {
		t.Fatalf("%q", raw)
	}
	_, err = c.Download(ctx, "br_1", "g2")
	is(t, err, browsers.ErrNotFound)
}

func TestPublicAddr(t *testing.T) {
	deny, err := browsers.ParseDeny("51.81.1.2, 2607:5300:203:1::7")
	ok(t, err)
	for a, want := range map[string]bool{"8.8.8.8": true, "2606:4700::1": true, "127.0.0.1": false, "10.1.2.3": false,
		"172.42.0.1": true, "172.17.0.1": false, "100.64.0.1": false, "169.254.169.254": false, "0.0.0.0": false, "::1": false, "::": false,
		"::ffff:10.0.0.1": false, "::ffff:8.8.8.8": true, "64:ff9b::a00:1": false, "2002:a00:1::": false, "fd00:ec2::254": false,
		"fe80::1%eth0": false, "224.0.0.1": false, "255.255.255.255": false, "51.81.1.2": false, "2607:5300:203:1:ffff::1": false,
		"2607:5300:203:2::1": true, "2606:4700::5efe:a00:1": false} {
		if got := browsers.PublicAddr(netip.MustParseAddr(a), deny); got != want {
			t.Errorf("%s public = %v", a, got)
		}
	}
	if _, err := browsers.ParseDeny("nonsense"); err == nil {
		t.Error("parsed nonsense")
	}
}

// TestUploadTooLong: a body over its limit is the caller's fault, not a service that is away.
func TestUploadTooLong(t *testing.T) {
	dir, err := os.MkdirTemp("", "bd")
	ok(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, browsers.ServiceSocket))
	ok(t, err)
	srv := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body) })}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	body := http.MaxBytesReader(nil, io.NopCloser(io.LimitReader(zeros{}, 2<<20)), 1<<20)
	_, err = browsers.NewClient(dir).Upload(context.Background(), "br_1", "big", body)
	var long *http.MaxBytesError
	if !errors.As(err, &long) {
		t.Fatalf("got %v", err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }
