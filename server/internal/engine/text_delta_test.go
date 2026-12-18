package engine_test

import (
	"slices"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

func (a *fakeAgent) textDelta(segment string, seq int, text string) {
	a.t.Helper()
	sendTextDelta(a, a.session, segment, seq, text)
}

func sendTextDelta(a *fakeAgent, session, segment string, seq int, text string) {
	a.t.Helper()
	ctx, cancel := a.w.waitCtx()
	defer cancel()
	if err := a.node.SendUnreliable(ctx, protocol.TypeSessionTextDelta, protocol.SessionTextDelta{SessionID: protocol.SessionID(session),
		SegmentID: protocol.SegmentID(segment), Seq: seq, Text: text, At: time.Now().UTC()}); err != nil {
		a.t.Fatal(err)
	}
}

// TestTextDeltaStream (#169): the console offers text_delta; a lead's and the coordinator's
// session.text_delta reach the project stream as message_delta (thread filter applies), frames of a
// run (member) or of an unknown session are dropped without closing the link, and nothing is stored
// or acknowledged.
func TestTextDeltaStream(t *testing.T) {
	tm := startTeam(t)

	all := tm.b.stream("/api/projects/"+tm.projectID+"/events", "")
	thread := tm.b.stream("/api/projects/"+tm.projectID+"/events?thread=1", "")
	events, lastSeq := countRows(t, tm.w, `SELECT count(*) FROM at_events WHERE project_id = $1`, tm.projectID), tm.n.LastSeq()

	tm.dev.textDelta("run:0", 0, "成员的草稿")
	sendTextDelta(tm.lead, "s_unknown", "x:0", 0, "别人的会话")
	tm.lead.textDelta("t1:0", 0, "先看")
	tm.lead.textDelta("t1:0", 1, "代码")
	f := all.wait(t, "message_delta", `"segment_id":"t1:0"`, `"seq":1`, `"text":"代码"`, `"thread_no":1`, `"author":"lead-1"`,
		`"thread_id":"`+tm.thread.ID+`"`)
	if f.ID != "" {
		t.Fatalf("live frame with an id: %+v", f)
	}
	thread.wait(t, "message_delta", `"text":"代码"`)
	for _, s := range []*sse{all, thread} {
		if _, ok := s.find("message_delta", []string{"草稿"}); ok {
			t.Fatal("a member's draft was streamed")
		}
		if _, ok := s.find("message_delta", []string{"别人的会话"}); ok {
			t.Fatal("an unknown session's draft was streamed")
		}
	}
	if got := countRows(t, tm.w, `SELECT count(*) FROM at_events WHERE project_id = $1`, tm.projectID); got != events {
		t.Fatalf("live frames stored: %d events, was %d", got, events)
	}
	if tm.n.LastSeq() != lastSeq {
		t.Fatalf("live frames took reliable seqs: %d, was %d", tm.n.LastSeq(), lastSeq)
	}

	_, coord := projectChat(t, tm, tm.coordinatorConv(t), map[string]any{"content": "看看"})
	coord.textDelta("c1:0", 0, "好的")
	all.wait(t, "message_delta", `"segment_id":"c1:0"`, `"thread_id":null`, `"author":"coordinator"`)
	tm.lead.textDelta("t1:1", 0, "之后")
	thread.wait(t, "message_delta", `"segment_id":"t1:1"`)
	if _, ok := thread.find("message_delta", []string{"c1:0"}); ok {
		t.Fatal("the coordinator's draft passed the thread filter")
	}

	// A daemon that announces text_delta is told it may send it (last: a second node would take sessions).
	var node nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "streams"}, &node)
	n2 := tm.w.connect(node.Token, nodetest.Options{Features: []string{"sessions", nodegw.FeatureTextDelta}})
	if !slices.Contains(n2.Welcome.Features, nodegw.FeatureTextDelta) {
		t.Fatalf("welcome features %v", n2.Welcome.Features)
	}
}
