package nodegw

import (
	"context"
	"sync"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// FeatureTextDelta: the daemon sends session.text_delta, the live text of a segment
// (protocol.md §4.6).
const FeatureTextDelta = "text_delta"

// Speaker is the coordinator or lead a session.text_delta comes from, and where its chat is.
type Speaker struct {
	ProjectID  string
	EmployeeID string
	Name       string
	ThreadID   *string // nil: the coordinator's chat
	ThreadNo   *int
}

// TextDelta is what the handler gets for a session.text_delta (typ session.text_delta): the
// frame and its speaker. Frames of other sessions (members, runs, foreign or closed sessions)
// are dropped here without an error: they are best effort and only ever shown.
type TextDelta struct {
	*protocol.SessionTextDelta
	Speaker Speaker
}

// speakerTTL is how long a session's speaker (or its absence) is reused: a paragraph streams
// dozens of frames a second, which must not cost a query each. A session moved or closed
// meanwhile may stream to its chat for at most this long.
const speakerTTL = 15 * time.Second

// speakerCap bounds the cache; when full, expired entries go first, then everything.
const speakerCap = 4096

type speakerEntry struct {
	speaker *Speaker // nil: drop this session's frames
	until   time.Time
}

// speakers caches session → speaker per node (a TTL map rather than an LRU: entries are few,
// short-lived and cheap to load again).
type speakers struct {
	mu      sync.Mutex
	entries map[string]speakerEntry
}

func (c *speakers) get(key string, now time.Time) (*Speaker, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || now.After(e.until) {
		return nil, false
	}
	return e.speaker, true
}

func (c *speakers) put(key string, s *Speaker, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]speakerEntry{}
	}
	if len(c.entries) >= speakerCap {
		for k, e := range c.entries {
			if now.After(e.until) {
				delete(c.entries, k)
			}
		}
	}
	if len(c.entries) >= speakerCap {
		clear(c.entries)
	}
	c.entries[key] = speakerEntry{speaker: s, until: now.Add(speakerTTL)}
}

// textDelta hands a coordinator's or lead's live text to the handler; nothing here closes the
// link (a lost frame is only a gap in a draft).
func (l *link) textDelta(ctx context.Context, m *protocol.SessionTextDelta) error {
	if l.g.handler == nil {
		return nil
	}
	s, err := l.g.speaker(ctx, l.node, string(m.SessionID))
	if err != nil {
		l.g.log.Warn("session.text_delta speaker", "node_id", l.node.ID, "err", err)
	}
	if s == nil {
		return nil
	}
	if err := l.g.handler.Handle(ctx, l.node, protocol.TypeSessionTextDelta, &TextDelta{SessionTextDelta: m, Speaker: *s}); err != nil {
		l.g.log.Warn("session.text_delta failed", "node_id", l.node.ID, "err", err)
	}
	return nil
}

// speaker is the coordinator or lead of a live session of this node; nil for anything else.
func (g *Gateway) speaker(ctx context.Context, node store.Node, sessionID string) (*Speaker, error) {
	key, now := node.ID+"/"+sessionID, g.now()
	if s, ok := g.speakers.get(key, now); ok {
		return s, nil
	}
	s, err := g.loadSpeaker(ctx, node, sessionID)
	if err != nil {
		return nil, err
	}
	g.speakers.put(key, s, now)
	return s, nil
}

func (g *Gateway) loadSpeaker(ctx context.Context, node store.Node, sessionID string) (*Speaker, error) {
	var rows []struct {
		Speaker
		Tier string
	}
	err := g.core.Pool.Gorm(ctx).Table("at_agent_sessions a").
		Select("e.project_id, e.id AS employee_id, e.name, e.tier, e.thread_id, t.no AS thread_no").
		Joins("JOIN at_employees e ON e.id = a.employee_id").Joins("JOIN at_projects p ON p.id = e.project_id").
		Joins("LEFT JOIN at_threads t ON t.id = e.thread_id").
		Where("a.id = ? AND a.node_id = ? AND p.user_id = ? AND a.state <> 'closed'", sessionID, node.ID, node.UserID).
		Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, core.MapErr(err)
	}
	if r := rows[0]; r.Tier == "coordinator" || r.Tier == "lead" {
		return &r.Speaker, nil
	}
	return nil, nil
}
