package engine_test

import (
	"context"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// say sends a text event: a paragraph finished mid-turn, or the turn's final text.
func say(a *fakeAgent, text string, final bool) {
	a.event("text", func(ev *protocol.SessionEvent) { ev.Text, ev.Final = &text, &final })
}

// leaderLines is the author's replies in the conversation, oldest first, with their segment mark.
func leaderLines(t *testing.T, tm *team, conv, author string) []string {
	t.Helper()
	var out []string
	for _, m := range threadMessages(t, tm, conv) {
		if m.Role != "leader" || m.Author != author {
			continue
		}
		if m.Meta[core.SegmentMeta] == true {
			out = append(out, "~"+m.Content)
			continue
		}
		out = append(out, m.Content)
	}
	return out
}

func waitLines(t *testing.T, tm *team, conv, author string, want ...string) {
	t.Helper()
	var got []string
	eventually(t, "replies "+author, func() bool {
		got = leaderLines(t, tm, conv, author)
		return equalLines(got, want)
	})
}

func equalLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestReplySegments (#169): each paragraph a lead or the coordinator finishes mid-turn is a chat
// message (marked segment) with its message event right away; the turn's final text that repeats
// the last paragraph turns it into the reply instead of a second copy, another final text is its
// own reply. A segment does not end the user's turn for open_thread's source. Members' paragraphs
// stay out of the chat.
func TestReplySegments(t *testing.T) {
	tm := startTeam(t)
	thread := tm.thread.ID

	say(tm.lead, "先看看代码。", false)
	waitLines(t, tm, thread, "lead-1", "~先看看代码。")
	if n := countRows(t, tm.w, `SELECT count(*) FROM at_events WHERE thread_id = $1 AND type = 'message'
		AND payload->'message'->>'content' = '先看看代码。'`, thread); n != 1 {
		t.Fatalf("segment message events %d", n)
	}
	say(tm.lead, "改好了。", false)
	say(tm.lead, "改好了。", true)
	waitLines(t, tm, thread, "lead-1", "~先看看代码。", "改好了。")

	// A final text other than the last paragraph is recorded as well.
	say(tm.lead, "跑一下测试。", false)
	say(tm.lead, "测试通过，可以合并。", true)
	waitLines(t, tm, thread, "lead-1", "~先看看代码。", "改好了。", "~跑一下测试。", "测试通过，可以合并。")
	// The same words in a later turn are a new reply: the earlier one is not a segment any more.
	say(tm.lead, "改好了。", true)
	waitLines(t, tm, thread, "lead-1", "~先看看代码。", "改好了。", "~跑一下测试。", "测试通过，可以合并。", "改好了。")

	// A member's paragraphs stay out of the chat; its final text is activity as before.
	say(tm.dev, "成员的中间段落", false)
	say(tm.dev, "成员做完了", true)
	eventually(t, "member activity", func() bool {
		return countRows(t, tm.w, `SELECT count(*) FROM at_events WHERE thread_id = $1 AND type = 'activity'
			AND payload::text LIKE '%成员做完了%'`, thread) == 1
	})
	if n := countRows(t, tm.w, `SELECT count(*) FROM at_messages WHERE content LIKE '成员%'`); n != 0 {
		t.Fatalf("member texts in a chat: %d", n)
	}
	if n := countRows(t, tm.w, `SELECT count(*) FROM at_events WHERE payload::text LIKE '%成员的中间段落%'`); n != 0 {
		t.Fatalf("member paragraph emitted: %d", n)
	}

	// The coordinator's paragraph before open_thread: the user's message is still the source.
	conv := tm.coordinatorConv(t)
	msgs, coord := projectChat(t, tm, conv, map[string]any{"content": "修一下登录页"})
	say(coord, "好的，我开个讨论串。", false)
	waitLines(t, tm, conv, "coordinator", "~好的，我开个讨论串。")
	out := openThread(t, coord, map[string]any{"title": "登录页", "brief": "修登录页"})
	if src := getDispatch(t, tm, out.ThreadID).Dispatch.Source; src == nil || src.MessageID != msgs[0].ID {
		t.Fatalf("dispatch source after a segment %+v", src)
	}
	say(coord, "已开 #2。", true)
	waitLines(t, tm, conv, "coordinator", "~好的，我开个讨论串。", "已开 #2。")

	// With the node's segment ids (streamed drafts) the final text of the same id is the reply,
	// whatever its text, and the id stays in meta.segment_id.
	byID := func(f func(ctx context.Context, tx *core.Tx, lead core.Employee) error) {
		t.Helper()
		err := tm.w.e.Core.InTx(tm.w.ctx, func(tx *core.Tx) error {
			lead, err := core.EmployeeByName(tm.w.ctx, tx, tm.projectID, &thread, "lead-1")
			if err != nil {
				return err
			}
			return f(tm.w.ctx, tx, lead)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	byID(func(ctx context.Context, tx *core.Tx, lead core.Employee) error {
		return tm.w.e.Orch.RecordSegment(ctx, tx, lead, "草稿", "s1")
	})
	byID(func(ctx context.Context, tx *core.Tx, lead core.Employee) error {
		return tm.w.e.Orch.RecordTurnReply(ctx, tx, lead, "草稿补全", "s1")
	})
	byID(func(ctx context.Context, tx *core.Tx, lead core.Employee) error {
		return tm.w.e.Orch.RecordTurnReply(ctx, tx, lead, "草稿补全", "s2")
	})
	var ids []string
	for _, m := range threadMessages(t, tm, thread) {
		if m.Author == "lead-1" && m.Content == "草稿补全" && m.Meta[core.SegmentMeta] == nil {
			id, _ := m.Meta[core.SegmentIDMeta].(string)
			ids = append(ids, id)
		}
	}
	if !equalLines(ids, []string{"s1", "s2"}) {
		t.Fatalf("replies by segment id %v", ids)
	}
}

// TestSegmentIDFromNode (#169): the segment_id of the node's text events goes through the router
// into meta.segment_id; the final text with the paragraph's id becomes that message.
func TestSegmentIDFromNode(t *testing.T) {
	tm := startTeam(t)
	seg := protocol.SegmentID("turn9:0")
	text := func(s string, final bool) {
		tm.lead.event("text", func(ev *protocol.SessionEvent) { ev.Text, ev.Final, ev.SegmentID = &s, &final, &seg })
	}
	text("草稿", false)
	waitLines(t, tm, tm.thread.ID, "lead-1", "~草稿")
	text("草稿写完了", true)
	waitLines(t, tm, tm.thread.ID, "lead-1", "草稿写完了")
	for _, m := range threadMessages(t, tm, tm.thread.ID) {
		if m.Author == "lead-1" && m.Meta[core.SegmentIDMeta] != "turn9:0" {
			t.Fatalf("meta %v", m.Meta)
		}
	}
}
