package events

import (
	"bytes"
	"context"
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
