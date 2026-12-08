package orchestrator

import (
	"encoding/json"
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

// TestPreferFirst (#143): the coordinator's and a lead's sessions go to their role's first enabled
// agent while one of its pairs is usable and not full; otherwise every agent by load. Members, a
// session's employee and a switched (pinned) employee spread by load as before.
func TestPreferFirst(t *testing.T) {
	lead := core.Employee{Tier: "lead", Runtime: runtimes.Claude}
	busyFirst := []nodeState{pair("claude", "claude", "a", 60), pair("codex", "codex", "b", 0)}
	cases := []struct {
		name   string
		e      core.Employee
		states []nodeState
		want   string
	}{
		{"first agent usable: it, though busier", lead, busyFirst, "claude/a"},
		{"first agent full: load over all", lead, []nodeState{{id: "a", agent: "claude", rt: "claude", usable: true, free: 0}, pair("codex", "codex", "b", 0)}, "codex/b"},
		{"first agent over the thresholds: load over all", lead, []nodeState{func() nodeState { s := tightAt("a", 90); s.agent, s.rt = "claude", "claude"; return s }(), pair("codex", "codex", "b", 50)}, "codex/b"},
		{"first agent offline: load over all", lead, []nodeState{{id: "a", agent: "claude", rt: "claude"}, pair("codex", "codex", "b", 0)}, "codex/b"},
		{"a member: load", core.Employee{Tier: "member", Runtime: runtimes.Claude}, busyFirst, "codex/b"},
		{"a session's employee: load", core.Employee{Tier: "lead", Runtime: runtimes.Claude, Spec: store.Role{Solo: true}}, busyFirst, "codex/b"},
	}
	for _, c := range cases {
		pool, cur := preferFirst(c.e, twoAgents, c.states, nodeState{})
		got := chooseNode(cur, pool, false)
		if got.agent+"/"+got.id != c.want {
			t.Errorf("%s: %s/%s, want %s", c.name, got.agent, got.id, c.want)
		}
	}
	// Staying keeps the node, not the agent: a lead left on Codex (a switch ended) goes back to
	// Claude on the same node, while a member stays on its agent.
	same := []nodeState{pair("claude", "claude", "a", 60), pair("codex", "codex", "a", 0), pair("claude", "claude", "b", 0)}
	onCodex := nodeState{id: "a", agent: "codex", rt: "codex"}
	pool, cur := preferFirst(lead, twoAgents, same, onCodex)
	if got := chooseNode(cur, pool, true); got.agent+"/"+got.id != "claude/a" {
		t.Errorf("lead staying: %s/%s", got.agent, got.id)
	}
	member := core.Employee{Tier: "member", Runtime: runtimes.Codex}
	pool, cur = preferFirst(member, twoAgents, same, onCodex)
	if got := chooseNode(cur, pool, true); got.agent+"/"+got.id != "codex/a" {
		t.Errorf("member staying: %s/%s", got.agent, got.id)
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
