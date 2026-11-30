// Package titles names sessions (#83): a session starts with the first line of its first message
// as title (or a fallback when it only has attachments), then a light OpenAI-compatible model the
// admin configures writes a proper one from the conversation, unless the user renamed it.
package titles

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TruncatedRunes bounds a title taken from the first message.
const TruncatedRunes = 40

// maxRunes bounds a generated title.
const maxRunes = 40

// Truncated is the first non-empty line of the message, shortened ("" when it has no text).
func Truncated(message string) string {
	line := strings.TrimSpace(Clean(message))
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	return clip(line, TruncatedRunes)
}

// Fallback names a session started with attachments only: 附件会话（2 张图片、1 个文件）.
func Fallback(images, files int) string {
	var parts []string
	if images > 0 {
		parts = append(parts, fmt.Sprintf("%d 张图片", images))
	}
	if files > 0 {
		parts = append(parts, fmt.Sprintf("%d 个文件", files))
	}
	if len(parts) == 0 {
		return "附件会话"
	}
	return "附件会话（" + strings.Join(parts, "、") + "）"
}

// Markers of the blocks the platform adds to a message's text: the files given with it and the
// context of its @ references (orchapi resolveRefs). Everything from one to the end is dropped.
var blockMarkers = []string{"\n---\n[用户用 @ 引用的上下文]", "[用户用 @ 引用的上下文]", "\n[附件]", "[附件]\n"}

// Clean is a message's own words: the attachment block and the @ reference context cut off.
func Clean(content string) string {
	for _, m := range blockMarkers {
		if i := strings.Index(content, m); i >= 0 {
			content = content[:i]
		}
	}
	return strings.TrimSpace(content)
}

// maxTranscript bounds what the model reads.
const maxTranscript = 4000

// Transcript is what the title model reads: the user's words and the employee's replies, cleaned,
// without cards, system notes, relayed messages and schedule notes. replied reports whether the
// employee has answered yet.
func Transcript(lines []store.ChatLine) (text string, replied bool) {
	var b strings.Builder
	for _, l := range lines {
		if skipped(l) {
			continue
		}
		body := Clean(l.Content)
		if body == "" {
			continue
		}
		who := "用户"
		if l.Role == "leader" {
			who, replied = "员工", true
		}
		fmt.Fprintf(&b, "%s：%s\n\n", who, body)
	}
	return clip(strings.TrimSpace(b.String()), maxTranscript), replied
}

// skipped leaves out what is not the user's words or the employee's replies: cards, system and
// relayed messages, schedule notes, and posts the platform wrote as the user (scheduled tasks:
// system_post, or schedule_id before it existed, as core.userWords). A user's interrupt counts.
func skipped(l store.ChatLine) bool {
	if l.Role != "user" && l.Role != "leader" {
		return true
	}
	if l.Kind != "" && l.Kind != "chat" && (l.Role != "user" || l.Kind != "interrupt") {
		return true
	}
	note, _ := l.Meta["schedule_note"].(bool)
	return note || l.Meta["relay"] != nil || has(l.Meta, core.SystemPostMeta) || has(l.Meta, "schedule_id")
}

func has(m map[string]any, k string) bool {
	_, ok := m[k]
	return ok
}

// Tidy turns the model's answer into a title: its first line, without quotes, a 标题： label or
// a final full stop, shortened.
func Tidy(raw string) string {
	line := strings.TrimSpace(raw)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	for _, p := range []string{"标题：", "标题:", "Title:", "title:"} {
		line = strings.TrimPrefix(strings.TrimSpace(line), p)
	}
	line = strings.TrimRight(strings.TrimSpace(line), "。.")
	line = strings.Trim(line, "\"'“”‘’「」『』《》*#` ")
	line = strings.TrimRight(line, "。.")
	return clip(strings.TrimSpace(line), maxRunes)
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
