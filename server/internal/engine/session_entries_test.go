package engine_test

import (
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// expectWatch waits for session.watch {on: true} of a session on a node.
func expectWatch(t *testing.T, rt *runTeam, n *nodetest.Node, sessionID string) {
	t.Helper()
	ctx, cancel := rt.w.waitCtx()
	defer cancel()
	if _, err := n.Wait(ctx, protocol.TypeSessionWatch, func(f nodetest.Frame) bool {
		return strings.Contains(string(f.Body), `"session_id":"`+sessionID+`"`) && strings.Contains(string(f.Body), `"on":true`)
	}); err != nil {
		t.Fatal(err)
	}
}

func (a *fakeAgent) entries(snapshot bool, es ...protocol.RunEntry) {
	a.t.Helper()
	ctx, cancel := a.w.waitCtx()
	defer cancel()
	gen := protocol.OpenGen(a.gen)
	if err := a.node.SendUnreliable(ctx, protocol.TypeSessionEntries, protocol.SessionEntries{
		SessionID: protocol.SessionID(a.session), OpenGen: &gen, Snapshot: snapshot, Entries: es}); err != nil {
		a.t.Fatal(err)
	}
}

// TestSessionEntriesStream: session.entries of a watched run reach the session stream as event
// entries (the AgentRunEntry shape, id = seq), a viewer joining later starts from a snapshot of the
// kept table, nothing is stored or acknowledged, and a reconnected node or a reopened session is
// asked to watch again.
func TestSessionEntriesStream(t *testing.T) {
	rt := startRunTeam(t)
	_, a1, _ := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "查一下竞品", ReadOnly: true})
	path := "/api/sessions/" + a1.session + "/stream"
	s1 := rt.b.stream(path, "")
	expectWatch(t, rt, rt.n, a1.session)

	count := func() (n int) {
		t.Helper()
		if err := rt.w.e.Core.Pool.Gorm(rt.w.ctx).Raw(`SELECT count(*) FROM at_events WHERE project_id = ?`, rt.projectID).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	events := count()
	lastSeq := rt.n.LastSeq()
	at := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	tool, tu, summary := "Bash", "tu1", "ls"
	a1.entries(true,
		protocol.RunEntry{Seq: 1, Kind: "message", Role: ptr("user"), Author: ptr("lead-1"), Content: ptr("查一下竞品"), At: at},
		protocol.RunEntry{Seq: 2, Kind: "tool", Tool: &tool, ToolUseID: &tu, Summary: &summary, At: at})
	s1.wait(t, "entries", `"snapshot":true`, `"id":1`, `"content":"查一下竞品"`, `"created_at":"2026-12-16T08:00:00Z"`, `"tool_use_id":"tu1"`)
	ok, ms := true, 7
	a1.entries(false, protocol.RunEntry{Seq: 2, Kind: "tool", Tool: &tool, ToolUseID: &tu, Summary: &summary, Ok: &ok, DurationMS: &ms, Output: ptr("a.txt"), At: at})
	s1.wait(t, "entries", `"snapshot":false`, `"id":2`, `"ok":true`, `"output":"a.txt"`)

	s2 := rt.b.stream(path, "")
	f := s2.wait(t, "entries", `"snapshot":true`)
	if !strings.Contains(f.Data, `"id":1`) || !strings.Contains(f.Data, `"ok":true`) {
		t.Fatalf("a new viewer's snapshot %s", f.Data)
	}
	if n := count(); n != events {
		t.Fatalf("session.entries stored %d project events", n-events)
	}
	if rt.n.LastSeq() != lastSeq || len(rt.n.Errors()) != 0 {
		t.Fatalf("session.entries took a seq (%d → %d) or was refused: %v", lastSeq, rt.n.LastSeq(), rt.n.Errors())
	}

	// The node reconnects (same daemon state): it is asked to watch the session again.
	acked := rt.n.AckedCmd()
	rt.n.Close()
	n2 := rt.w.connect(rt.token, nodetest.Options{Features: runFeatures, LastSeq: lastSeq, AckedCmdSeq: acked})
	rt.n, a1.node = n2, n2
	expectWatch(t, rt, n2, a1.session)
	// The session opens again there (a restarted daemon resumes it): asked again too.
	sdk := "sdk-" + a1.session
	a1.send(protocol.TypeSessionOpened, protocol.SessionOpened{SessionID: protocol.SessionID(a1.session), OpenGen: protocol.OpenGen(a1.gen),
		SDKSessionID: &sdk, Init: &protocol.SessionInit{Tools: []string{}}})
	expectWatch(t, rt, n2, a1.session)

	// Entries about a closed session are dropped quietly, like stream.delta.
	if _, err := store.Exec(rt.w.ctx, rt.w.e.Core.Pool, `UPDATE at_agent_sessions SET state = 'closed' WHERE id = $1`, a1.session); err != nil {
		t.Fatal(err)
	}
	a1.entries(false, protocol.RunEntry{Seq: 3, Kind: "message", Role: ptr("assistant"), Content: ptr("late"), At: at})
	time.Sleep(200 * time.Millisecond)
	if errs := n2.Errors(); len(errs) != 0 {
		t.Fatalf("entries of a closed session refused: %v", errs)
	}
	if _, found := s1.find("entries", []string{"late"}); found {
		t.Fatal("entries of a closed session reached the viewers")
	}
}
