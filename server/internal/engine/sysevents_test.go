package engine_test

import (
	"encoding/json"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// eventRow is a stored platform message: its row fields and meta.event (#105).
type eventRow struct {
	Role, Kind, Author, To string
	Event                  core.SystemEvent
}

// newestEvent reads the newest message of conv whose content starts with prefix and checks it is
// a system event of type typ.
func newestEvent(t *testing.T, w *world, conv, prefix, typ string) eventRow {
	t.Helper()
	var r eventRow
	var raw []byte
	err := store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT role, kind, author, COALESCE(meta->>'to', ''), COALESCE(meta->'event', 'null')
		FROM at_messages WHERE conversation_id = $1 AND starts_with(content, $2) ORDER BY id DESC LIMIT 1`, conv, prefix).
		Scan(&r.Role, &r.Kind, &r.Author, &r.To, &raw)
	if err != nil {
		t.Fatalf("message %q: %v", prefix, err)
	}
	if err := json.Unmarshal(raw, &r.Event); err != nil {
		t.Fatal(err)
	}
	if r.Role != "system" || r.Kind != core.EventKind || r.Event.Type != typ {
		t.Fatalf("message %q stored as %s/%s %+v, want a %s event", prefix, r.Role, r.Kind, r.Event, typ)
	}
	return r
}

// ref is the event's reference (zero when it has none).
func (r eventRow) ref() core.SystemEventRef {
	if r.Event.Ref == nil {
		return core.SystemEventRef{}
	}
	return *r.Event.Ref
}
