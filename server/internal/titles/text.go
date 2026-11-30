// Package titles names sessions (#83): a session starts with the first line of its first message
// as title (or a fallback when it only has attachments); the first Markdown heading (# …) in one
// of the employee's replies then becomes its title, unless the user renamed it.
package titles

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// TruncatedRunes bounds a title, taken from the first message or from a reply's heading.
const TruncatedRunes = 40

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

// Heading is the reply's first level-one Markdown heading ("# " at the start of a line, outside
// fenced code blocks) without its inline marks, shortened; "" when it has none.
func Heading(reply string) string {
	fenced := false
	for _, line := range strings.Split(reply, "\n") {
		line = strings.TrimRight(line, "\r")
		if fence := strings.TrimSpace(line); strings.HasPrefix(fence, "```") || strings.HasPrefix(fence, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced || !strings.HasPrefix(line, "# ") {
			continue
		}
		if title := plain(line[2:]); title != "" {
			return clip(title, TruncatedRunes)
		}
	}
	return ""
}

var (
	mdLink   = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	mdMarks  = regexp.MustCompile("[*`~]+|(^|\\s)_+|_+(\\s|$)")
	mdCloser = regexp.MustCompile(`\s+#+\s*$`)
)

// plain is a heading's text without its closing #s, links (their text stays) and emphasis or code marks.
func plain(s string) string {
	s = mdCloser.ReplaceAllString(" "+strings.TrimSpace(s), "")
	s = mdLink.ReplaceAllString(s, "$1")
	s = mdMarks.ReplaceAllString(s, "$1$2")
	return strings.Join(strings.Fields(s), " ")
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
