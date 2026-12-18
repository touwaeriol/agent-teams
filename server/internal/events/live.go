package events

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// EvMessageDelta is the live text of a coordinator's or lead's paragraph as it is written
// (api.md §1.1): not stored, no event id, best effort.
const EvMessageDelta = "message_delta"

// liveFrame is one frame on a project's live channel.
type liveFrame struct {
	Type     string          `json:"type"`
	ThreadNo *int            `json:"thread_no,omitempty"`
	Data     json.RawMessage `json:"data"`
}

// Live pushes a frame to the project's open streams without storing it: no seq, no replay
// (a stream that was not open misses it). threadNo is for the streams' thread filter.
func (h *Hub) Live(ctx context.Context, projectID string, threadNo *int, typ string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		h.log.Warn("live event", "project_id", projectID, "type", typ, "err", err)
		return
	}
	raw, _ := json.Marshal(liveFrame{Type: typ, ThreadNo: threadNo, Data: data})
	h.fan.Broadcast(ctx, core.ProjectLiveChannel(projectID), string(raw))
}

// live writes a live frame (no id line: the browser's Last-Event-ID stays where it was).
func (s *session) live(msg string) error {
	var f liveFrame
	if json.Unmarshal([]byte(msg), &f) != nil || f.Type == "" {
		return nil
	}
	if s.src.Keep != nil && !s.src.Keep(core.Event{Type: f.Type, ThreadNo: f.ThreadNo}) {
		return nil
	}
	if _, err := fmt.Fprintf(s.w.W, "event: %s\ndata: %s\n\n", f.Type, f.Data); err != nil {
		return err
	}
	s.w.Flush()
	return nil
}
