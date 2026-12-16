package engine_test

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/agentrun"
	"github.com/touwaeriol/agent-teams/server/internal/blobstore"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// archiveFeatures: a daemon that keeps run entries and archives them (protocol.md §4.13).
var archiveFeatures = append(slices.Clone(runFeatures), nodegw.FeatureRunEntries)

// runDetail is GET /api/threads/{tid}/agents/{handle}.
func (rt *runTeam) runDetail(t *testing.T, handle string) orchapi.AgentRunDetail {
	t.Helper()
	var d orchapi.AgentRunDetail
	rt.b.must(200, "GET", "/api/threads/"+rt.thread.ID+"/agents/"+handle, nil, &d)
	if d.Entries == nil {
		t.Fatal("entries is null")
	}
	return d
}

func entryLines(es []orchapi.AgentRunEntry) string {
	lines := make([]string, len(es))
	for i, e := range es {
		line := e.Kind + "/" + e.Role + "/" + e.Author + ": " + e.Content
		if e.Kind == "tool" {
			line = e.Kind + "/" + e.Tool + "/" + e.Category + ": " + e.Summary + " | " + e.Input + " => " + e.Output
			if e.OK != nil && e.DurationMS != nil {
				line += map[bool]string{true: " ok", false: " failed"}[*e.OK]
			}
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// TestRunEventsAreNotStored: a run's session events and the messages to it no longer write a
// conversation into the database (no agent_run_entry events, #165); the detail pieces one together
// from its instruction, the messages to it, its activity and its result.
func TestRunEventsAreNotStored(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	run, a1, _ := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "旧任务", ReadOnly: true})
	a1.event("thinking", func(ev *protocol.SessionEvent) { ev.Text = ptr("先看看 README") })
	a1.event("tool_started", func(ev *protocol.SessionEvent) {
		ev.Tool, ev.Category, ev.ToolUseID, ev.Summary, ev.Input = ptr("Bash"), ptr("shell"), ptr("tu1"), ptr("go test ./..."), ptr("go test ./...")
	})
	err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		th, err := core.ThreadByID(w.ctx, tx, rt.thread.ID)
		if err == nil {
			_, err = w.e.Runs.Message(w.ctx, tx, th, "a1", agentrun.Actor{Kind: "user", Name: "Kim"}, "再看看价格", nil)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "tool activity", func() bool {
		return strings.Contains(entryLines(rt.runDetail(t, "a1").Entries), "go test ./...")
	})
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `UPDATE at_agent_runs SET result = '{"summary":"测完了"}' WHERE id = $1`, run.ID); err != nil {
		t.Fatal(err)
	}
	d := rt.runDetail(t, "a1")
	got := entryLines(d.Entries)
	if d.EntriesSource != core.RunEntriesLegacy || !strings.HasPrefix(got, "message/lead/lead: 旧任务\n") ||
		!strings.Contains(got, ": 再看看价格") || strings.Contains(got, "README") ||
		!strings.HasSuffix(got, "message/assistant/a1: 测完了") {
		t.Fatalf("pieced-together entries (%s):\n%s", d.EntriesSource, got)
	}
	if d.Entries[0].ID >= 0 {
		t.Fatalf("pieced-together entries have row ids: %d", d.Entries[0].ID)
	}
	var n int
	if err := store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT count(*) FROM at_events WHERE project_id = $1 AND type = 'agent_run_entry'`,
		rt.projectID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("agent_run_entry events %d %v", n, err)
	}
}

// endCommands lists, in the order the node gets them, the run's session.archive and its session's
// session.close.
func (rt *runTeam) endCommands(t *testing.T, run core.AgentRun) []string {
	t.Helper()
	var types []string
	if err := rt.w.e.Core.Pool.Gorm(rt.w.ctx).Raw(`SELECT type FROM at_node_commands WHERE node_id = ?
		AND ((type = 'session.archive' AND body->>'run_id' = ?) OR (type = 'session.close' AND body->>'session_id' = ?))
		ORDER BY seq`, rt.nodeID, run.ID, *run.SessionID).Scan(&types).Error; err != nil {
		t.Fatal(err)
	}
	return types
}

// archiveFrame waits for the session.archive of run on the node.
func (rt *runTeam) archiveFrame(t *testing.T, run core.AgentRun) protocol.SessionArchive {
	t.Helper()
	ctx, cancel := rt.w.waitCtx()
	defer cancel()
	f, err := rt.n.Wait(ctx, protocol.TypeSessionArchive, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), run.ID) })
	if err != nil {
		t.Fatal(err)
	}
	var a protocol.SessionArchive
	if err := f.Decode(&a); err != nil {
		t.Fatal(err)
	}
	return a
}

func (rt *runTeam) endThread(t *testing.T) {
	t.Helper()
	err := rt.w.e.Core.InTx(rt.w.ctx, func(tx *core.Tx) error {
		th, err := core.ThreadByID(rt.w.ctx, tx, rt.thread.ID)
		if err == nil {
			err = rt.w.e.Runs.ThreadEnded(rt.w.ctx, tx, th)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestRunEndArchivesBeforeClose: a run that ends asks its node to archive its entries
// (session.archive, kept 30 days) before anything closes its session: cancelled, timed out or
// ended with its thread (archive, then close), and completed (archive, the session stays open);
// its session opened with run: true.
func TestRunEndArchivesBeforeClose(t *testing.T) {
	cases := []struct {
		name string
		tune func(*engine.Engine)
		end  func(t *testing.T, rt *runTeam, run core.AgentRun)
		want []string
		to   string
	}{
		{name: "cancelled", want: []string{"session.archive", "session.close"}, to: core.RunCancelled,
			end: func(t *testing.T, rt *runTeam, run core.AgentRun) {
				err := rt.w.e.Core.InTx(rt.w.ctx, func(tx *core.Tx) error {
					th, err := core.ThreadByID(rt.w.ctx, tx, rt.thread.ID)
					if err == nil {
						_, err = rt.w.e.Runs.Cancel(rt.w.ctx, tx, th, run.Handle, agentrun.Actor{Kind: "user", Name: "Kim"}, "不要了")
					}
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
			}},
		{name: "timed out", want: []string{"session.archive", "session.close"}, to: core.RunTimedOut,
			tune: func(e *engine.Engine) { e.Runs.Minute = 10 * time.Millisecond },
			end:  func(*testing.T, *runTeam, core.AgentRun) {}},
		{name: "thread ended", want: []string{"session.archive", "session.close"}, to: core.RunCancelled,
			end: func(t *testing.T, rt *runTeam, _ core.AgentRun) { rt.endThread(t) }},
		{name: "completed", want: []string{"session.archive"}, to: core.RunCompleted,
			end: func(t *testing.T, rt *runTeam, run core.AgentRun) {}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rt := startRunTeamWith(t, archiveFeatures, c.tune)
			run, a1, open := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "调研", ReadOnly: true})
			if open.Run == nil || !*open.Run {
				t.Fatal("run session opened without run: true")
			}
			if c.to == core.RunCompleted {
				a1.mustCall("report_result", map[string]any{"summary": "好了"})
				runTurn(t, a1, open, open.FirstMessage.MsgID)
			}
			c.end(t, rt, run)
			eventually(t, c.to, func() bool { return rt.runOf(t, run.Handle).Status == c.to })
			a := rt.archiveFrame(t, run)
			if string(a.SessionID) != *run.SessionID || a.ExpiresAt == nil || a.ExpiresAt.Sub(time.Now()) < core.RunTranscriptTTL-time.Hour {
				t.Fatalf("archive %+v", a)
			}
			if got := rt.endCommands(t, run); !slices.Equal(got, c.want) {
				t.Fatalf("commands %v, want %v", got, c.want)
			}
		})
	}
}

// TestReworkedRunArchivesAgain: a completed run reopened by a message and handed in again is
// archived again (session.archive is keyed by envelope id, so its acked archive does not stop the new one).
func TestReworkedRunArchivesAgain(t *testing.T) {
	rt := startRunTeamWith(t, archiveFeatures, nil)
	w := rt.w
	run, a1, open := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "调研", ReadOnly: true})
	a1.mustCall("report_result", map[string]any{"summary": "好了"})
	runTurn(t, a1, open, open.FirstMessage.MsgID)
	rt.archiveFrame(t, run)
	acked := func() bool {
		var n int
		_ = store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT count(*) FROM at_node_commands WHERE type = 'session.archive'
			AND body->>'run_id' = $1 AND status = 'acked'`, run.ID).Scan(&n)
		return n == 1
	}
	eventually(t, "archive acked", acked)
	err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		th, err := core.ThreadByID(w.ctx, tx, rt.thread.ID)
		if err == nil {
			_, err = w.e.Runs.Message(w.ctx, tx, th, "a1", agentrun.Actor{Kind: "lead", Name: "lead-1"}, "再查一家", nil)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if open.FirstMessage == nil || open.FirstMessage.Kind == nil || *open.FirstMessage.Kind != protocol.FirstMessageKindTask {
		t.Fatalf("brief kind %+v, want task", open.FirstMessage)
	}
	again := a1.expectSend("再查一家")
	if again.Kind == nil || *again.Kind != protocol.SessionSendKindMail {
		t.Fatalf("lead's message kind %v, want mail", again.Kind)
	}
	a1.mustCall("report_result", map[string]any{"summary": "又好了"})
	runTurn(t, a1, open, again.MsgID)
	eventually(t, "completed again", func() bool { return rt.runOf(t, run.Handle).Status == core.RunCompleted })
	rt.archiveFrame(t, run)
}

// TestRunArchiveNeedsFeatureAndStore: no session.archive (and no run: true) for a daemon without
// run_entries, nor without an object store: the run keeps its pieced-together conversation.
func TestRunArchiveNeedsFeatureAndStore(t *testing.T) {
	for name, setup := range map[string]struct {
		features []string
		tune     func(*engine.Engine)
	}{
		"old daemon": {features: runFeatures},
		"no store":   {features: archiveFeatures, tune: func(e *engine.Engine) { e.Core.Blobs = blobstore.None{} }},
	} {
		t.Run(name, func(t *testing.T) {
			rt := startRunTeamWith(t, setup.features, setup.tune)
			run, _, open := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "调研", ReadOnly: true})
			if (open.Run != nil) != slices.Contains(setup.features, nodegw.FeatureRunEntries) {
				t.Fatalf("run flag %v", open.Run)
			}
			err := rt.w.e.Core.InTx(rt.w.ctx, func(tx *core.Tx) error {
				th, err := core.ThreadByID(rt.w.ctx, tx, rt.thread.ID)
				if err == nil {
					_, err = rt.w.e.Runs.Cancel(rt.w.ctx, tx, th, run.Handle, agentrun.Actor{Kind: "lead", Name: "lead-1"}, "不要了")
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := rt.endCommands(t, run); !slices.Equal(got, []string{"session.close"}) {
				t.Fatalf("commands %v", got)
			}
		})
	}
}

// gzipEntries is an archive: gzip JSONL of RunEntry.
func gzipEntries(t *testing.T, entries ...protocol.RunEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	for _, e := range entries {
		line, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = zw.Write(append(line, '\n'))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// uploadRunTranscript is the node's PUT /nodes/runs/{run_id}/transcript; sum overrides the body's sha256.
func uploadRunTranscript(t *testing.T, w *world, token, runID string, body []byte, sum string) int {
	t.Helper()
	req, _ := http.NewRequest("PUT", w.srv.URL+"/nodes/runs/"+runID+"/transcript", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if sum == "" {
		s := sha256.Sum256(body)
		sum = hex.EncodeToString(s[:])
	}
	req.Header.Set("X-Content-SHA256", sum)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.ReadAll(res.Body)
	return res.StatusCode
}

// TestRunTranscriptUpload: only the run's node may upload its archive, within 32 MB and matching
// X-Content-SHA256; it lands at projects/<pid>/runs/<run_id>/entries.jsonl.gz, kept 30 days, an
// agent_run event tells the pages, and the detail reads its latest entries from it (id = seq). Once expired, or unreadable, the detail
// falls back to the pieced-together conversation without an error; session.archived failing is
// only logged.
func TestRunTranscriptUpload(t *testing.T) {
	rt := startRunTeamWith(t, archiveFeatures, nil)
	w := rt.w
	run, _, _ := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "调研", ReadOnly: true})
	at := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	ok, ms := true, 40
	entries := []protocol.RunEntry{
		{Seq: 1, Kind: protocol.RunEntryKindMessage, Role: ptr("user"), Author: ptr("lead-1"), Content: ptr("调研"), At: at},
		{Seq: 2, Kind: protocol.RunEntryKindTool, Tool: ptr("Bash"), Category: ptr("shell"), ToolUseID: ptr("tu1"), Summary: ptr("ls"),
			Input: ptr("ls -la"), Output: ptr("a.txt"), Ok: &ok, DurationMS: &ms, At: at.Add(time.Second)},
	}
	for i := 3; i <= core.RunEntryLimit+2; i++ {
		entries = append(entries, protocol.RunEntry{Seq: i, Kind: protocol.RunEntryKindThinking, Role: ptr("assistant"),
			Content: ptr("想 " + strconv.Itoa(i)), At: at.Add(time.Duration(i) * time.Second)})
	}
	body := gzipEntries(t, entries...)

	var other nodeCreated
	rt.b.must(201, "POST", "/api/nodes", map[string]string{"name": "other"}, &other)
	if code := uploadRunTranscript(t, w, other.Token, run.ID, body, ""); code != http.StatusNotFound {
		t.Fatalf("another node's upload: %d", code)
	}
	if code := uploadRunTranscript(t, w, rt.token, run.ID, body, strings.Repeat("0", 64)); code != http.StatusBadRequest {
		t.Fatalf("wrong sha256: %d", code)
	}
	if code := uploadRunTranscript(t, w, rt.token, run.ID, make([]byte, 32<<20+1), ""); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large: %d", code)
	}
	if code := uploadRunTranscript(t, w, rt.token, "ar_missing", body, ""); code != http.StatusNotFound {
		t.Fatalf("unknown run: %d", code)
	}
	if d := rt.runDetail(t, "a1"); d.EntriesSource != core.RunEntriesLegacy {
		t.Fatalf("before the upload: %s", d.EntriesSource)
	}
	runEvents := func() int {
		var n int
		if err := store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT count(*) FROM at_events WHERE type = 'agent_run' AND payload->>'run_id' = $1`,
			run.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := runEvents()
	if code := uploadRunTranscript(t, w, rt.token, run.ID, body, ""); code != http.StatusNoContent {
		t.Fatalf("upload: %d", code)
	}
	if runEvents() != before+1 { // the open detail refetches and shows the archive
		t.Fatal("no agent_run event for the archive")
	}
	r := rt.runOf(t, "a1")
	key := blobstore.RunTranscriptKey(rt.projectID, run.ID)
	if r.TranscriptKey == nil || *r.TranscriptKey != key || r.TranscriptExpiresAt == nil ||
		time.Until(*r.TranscriptExpiresAt) < core.RunTranscriptTTL-time.Hour {
		t.Fatalf("run archive %v %v", r.TranscriptKey, r.TranscriptExpiresAt)
	}
	d := rt.runDetail(t, "a1")
	if d.EntriesSource != core.RunEntriesArchive || len(d.Entries) != core.RunEntryLimit || d.Entries[0].ID != 3 ||
		d.Entries[len(d.Entries)-1].ID != int64(core.RunEntryLimit+2) {
		t.Fatalf("archived entries %s %d first %+v", d.EntriesSource, len(d.Entries), d.Entries[0])
	}

	// The two first entries, mapped (a second upload overwrites the object).
	if code := uploadRunTranscript(t, w, rt.token, run.ID, gzipEntries(t, entries[:2]...), ""); code != http.StatusNoContent {
		t.Fatalf("second upload: %d", code)
	}
	d = rt.runDetail(t, "a1")
	want := "message/user/lead-1: 调研\ntool/Bash/shell: ls | ls -la => a.txt ok"
	if got := entryLines(d.Entries); got != want || d.Entries[1].ID != 2 || d.Entries[1].ToolUseID != "tu1" ||
		!d.Entries[1].CreatedAt.Equal(at.Add(time.Second)) {
		t.Fatalf("mapped entries:\n%s\n%+v", got, d.Entries[1])
	}

	// session.archived failing is only logged.
	ctx, cancel := w.waitCtx()
	defer cancel()
	seq, err := rt.n.Send(ctx, protocol.TypeSessionArchived, protocol.SessionArchived{RunID: protocol.RunID(run.ID),
		SessionID: protocol.SessionID(*run.SessionID), Ok: false, Error: ptr("no buffer")})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.n.WaitAck(ctx, seq); err != nil {
		t.Fatal(err)
	}

	// Unreadable: falls back quietly.
	if err := w.e.Core.Blobs.Put(w.ctx, key, strings.NewReader("not gzip"), 8, "application/gzip"); err != nil {
		t.Fatal(err)
	}
	if d := rt.runDetail(t, "a1"); d.EntriesSource != core.RunEntriesLegacy {
		t.Fatalf("unreadable archive: %s", d.EntriesSource)
	}
	// Expired (blobgc has not run yet): falls back too.
	if code := uploadRunTranscript(t, w, rt.token, run.ID, body, ""); code != http.StatusNoContent {
		t.Fatalf("upload: %d", code)
	}
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `UPDATE at_agent_runs SET transcript_expires_at = now() - interval '1 minute' WHERE id = $1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if d := rt.runDetail(t, "a1"); d.EntriesSource != core.RunEntriesLegacy {
		t.Fatalf("expired archive: %s", d.EntriesSource)
	}
}

// TestDeletedThreadQueuesRunArchives: deleting a thread queues its runs' archives for deletion
// now (not only the reservation of the upload).
func TestDeletedThreadQueuesRunArchives(t *testing.T) {
	rt := startRunTeamWith(t, archiveFeatures, nil)
	w := rt.w
	run, _, _ := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "调研", ReadOnly: true})
	if code := uploadRunTranscript(t, w, rt.token, run.ID, gzipEntries(t), ""); code != http.StatusNoContent {
		t.Fatalf("upload: %d", code)
	}
	rt.b.must(204, "DELETE", "/api/threads/"+rt.thread.ID, nil, nil)
	var n int
	if err := store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT count(*) FROM at_blob_deletions WHERE key = $1 AND next_at <= now()`,
		blobstore.RunTranscriptKey(rt.projectID, run.ID)).Scan(&n); err != nil || n != 1 {
		t.Fatalf("queued %d %v", n, err)
	}
}
