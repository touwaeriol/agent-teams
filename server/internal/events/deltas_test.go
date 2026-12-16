package events

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
)

func entry(seq int, kind protocol.RunEntryKind, toolUseID string) protocol.RunEntry {
	e := protocol.RunEntry{Seq: seq, Kind: kind, At: time.Date(2026, 12, 16, 8, 0, seq, 0, time.UTC)}
	if toolUseID != "" {
		e.ToolUseID = &toolUseID
	}
	return e
}

func seqs(es []protocol.RunEntry) []int {
	out := make([]int, len(es))
	for i, e := range es {
		out[i] = e.Seq
	}
	return out
}

// A snapshot replaces the table; other entries are inserted in seq order or replace the one with
// the same seq or tool_use_id; past MaxEntries the oldest go.
func TestMergeEntries(t *testing.T) {
	table := mergeEntries(nil, true, []protocol.RunEntry{entry(3, "tool", "tu1"), entry(1, "message", "")})
	ok := true
	ended := entry(3, "tool", "tu1")
	ended.Ok = &ok
	table = mergeEntries(table, false, []protocol.RunEntry{entry(2, "thinking", ""), ended, entry(4, "message", "")})
	if got := seqs(table); len(got) != 4 || got[0] != 1 || got[1] != 2 || got[2] != 3 || got[3] != 4 {
		t.Fatalf("seqs %v", got)
	}
	if table[2].Ok == nil || !*table[2].Ok {
		t.Fatal("tool_ended did not replace the running tool entry")
	}
	table = mergeEntries(table, true, []protocol.RunEntry{entry(9, "message", "")})
	if got := seqs(table); len(got) != 1 || got[0] != 9 {
		t.Fatalf("snapshot kept old entries: %v", got)
	}
	many := make([]protocol.RunEntry, MaxEntries+20)
	for i := range many {
		many[i] = entry(i+1, "message", "")
	}
	table = mergeEntries(nil, false, many)
	if len(table) != MaxEntries || table[0].Seq != 21 || table[MaxEntries-1].Seq != MaxEntries+20 {
		t.Fatalf("cap: %d entries from %d", len(table), table[0].Seq)
	}
}

func testHub() *Hub {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &Hub{log: log, Ping: time.Hour, delta: newDeltas()}
}

type sessionFrame struct {
	Event string
	Data  struct {
		Text     string            `json:"text"`
		Snapshot bool              `json:"snapshot"`
		Entries  []json.RawMessage `json:"entries"`
	}
}

// frames parses the event frames written so far.
func frames(t *testing.T, out *lockedBuf) []sessionFrame {
	t.Helper()
	var fs []sessionFrame
	for _, block := range strings.Split(out.String(), "\n\n") {
		var f sessionFrame
		for _, line := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				f.Event = v
			}
			if v, ok := strings.CutPrefix(line, "data: "); ok {
				if err := json.Unmarshal([]byte(v), &f.Data); err != nil {
					t.Fatalf("data %q: %v", v, err)
				}
			}
		}
		if f.Event != "" {
			fs = append(fs, f)
		}
	}
	return fs
}

func waitFrames(t *testing.T, out *lockedBuf, n int) []sessionFrame {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fs := frames(t, out); len(fs) >= n {
			return fs
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("fewer than %d frames in %q", n, out.String())
	return nil
}

type viewer struct {
	out    lockedBuf
	cancel context.CancelFunc
	done   chan struct{}
}

func (h *Hub) view(sessionID string, watch func(bool)) *viewer {
	v := &viewer{done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	entry := func(e protocol.RunEntry) any { return map[string]any{"id": e.Seq, "kind": e.Kind} }
	go func() {
		defer close(v.done)
		_ = h.ServeSession(ctx, Writer{W: &v.out, Flush: func() {}}, sessionID, SessionStream{Watch: watch, Entry: entry})
	}()
	return v
}

func (v *viewer) leave() { v.cancel(); <-v.done }

// Viewers get delta and entries frames; one joining later first gets the kept table as a
// snapshot; the table is dropped with the unwatch after the last viewer left, and frames for an
// unwatched session are not kept.
func TestServeSessionEntries(t *testing.T) {
	h := testHub()
	h.delta.unwatch = 20 * time.Millisecond
	watches := make(chan bool, 4)
	watch := func(on bool) { watches <- on }

	h.Entries("s1", true, []protocol.RunEntry{entry(1, "message", "")}) // nobody watches: dropped
	v1 := h.view("s1", watch)
	if on := <-watches; !on {
		t.Fatal("first viewer did not turn the watch on")
	}
	if fs := frames(t, &v1.out); len(fs) != 0 {
		t.Fatalf("a table was kept before the watch: %+v", fs)
	}
	h.Delta("s1", "hel")
	h.Entries("s1", true, []protocol.RunEntry{entry(1, "message", ""), entry(2, "tool", "tu1")})
	h.Entries("s1", false, []protocol.RunEntry{entry(2, "tool", "tu1"), entry(3, "message", "")})
	fs := waitFrames(t, &v1.out, 3)
	if fs[0].Event != "delta" || fs[0].Data.Text != "hel" {
		t.Fatalf("delta frame %+v", fs[0])
	}
	if fs[1].Event != "entries" || !fs[1].Data.Snapshot || len(fs[1].Data.Entries) != 2 || string(fs[1].Data.Entries[1]) != `{"id":2,"kind":"tool"}` {
		t.Fatalf("snapshot frame %+v", fs[1])
	}
	if fs[2].Event != "entries" || fs[2].Data.Snapshot || len(fs[2].Data.Entries) != 2 {
		t.Fatalf("update frame %+v", fs[2])
	}

	v2 := h.view("s1", watch)
	fs = waitFrames(t, &v2.out, 1)
	if fs[0].Event != "entries" || !fs[0].Data.Snapshot || len(fs[0].Data.Entries) != 3 {
		t.Fatalf("a new viewer's first frame %+v", fs[0])
	}
	v1.leave()
	v2.leave()
	if on := <-watches; on {
		t.Fatal("the last viewer leaving did not turn the watch off")
	}
	h.delta.mu.Lock()
	_, kept := h.delta.entries["s1"]
	h.delta.mu.Unlock()
	if kept {
		t.Fatal("the table outlived the watch")
	}
	v3 := h.view("s1", watch)
	defer v3.leave()
	<-watches
	time.Sleep(30 * time.Millisecond)
	if fs := frames(t, &v3.out); len(fs) != 0 {
		t.Fatalf("a viewer after the release got %+v", fs)
	}
}
