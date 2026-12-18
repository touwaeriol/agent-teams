package engine_test

import (
	"fmt"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
)

// TestDeliveredMessageEvent: a user message is emitted without delivered_at, and again with it
// once the session took it (session.delivered), in the coordinator's chat and in a thread's.
func TestDeliveredMessageEvent(t *testing.T) {
	tm := startTeam(t)
	s := tm.b.stream("/api/projects/"+tm.projectID+"/events", "")
	msgs, _ := projectChat(t, tm, tm.coordinatorConv(t), map[string]any{"content": "进度提示"})
	if msgs[0].DeliveredAt != nil {
		t.Fatalf("delivered before the node said so: %+v", msgs[0])
	}
	s.wait(t, "message", "进度提示", `"delivered_at"`, `"thread_no":null`)
	if got := threadMessages(t, tm, tm.coordinatorConv(t)); got[len(got)-1].DeliveredAt == nil {
		t.Fatalf("listed without delivered_at: %+v", got[len(got)-1])
	}

	tm.b.must(202, "POST", "/api/conversations/"+tm.thread.ID+"/messages", map[string]any{"content": "补充一句"}, nil)
	tm.lead.expectSend("补充一句")
	s.wait(t, "message", "补充一句", `"delivered_at"`, `"thread_no":1`)
}

// TestQueuedReasonAndToolFrames: a session queued while its node is held for maintenance says so
// (substate maintenance and its bubble), and each new tool of a turn sends a status frame naming it
// even when the state stays the same (platform tools all read thinking).
func TestQueuedReasonAndToolFrames(t *testing.T) {
	tm := startTeam(t)
	s := tm.b.stream("/api/projects/"+tm.projectID+"/events", "")
	_, coord := projectChat(t, tm, tm.coordinatorConv(t), map[string]any{"content": "看看"})

	detail := "node is held for maintenance"
	gen := protocol.OpenGen(coord.gen)
	coord.send(protocol.TypeSessionState, protocol.SessionState{SessionID: protocol.SessionID(coord.session), OpenGen: &gen,
		State: "queued", Detail: &detail})
	s.wait(t, "status", `"state":"queued"`, `"substate":"maintenance"`, "节点维护中，结束后就送达")

	reportState(coord, "active")
	coord.event("turn_started", func(ev *protocol.SessionEvent) {
		ev.TriggerMsgIds, ev.Tools = []protocol.MsgID{"m_x"}, []string{"mcp__platform__list_threads"}
	})
	reportState(coord, "turn_running")
	for i, tool := range []string{"mcp__platform__list_threads", "mcp__platform__thread_status"} {
		coord.event("tool_started", func(ev *protocol.SessionEvent) {
			ev.Tool, ev.Category, ev.ToolUseID, ev.Summary = &tool, ptr("platform"), ptr(fmt.Sprintf("tu%d", i)), ptr("")
		})
		f := s.wait(t, "status", `"cause":"tool_started:`+tool+`"`)
		if !strings.Contains(f.Data, `"state":"thinking"`) {
			t.Fatalf("platform tool frame: %s", f.Data)
		}
	}
}
