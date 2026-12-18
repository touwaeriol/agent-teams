package nodegw

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// TestSpeakerCache: a session's speaker (or its absence) is reused until speakerTTL, and a full
// cache drops expired entries first, then everything, instead of growing.
func TestSpeakerCache(t *testing.T) {
	var c speakers
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	lead := &Speaker{ProjectID: "p", Name: "lead-1"}
	c.put("n/s1", lead, now)
	c.put("n/s2", nil, now)
	if s, ok := c.get("n/s1", now.Add(speakerTTL)); !ok || s != lead {
		t.Fatalf("cached speaker %v %v", s, ok)
	}
	if s, ok := c.get("n/s2", now); !ok || s != nil {
		t.Fatalf("cached absence %v %v", s, ok)
	}
	if _, ok := c.get("n/s1", now.Add(speakerTTL+time.Second)); ok {
		t.Fatal("expired entry reused")
	}
	for i := range speakerCap {
		c.put(fmt.Sprintf("n/x%d", i), nil, now.Add(time.Minute))
	}
	if len(c.entries) > speakerCap {
		t.Fatalf("cache grew to %d", len(c.entries))
	}
	if _, ok := c.get("n/s1", now); ok {
		t.Fatal("expired entries kept when full")
	}
	if !slices.Contains(Features, FeatureTextDelta) {
		t.Fatal("console does not offer text_delta")
	}
}
