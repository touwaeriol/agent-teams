package orchestrator

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

var twoAgents = []store.RoleAgent{{ID: "claude", Runtime: runtimes.Claude, Enabled: true}, {ID: "codex", Runtime: runtimes.Codex, Enabled: true}}

func pair(agent, rt, id string, used float64) nodeState {
	s := roomy(id, used)
	s.agent, s.rt = agent, rt
	return s
}

// TestLeadAutoByLoad (#151): a lead on auto (no pin) spreads over its role's enabled agents by
// load alone, the first agent getting no preference: of two agents the less loaded one wins,
// whichever comes first in the role.
func TestLeadAutoByLoad(t *testing.T) {
	lead := core.Employee{Tier: "lead", Runtime: runtimes.Claude, Spec: store.Role{Tier: "lead", Agents: twoAgents}}
	agents, cur, hold := boundAgents(lead, nodeState{})
	if hold != "" || len(agents) != 2 {
		t.Fatalf("auto lead agents %+v %q", agents, hold)
	}
	for _, c := range []struct {
		states []nodeState
		want   string
	}{
		{[]nodeState{pair("claude", "claude", "a", 60), pair("codex", "codex", "b", 0)}, "codex/b"},
		{[]nodeState{pair("claude", "claude", "a", 0), pair("codex", "codex", "b", 60)}, "claude/a"},
	} {
		if got := chooseNode(cur, c.states, false); got.agent+"/"+got.id != c.want {
			t.Errorf("%s/%s, want %s", got.agent, got.id, c.want)
		}
	}
}

// TestBoundAgentsPin: a pin narrows to its agent; the current pair is no fallback when it runs
// another agent (the switch waits for its own, never the old runtime), and stays one when it is the pinned agent.
func TestBoundAgentsPin(t *testing.T) {
	spec := store.Role{Tier: "lead", Agents: twoAgents}
	e := core.Employee{Tier: "lead", Runtime: runtimes.Claude, AgentID: "claude", Spec: spec,
		PinAgent: &core.AgentPin{RoleAgent: twoAgents[1]}}
	agents, cur, hold := boundAgents(e, nodeState{id: "a", agent: "", rt: runtimes.Claude})
	if hold != "" || len(agents) != 1 || agents[0].ID != "codex" || cur.id != "" {
		t.Fatalf("switch to codex: %+v %+v %q", agents, cur, hold)
	}
	e.Runtime, e.AgentID = runtimes.Codex, "codex"
	if _, cur, _ := boundAgents(e, nodeState{id: "a", agent: "codex", rt: runtimes.Codex}); cur.id != "a" {
		t.Fatalf("the pinned agent's own node stays a fallback: %+v", cur)
	}
	moved := onAgent(core.Employee{Runtime: runtimes.Claude, Model: "gpt-5.5", PinAgent: e.PinAgent}, twoAgents[1])
	if moved.Model != "gpt-5.5" || moved.Runtime != runtimes.Codex {
		t.Fatalf("a switch keeps its model on the new runtime: %+v", moved)
	}
}

func entry(role protocol.TranscriptEntryRole, text string) protocol.TranscriptEntry {
	return protocol.TranscriptEntry{Role: role, Text: &text}
}

// TestTranscriptText: entries render as 【用户】/【你】/〔思考摘要〕/〔工具〕+〔结果〕/压缩标记 and go
// whole when they fit; over the budget the thinking summaries go first, then the oldest entries
// give way to the recap.
func TestTranscriptText(t *testing.T) {
	tool, in, out, no := "mcp__platform__spawn_agent", `{"agent":"dev"}`, "a1", false
	bash, cmd, res := "Bash", "git status", "fatal"
	entries := []protocol.TranscriptEntry{
		entry(protocol.TranscriptEntryRoleUser, "第一件事 "+strings.Repeat("旧", 300)),
		entry(protocol.TranscriptEntryRoleThinking, "想一想 "+strings.Repeat("思", 300)),
		{Role: protocol.TranscriptEntryRoleTool, Tool: &tool, Input: &in, Output: &out},
		{Role: protocol.TranscriptEntryRoleTool, Tool: &bash, Input: &cmd, Output: &res, Ok: &no},
		entry(protocol.TranscriptEntryRoleCompact, "之前做了 A"),
		entry(protocol.TranscriptEntryRoleAssistant, "最后的回复"),
	}
	recap := func() (string, error) { return "平台摘要", nil }
	whole, _ := transcriptText("[切换模型] x", entries, transcriptLimit{tokens: 100_000, bytes: 1 << 30}, recap)
	for _, want := range []string{"【用户】第一件事", "〔思考摘要〕想一想", "〔工具 spawn_agent〕{\"agent\":\"dev\"}\n〔结果 ✓〕a1",
		"〔工具 Bash〕git status\n〔结果 ✗〕fatal", "〔此处会话曾被压缩〕之前做了 A", "【你】最后的回复"} {
		if !strings.Contains(whole, want) {
			t.Errorf("whole lacks %q:\n%s", want, whole)
		}
	}
	noThinking, _ := transcriptText("[切换模型] x", entries, transcriptLimit{tokens: estTokens(whole) - 100, bytes: 1 << 30}, recap)
	if strings.Contains(noThinking, "思考摘要") || !strings.Contains(noThinking, "第一件事") || strings.Contains(noThinking, "平台摘要") {
		t.Errorf("over the budget the thinking goes first:\n%s", noThinking)
	}
	byBytes, _ := transcriptText("[切换模型] x", entries, transcriptLimit{tokens: 100_000, bytes: len(whole) - 100}, recap)
	if strings.Contains(byBytes, "思考摘要") || !strings.Contains(byBytes, "第一件事") || len(byBytes) > len(whole)-100 {
		t.Errorf("the byte cap drops the thinking first too:\n%s", byBytes)
	}
	cut, _ := transcriptText("[切换模型] x", entries, transcriptLimit{tokens: 200, bytes: 1 << 30}, recap)
	if strings.Contains(cut, "第一件事") || !strings.Contains(cut, "平台摘要") || !strings.Contains(cut, "【你】最后的回复") {
		t.Errorf("then the oldest give way to the recap:\n%s", cut)
	}
	tiny, _ := transcriptText("[切换模型] x", entries, transcriptLimit{tokens: 100_000, bytes: 1000}, recap)
	if len(tiny) > 1000 || strings.Contains(tiny, "第一件事") || !strings.Contains(tiny, "【你】最后的回复") {
		t.Errorf("a byte cap cuts the oldest entries (%d bytes):\n%s", len(tiny), tiny)
	}
	if !strings.HasPrefix(cut, "[切换模型] x") {
		t.Errorf("the intro stays first:\n%s", cut)
	}
}

// TestTranscriptTextAntigravity: a switch to Antigravity fits its first message in agy's prompt
// bytes (firstMessageBytes) whatever the transcript and the recap weigh: the latest entries stay,
// and the messages held meanwhile follow the intro whole, before the transcript.
func TestTranscriptTextAntigravity(t *testing.T) {
	if firstMessageBytes(runtimes.Claude) != maxFirstBytes || firstMessageBytes(runtimes.Codex) != maxFirstBytes {
		t.Fatalf("other runtimes keep maxFirstBytes")
	}
	room := firstMessageBytes(runtimes.Antigravity)
	if room >= 192_000 {
		t.Fatalf("Antigravity bytes %d reach agy's prompt cut", room)
	}
	var entries []protocol.TranscriptEntry
	for i := range 400 { // about 1.2 MB
		entries = append(entries, entry(protocol.TranscriptEntryRoleAssistant, fmt.Sprintf("第 %d 步 %s", i, strings.Repeat("长", 1000))))
	}
	entries = append(entries, entry(protocol.TranscriptEntryRoleUser, "最新的要求"))
	held := "切换期间的消息 " + strings.Repeat("急", 2000)
	limit := transcriptLimit{tokens: transcriptBudget(runtimes.Antigravity, nil), bytes: room}
	for name, recap := range map[string]string{"small recap": "平台摘要", "huge recap": "平台摘要" + strings.Repeat("摘", 200_000) + "摘要末尾"} {
		text, err := transcriptText("[切换模型] x"+heldText(held), entries, limit, func() (string, error) { return recap, nil })
		if err != nil {
			t.Fatal(err)
		}
		if len(text) > room || !strings.HasPrefix(text, "[切换模型] x") || !strings.Contains(text, "平台摘要") || !strings.HasSuffix(text, "【用户】最新的要求") {
			t.Errorf("%s: %d bytes, want ≤ %d, the intro first and the latest last", name, len(text), room)
		}
		if i := strings.Index(text, held); i < 0 || i > strings.Index(text, "【你】") {
			t.Errorf("%s: the held messages go whole before the transcript", name)
		}
	}
	// held messages over the bytes alone still go whole, the transcript gives way
	big := strings.Repeat("贴", room)
	text, _ := transcriptText("[切换模型] x"+heldText(big), entries, limit, func() (string, error) { return "平台摘要", nil })
	if !strings.Contains(text, big) || strings.Contains(text, "第 0 步") {
		t.Errorf("huge held messages are never cut (%d bytes)", len(text))
	}
}

// Every registered runtime has a default context window.
func TestDefaultWindowsCoverRegistry(t *testing.T) {
	for _, id := range runtimes.IDs() {
		if defaultWindows[id] == 0 {
			t.Errorf("no default window for %s", id)
		}
	}
	if b := transcriptBudget(runtimes.Claude, nil); b != 150_000 {
		t.Errorf("Claude budget %d", b)
	}
	w := 400_000
	if b := transcriptBudget(runtimes.Codex, &w); b != 300_000 {
		t.Errorf("reported window budget %d", b)
	}
}

// TestFitOpen: a session.open over the node's frame limit loses the middle of its first message,
// keeping its start and its latest part.
func TestFitOpen(t *testing.T) {
	text := "开头" + strings.Repeat("中间\"x", 1<<20) + "最新的消息"
	open := protocol.SessionOpen{SessionID: "s1", FirstMessage: &protocol.FirstMessage{MsgID: "m_1", Text: text}}
	fitOpen(&open)
	raw, _ := json.Marshal(open)
	if len(raw) > maxOpenBytes || !strings.HasPrefix(open.FirstMessage.Text, "开头") || !strings.HasSuffix(open.FirstMessage.Text, "最新的消息") ||
		!strings.Contains(open.FirstMessage.Text, "已省略") {
		t.Fatalf("fitted to %d bytes", len(raw))
	}
	small := protocol.SessionOpen{SessionID: "s1", FirstMessage: &protocol.FirstMessage{MsgID: "m_1", Text: "hi"}}
	if fitOpen(&small); small.FirstMessage.Text != "hi" {
		t.Fatal("a small open is left alone")
	}
}
