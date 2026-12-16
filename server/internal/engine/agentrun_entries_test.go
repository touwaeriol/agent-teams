package engine_test

import (
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/agentrun"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// runEntries is GET /api/threads/{tid}/agents/{handle}'s conversation, one line per entry.
func (rt *runTeam) runEntries(t *testing.T, handle string) []orchapi.AgentRunEntry {
	t.Helper()
	var d orchapi.AgentRunDetail
	rt.b.must(200, "GET", "/api/threads/"+rt.thread.ID+"/agents/"+handle, nil, &d)
	if d.Entries == nil {
		t.Fatal("entries is null")
	}
	return d.Entries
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

// TestRunEntriesRecordConversation: a run's brief, messages to it, thinking, tool calls (platform
// ones too, filled in at their end), replies (the final one repeating the last text once) and errors
// make its conversation, each announced by agent_run_entry; the lead's own session keeps none.
func TestRunEntriesRecordConversation(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	events := rt.b.stream("/api/projects/"+rt.projectID+"/events?topics=agent_run_entry", "")
	_, a1, _ := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "查一下竞品", ReadOnly: true})
	a1.event("thinking", func(ev *protocol.SessionEvent) { ev.Text = ptr("先看看 README") })
	a1.event("thinking", nil) // redacted thinking: nothing to show
	a1.event("tool_started", func(ev *protocol.SessionEvent) {
		ev.Tool, ev.Category, ev.ToolUseID, ev.Summary, ev.Input = ptr("Bash"), ptr("shell"), ptr("tu1"), ptr("ls"), ptr("ls -la")
	})
	a1.event("tool_started", func(ev *protocol.SessionEvent) {
		ev.Tool, ev.Category, ev.ToolUseID, ev.Summary, ev.Input = ptr("mcp__platform__report_progress"), ptr("platform"), ptr("tu2"), ptr(""), ptr(`{"text":"半程"}`)
	})
	ok, ms := true, 12
	a1.event("tool_ended", func(ev *protocol.SessionEvent) {
		ev.ToolUseID, ev.Ok, ev.DurationMS, ev.Output = ptr("tu1"), &ok, &ms, ptr("a.txt")
	})
	no := false
	a1.event("text", func(ev *protocol.SessionEvent) { ev.Text, ev.Final = ptr("找到三家"), &no })
	yes := true
	a1.event("text", func(ev *protocol.SessionEvent) { ev.Text, ev.Final = ptr("找到三家 "), &yes })
	a1.event("error", func(ev *protocol.SessionEvent) {
		code := protocol.SessionEventCode("protocol")
		ev.Code, ev.Message, ev.Fatal = &code, ptr("api overloaded"), &no
	})
	err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		th, err := core.ThreadByID(w.ctx, tx, rt.thread.ID)
		if err != nil {
			return err
		}
		_, err = w.e.Runs.Message(w.ctx, tx, th, "a1", agentrun.Actor{Kind: "user", Name: "Kim"}, "再看看价格", nil)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"message/lead/lead-1: 查一下竞品",
		"thinking/assistant/a1: 先看看 README",
		"tool/Bash/shell: ls | ls -la => a.txt ok",
		`tool/report_progress/platform: report_progress | {"text":"半程"} => `,
		"message/assistant/a1: 找到三家",
		"system/error/platform: api overloaded",
		"message/user/Kim: 再看看价格",
	}, "\n")
	if got := entryLines(rt.runEntries(t, "a1")); got != want {
		t.Fatalf("entries:\n%s\nwant:\n%s", got, want)
	}
	events.wait(t, "agent_run_entry", `"handle":"a1"`, `"kind":"tool"`)
	var leadEntries int
	if err := store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT count(*) FROM at_agent_run_entries e JOIN at_agent_runs r ON r.id = e.run_id
		WHERE r.thread_id = $1`, rt.thread.ID).Scan(&leadEntries); err != nil || leadEntries != 7 {
		t.Fatalf("entries in the thread %d %v", leadEntries, err)
	}
}

// TestRunEntriesToolOutputWithNUL: a tool's output with NUL bytes (a Bash command printing binary)
// and broken UTF-8 is stored cleaned instead of failing the event forever (PostgreSQL text refuses
// 0x00, SQLSTATE 22021), and the link keeps going: the next event is handled too.
func TestRunEntriesToolOutputWithNUL(t *testing.T) {
	rt := startRunTeam(t)
	_, a1, _ := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "看日志", ReadOnly: true})
	a1.event("tool_started", func(ev *protocol.SessionEvent) {
		ev.Tool, ev.Category, ev.ToolUseID, ev.Summary, ev.Input = ptr("Bash"), ptr("shell"), ptr("tu1"), ptr("cat"), ptr("cat a\x00.bin")
	})
	ok, ms := true, 3
	a1.event("tool_ended", func(ev *protocol.SessionEvent) {
		ev.ToolUseID, ev.Ok, ev.DurationMS, ev.Output = ptr("tu1"), &ok, &ms, ptr("ab\x00\x00c\x00 中\xe6")
	})
	a1.event("thinking", func(ev *protocol.SessionEvent) { ev.Text = ptr("接着看") })
	want := strings.Join([]string{
		"message/lead/lead-1: 看日志",
		"tool/Bash/shell: cat | cat a.bin => abc 中\uFFFD ok",
		"thinking/assistant/a1: 接着看",
	}, "\n")
	if got := entryLines(rt.runEntries(t, "a1")); got != want {
		t.Fatalf("entries:\n%s\nwant:\n%s", got, want)
	}
}

// TestRunEntriesForOlderRuns: a run from before entries were kept shows its instruction, the
// messages to it, its activity and its result instead of an empty conversation.
func TestRunEntriesForOlderRuns(t *testing.T) {
	rt := startRunTeam(t)
	w := rt.w
	run, a1, _ := rt.engineSpawn(t, protocol.SpawnAgentInput{Instruction: "旧任务", ReadOnly: true})
	a1.event("tool_started", func(ev *protocol.SessionEvent) {
		ev.Tool, ev.Category, ev.ToolUseID, ev.Summary = ptr("Bash"), ptr("shell"), ptr("tu1"), ptr("go test ./...")
	})
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `DELETE FROM at_agent_run_entries WHERE run_id = $1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `UPDATE at_agent_runs SET result = '{"summary":"测完了"}' WHERE id = $1`, run.ID); err != nil {
		t.Fatal(err)
	}
	es := rt.runEntries(t, "a1")
	got := entryLines(es)
	if !strings.HasPrefix(got, "message/lead/lead: 旧任务\n") || !strings.Contains(got, "tool//: Bash go test ./...") ||
		!strings.HasSuffix(got, "message/assistant/a1: 测完了") {
		t.Fatalf("older run entries:\n%s", got)
	}
	if es[0].ID >= 0 {
		t.Fatalf("pieced-together entries have row ids: %d", es[0].ID)
	}
}
