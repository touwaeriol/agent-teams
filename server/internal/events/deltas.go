package events

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
)

// UnwatchDelay is how long a session keeps streaming after its last viewer left (api.md §1.3).
const UnwatchDelay = 30 * time.Second

// MaxEntries caps the conversation entries kept for a watched session (a snapshot's size).
const MaxEntries = 500

// update is one frame for a session's viewers: live text (stream.delta) or entries (session.entries).
type update struct {
	text     string
	entries  []protocol.RunEntry // nil: a delta
	snapshot bool
}

// deltas fans a session's live output out to its viewers (in this process only) and keeps the
// latest entry table of the sessions being watched (viewers, or within UnwatchDelay of the last).
type deltas struct {
	mu      sync.Mutex
	viewers map[string]map[chan update]struct{}
	timers  map[string]*time.Timer
	entries map[string][]protocol.RunEntry
	unwatch time.Duration // UnwatchDelay (tests shorten it)
}

func newDeltas() *deltas {
	return &deltas{viewers: map[string]map[chan update]struct{}{}, timers: map[string]*time.Timer{},
		entries: map[string][]protocol.RunEntry{}, unwatch: UnwatchDelay}
}

// Delta delivers live output of a session to its viewers (drops when a viewer is slow).
func (h *Hub) Delta(sessionID, text string) {
	h.delta.mu.Lock()
	defer h.delta.mu.Unlock()
	h.delta.send(sessionID, update{text: text})
}

// Entries merges a session.entries frame into the session's table and passes it on to the
// viewers: a snapshot as the whole (capped) table, otherwise the entries as they came. Frames for
// a session nobody watches are dropped.
func (h *Hub) Entries(sessionID string, snapshot bool, entries []protocol.RunEntry) {
	d := h.delta
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.viewers[sessionID]) == 0 && d.timers[sessionID] == nil {
		return
	}
	table := mergeEntries(d.entries[sessionID], snapshot, entries)
	d.entries[sessionID] = table
	if snapshot {
		entries = table
	}
	d.send(sessionID, update{entries: slices.Clone(entries), snapshot: snapshot})
}

// mergeEntries applies a frame to a table kept in seq order: a snapshot replaces it, other
// entries replace the one with the same seq or tool_use_id, or are inserted. The oldest go past MaxEntries.
func mergeEntries(table []protocol.RunEntry, snapshot bool, entries []protocol.RunEntry) []protocol.RunEntry {
	if snapshot {
		table = make([]protocol.RunEntry, 0, len(entries))
	}
	for _, e := range entries {
		table = upsertEntry(table, e)
	}
	if over := len(table) - MaxEntries; over > 0 {
		table = slices.Clone(table[over:])
	}
	return table
}

func upsertEntry(table []protocol.RunEntry, e protocol.RunEntry) []protocol.RunEntry {
	if i := slices.IndexFunc(table, func(x protocol.RunEntry) bool { return sameEntry(x, e) }); i >= 0 {
		table[i] = e
		return table
	}
	i, _ := slices.BinarySearchFunc(table, e.Seq, func(x protocol.RunEntry, seq int) int { return cmp.Compare(x.Seq, seq) })
	return slices.Insert(table, i, e)
}

func sameEntry(a, b protocol.RunEntry) bool {
	return a.Seq == b.Seq || (a.ToolUseID != nil && b.ToolUseID != nil && *a.ToolUseID == *b.ToolUseID)
}

// Watching reports whether a session has viewers.
func (h *Hub) Watching(sessionID string) bool {
	h.delta.mu.Lock()
	defer h.delta.mu.Unlock()
	return len(h.delta.viewers[sessionID]) > 0
}

// Watched lists the sessions that have viewers.
func (h *Hub) Watched() []string {
	h.delta.mu.Lock()
	defer h.delta.mu.Unlock()
	ids := make([]string, 0, len(h.delta.viewers))
	for id := range h.delta.viewers {
		ids = append(ids, id)
	}
	return ids
}

// SessionStream is what serving one session's live output needs from the API layer.
type SessionStream struct {
	// Watch runs with true for the first viewer and with false UnwatchDelay after the last one left.
	Watch func(on bool)
	// Entry is the JSON shape of one entry in an entries frame.
	Entry func(protocol.RunEntry) any
}

// ServeSession streams a session's live output: event delta {text} and event entries
// {snapshot, entries}; a viewer joining while a table is kept gets it first as a snapshot.
func (h *Hub) ServeSession(ctx context.Context, w Writer, sessionID string, s SessionStream) error {
	ch, first, table := h.delta.join(sessionID)
	if first {
		s.Watch(true)
	}
	defer func() {
		if h.delta.leave(sessionID, ch) {
			h.delta.later(sessionID, func() { s.Watch(false) })
		}
	}()
	if _, err := fmt.Fprint(w.W, ": watching\n\n"); err != nil {
		return err
	}
	if table != nil {
		if err := writeUpdate(w, update{entries: table, snapshot: true}, s.Entry); err != nil {
			return err
		}
	}
	w.Flush()
	return h.pump(ctx, w, ch, s.Entry)
}

func (h *Hub) pump(ctx context.Context, w Writer, ch chan update, entry func(protocol.RunEntry) any) error {
	ping := time.NewTicker(h.Ping)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case u := <-ch:
			if err := writeUpdate(w, u, entry); err != nil {
				return err
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w.W, ": ping\n\n"); err != nil {
				return err
			}
		}
		w.Flush()
	}
}

func writeUpdate(w Writer, u update, entry func(protocol.RunEntry) any) error {
	event, data := "delta", any(map[string]string{"text": u.text})
	if u.entries != nil {
		views := make([]any, len(u.entries))
		for i, e := range u.entries {
			views[i] = entry(e)
		}
		event, data = "entries", map[string]any{"snapshot": u.snapshot, "entries": views}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w.W, "event: %s\ndata: %s\n\n", event, raw)
	return err
}

// send passes an update to the session's viewers (d.mu held); a slow viewer misses it.
func (d *deltas) send(sessionID string, u update) {
	for ch := range d.viewers[sessionID] {
		select {
		case ch <- u:
		default:
		}
	}
}

// join adds a viewer; first when it is the only one, table = a copy of the kept entries (nil: none).
func (d *deltas) join(sessionID string) (chan update, bool, []protocol.RunEntry) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if t, ok := d.timers[sessionID]; ok {
		t.Stop()
		delete(d.timers, sessionID)
	}
	if d.viewers[sessionID] == nil {
		d.viewers[sessionID] = map[chan update]struct{}{}
	}
	ch := make(chan update, 256)
	first := len(d.viewers[sessionID]) == 0
	d.viewers[sessionID][ch] = struct{}{}
	var table []protocol.RunEntry
	if kept, ok := d.entries[sessionID]; ok {
		table = append([]protocol.RunEntry{}, kept...)
	}
	return ch, first, table
}

// leave removes a viewer; true when it was the last one.
func (d *deltas) leave(sessionID string, ch chan update) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.viewers[sessionID], ch)
	if len(d.viewers[sessionID]) > 0 {
		return false
	}
	delete(d.viewers, sessionID)
	return true
}

// later runs fn and drops the session's entries UnwatchDelay from now unless a viewer joined meanwhile.
func (d *deltas) later(sessionID string, fn func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.timers[sessionID] = time.AfterFunc(d.unwatch, func() {
		d.mu.Lock()
		delete(d.timers, sessionID)
		empty := len(d.viewers[sessionID]) == 0
		if empty {
			delete(d.entries, sessionID)
		}
		d.mu.Unlock()
		if empty {
			fn()
		}
	})
}
