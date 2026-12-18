package orchestrator

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
)

// The first message of the session a cross-runtime switch opens (#143): the old session's
// transcript, as the old node read it (session.transcript → TranscriptEntry JSONL), rendered as
// plain text the new runtime reads whatever it is. It goes whole; only when it would not fit the
// new model's context (contextWindows, budgetShare) are the thinking summaries dropped first, then
// the oldest entries replaced by the platform's recap.

// defaultWindows are the context windows (tokens) assumed for a runtime the employee never ran a
// session of that reported one (core.ModelContextWindow) (TestRuntimeOptionsCoverRegistry).
var defaultWindows = map[string]int{
	runtimes.Claude:      200_000,
	runtimes.Codex:       272_000,
	runtimes.Antigravity: 1_000_000,
}

// firstBytes caps the first message of a switched session by runtime (else maxFirstBytes):
// agy keeps only about the first 192 KB of one prompt (measured on 1.5.20) and drops the rest.
var firstBytes = map[string]int{
	runtimes.Antigravity: 180_000,
}

// firstMessageBytes is the most the first message of a switched session to runtime may take.
func firstMessageBytes(runtime string) int {
	if b, ok := firstBytes[runtimes.Of(runtime).ID]; ok {
		return b
	}
	return maxFirstBytes
}

// budgetShare is the part of the window the transcript may fill: the rest is left for the system
// prompt, the tools and the replies.
const budgetShare = 0.75

// transcriptBudget is the token budget of a transcript for a model with that window.
func transcriptBudget(runtime string, window *int) int {
	w := defaultWindows[runtimes.Of(runtime).ID]
	if window != nil && *window > 0 {
		w = *window
	}
	return int(float64(w) * budgetShare)
}

// estTokens over-estimates the tokens of s: three ASCII bytes or one other character per token.
func estTokens(s string) int {
	ascii, other := 0, 0
	for _, r := range s {
		if r < utf8.RuneSelf {
			ascii++
		} else {
			other++
		}
	}
	return ascii/3 + other + 1
}

// platformTool is the prefix the platform's own tools carry in the runtimes' transcripts.
const platformTool = "mcp__platform__"

// entryText renders one entry ("" for an entry with nothing to show).
func entryText(e protocol.TranscriptEntry) string {
	text := strings.TrimSpace(deref(e.Text))
	switch e.Role {
	case protocol.TranscriptEntryRoleUser:
		return labeled("【用户】", text)
	case protocol.TranscriptEntryRoleAssistant:
		return labeled("【你】", text)
	case protocol.TranscriptEntryRoleThinking:
		return labeled("〔思考摘要〕", text)
	case protocol.TranscriptEntryRoleCompact:
		return "〔此处会话曾被压缩〕" + text
	case protocol.TranscriptEntryRoleTool:
		return toolText(e)
	}
	return ""
}

func labeled(label, text string) string {
	if text == "" {
		return ""
	}
	return label + text
}

// toolText is a tool call with its result: 〔工具 name〕input, then 〔结果 ✓/✗〕output.
func toolText(e protocol.TranscriptEntry) string {
	out := "〔工具 " + strings.TrimPrefix(deref(e.Tool), platformTool) + "〕" + strings.TrimSpace(deref(e.Input))
	if e.Output == nil && e.Ok == nil {
		return out
	}
	mark := "✓"
	if e.Ok != nil && !*e.Ok {
		mark = "✗"
	}
	return out + "\n〔结果 " + mark + "〕" + strings.TrimSpace(deref(e.Output))
}

// renderedEntry is one entry's text and whether it is a thinking summary (dropped first).
type renderedEntry struct {
	text     string
	thinking bool
}

func renderEntries(entries []protocol.TranscriptEntry) []renderedEntry {
	out := make([]renderedEntry, 0, len(entries))
	for _, e := range entries {
		if t := entryText(e); t != "" {
			out = append(out, renderedEntry{text: t, thinking: e.Role == protocol.TranscriptEntryRoleThinking})
		}
	}
	return out
}

func joinEntries(list []renderedEntry) string {
	parts := make([]string, len(list))
	for i, r := range list {
		parts[i] = r.text
	}
	return strings.Join(parts, "\n\n")
}

// transcriptLimit is what a rendered transcript must fit: the new model's token budget and the
// bytes the first message may take (firstMessageBytes).
type transcriptLimit struct{ tokens, bytes int }

func (l transcriptLimit) fits(s string) bool { return estTokens(s) <= l.tokens && len(s) <= l.bytes }

// transcriptText is intro followed by the entries within the limit: all of them when they fit,
// else without the thinking summaries, else the latest that fit after the platform's recap of the
// rest (older), itself cut to half of what the limit leaves after intro. Only an intro over the limit
// alone (it carries the held messages, which are never cut) makes the text longer.
func transcriptText(intro string, entries []protocol.TranscriptEntry, limit transcriptLimit, older func() (string, error)) (string, error) {
	list := renderEntries(entries)
	whole := intro + "\n\n" + joinEntries(list)
	if limit.fits(whole) {
		return whole, nil
	}
	var plain []renderedEntry
	for _, r := range list {
		if !r.thinking {
			plain = append(plain, r)
		}
	}
	if text := intro + "\n\n" + joinEntries(plain); limit.fits(text) {
		return text, nil
	}
	recap, err := older()
	if err != nil {
		return "", err
	}
	head := intro + "\n\n〔更早的记录太长，换成了平台整理的摘要〕\n"
	// the recap takes at most half of what is left, the latest entries the rest; bytes no more than
	// the tokens keep the token estimate (at most half a token per byte) in too
	head += fitBytes(strings.TrimSpace(recap), (min(limit.bytes, limit.tokens)-len(head)-len(recentMark))/2) + recentMark
	tokens, bytes := limit.tokens-estTokens(head), limit.bytes-len(head)
	start := len(plain)
	for start > 0 {
		t, b := estTokens(plain[start-1].text)+2, len(plain[start-1].text)+2
		if t > tokens || b > bytes {
			break
		}
		start--
		tokens, bytes = tokens-t, bytes-b
	}
	return head + "\n\n" + joinEntries(plain[start:]), nil
}

// recentMark separates the recap from the latest entries that follow it.
const recentMark = "\n\n〔下面是最近的记录〕"

// heldText puts the messages held while the switch read the transcript right after the intro,
// where no cut of the transcript reaches them ("" when there are none).
func heldText(held string) string {
	if held == "" {
		return ""
	}
	return "\n\n〔切换期间发来的新消息：先读完下面的记录接上工作，然后优先回应这些消息〕\n" + held +
		"\n\n〔新消息到此为止，下面是此前会话的记录〕"
}

// parseTranscript reads the uploaded JSONL (lines that do not parse are skipped).
func parseTranscript(data []byte) []protocol.TranscriptEntry {
	var out []protocol.TranscriptEntry
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), MaxTranscript)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		var e protocol.TranscriptEntry
		if len(line) == 0 || json.Unmarshal(line, &e) != nil {
			continue
		}
		out = append(out, e)
	}
	return out
}

// modelLabel names a model in the switch texts ("" = the runtime's default).
func modelLabel(m string) string {
	if m == "" {
		return "默认模型"
	}
	return m
}

// switchWhat is "从 X（Claude Code）切换到 Y（Codex）".
func switchWhat(from, to core.ModelRef) string {
	return fmt.Sprintf("从 %s（%s）切换到 %s（%s）", modelLabel(from.Model), runtimes.Of(from.Runtime).Title,
		modelLabel(to.Model), runtimes.Of(to.Runtime).Title)
}

// transcriptIntro opens the first message that carries the old session's transcript.
func transcriptIntro(from, to core.ModelRef) string {
	return "[切换模型] 用户把你" + switchWhat(from, to) + "。下面是你此前会话的完整记录（按时间顺序），请接着工作。"
}

// switchRecapIntro opens the recap that replaces a transcript the old node could not give.
func switchRecapIntro(e core.Employee, from, to core.ModelRef) string {
	return fmt.Sprintf("[切换模型] 用户把你%s，平台开了新会话让你继续担任 %s（%s）。原会话的完整记录没能读到，"+
		"下面是平台整理的现状和最近的对话，请接着之前的工作继续，不要从头再来，也不要向用户重复已经说过的话：\n",
		switchWhat(from, to), e.Name, e.Role)
}

// maxOpenBytes is the most a session.open body may take: the node's frame limit less room for the
// envelope.
const maxOpenBytes = nodegw.MaxFrame - 256<<10

// fitOpen cuts the middle of a session.open's first message until the command fits a node frame
// (a long transcript or recap; the start and the latest part stay).
func fitOpen(open *protocol.SessionOpen) {
	for open.FirstMessage != nil {
		raw, _ := json.Marshal(open)
		over := len(raw) - maxOpenBytes
		if over <= 0 {
			return
		}
		first := *open.FirstMessage
		first.Text = cutMiddle(first.Text, over+1024) // every byte cut shrinks the JSON by one or more
		open.FirstMessage = &first
	}
}

// fitBytes cuts the middle of s to at most n bytes, keeping its start and its latest part ("" when
// n leaves no room for that).
func fitBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if cut := cutMiddle(s, len(s)-n+len(openCut)); len(cut) <= n {
		return cut
	}
	return ""
}

// openCut marks where fitOpen cut a first message.
const openCut = "\n\n〔中间过长，已省略〕\n\n"

// cutMiddle drops about n bytes after the first 4 KB of s (on rune boundaries), marking the cut.
func cutMiddle(s string, n int) string {
	keep := min(4<<10, len(s)/2)
	for keep > 0 && !utf8.RuneStart(s[keep]) {
		keep--
	}
	end := min(len(s), keep+n)
	for end < len(s) && !utf8.RuneStart(s[end]) {
		end++
	}
	return s[:keep] + openCut + s[end:]
}
