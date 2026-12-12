package events

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/fanout"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// The keep-alive is a named event (EventSource never shows comments to the page), and the
// first one carries the current seq so a reconnect resumes instead of skipping events.
func TestServePingIsANamedEvent(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := &Hub{fan: fanout.New(nil, log), log: log, Ping: 10 * time.Millisecond}
	src := Source{Channel: "user:u1",
		After:   func(context.Context, int64, time.Time, int) ([]core.Event, error) { return nil, nil },
		Current: func(context.Context) (int64, error) { return 3, nil }}
	var out lockedBuf
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := h.Serve(ctx, Writer{W: &out, Flush: func() {}}, src, -1); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "id: 3\nevent: ping\ndata: {}\n\n") || strings.Count(out.String(), "event: ping") < 2 {
		t.Fatalf("no ping event in %q", out.String())
	}
}

// A stream with a greeting sends it once caught up, with the cursor as id: first on a fresh
// connection (in place of the ping), after the replay or the reset otherwise.
func TestServeGreetsOnceCaughtUp(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := &Hub{fan: fanout.New(nil, log), log: log, Ping: time.Hour}
	old := time.Now().Add(-time.Minute)
	src := Source{Channel: "user:u1",
		After: func(_ context.Context, after int64, _ time.Time, _ int) ([]core.Event, error) {
			if after >= 5 {
				return nil, nil
			}
			return []core.Event{{Seq: 5, Type: "notification", Data: json.RawMessage(`{"op":"send"}`), CreatedAt: old}}, nil
		},
		Current: func(context.Context) (int64, error) { return 5, nil },
		Greet: func(context.Context) (string, json.RawMessage, error) {
			return "notification", json.RawMessage(`{"op":"badge","tag":"badge","unread_total":0}`), nil
		}}
	badge := "event: notification\ndata: {\"op\":\"badge\",\"tag\":\"badge\",\"unread_total\":0}\n\n"
	for _, c := range []struct {
		last int64
		want string
	}{
		{-1, "id: 5\n" + badge},
		{4, "id: 5\nevent: notification\ndata: {\"op\":\"send\"}\n\nid: 5\n" + badge},
		{2, "id: 5\nevent: reset\ndata: {}\n\nid: 5\n" + badge},
	} {
		var out lockedBuf
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		if err := h.Serve(ctx, Writer{W: &out, Flush: func() {}}, src, c.last); err != nil {
			t.Fatal(err)
		}
		cancel()
		if out.String() != c.want {
			t.Fatalf("last %d: %q, want %q", c.last, out.String(), c.want)
		}
	}
}
