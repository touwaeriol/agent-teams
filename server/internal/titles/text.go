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
	var open fence
	for _, line := range strings.Split(reply, "\n") {
		line = strings.TrimRight(line, "\r")
		if open.code(line) || !strings.HasPrefix(line, "# ") {
			continue
		}
		if title := plain(line[2:]); title != "" {
			return clip(title, TruncatedRunes)
		}
	}
	return ""
}

// fence is the open fenced code block (CommonMark): its character and length; zero outside one.
type fence struct {
	char byte
	n    int
}

// code reports whether line is a fence or inside a fenced block, and opens or closes the block.
// A block closes on a fence of its own character at least as long with nothing after it; a
// backtick fence cannot have a backtick after it (that line is inline code).
func (f *fence) code(line string) bool {
	c, n, rest := fenceOf(line)
	switch {
	case f.n > 0 && c == f.char && n >= f.n && strings.TrimSpace(rest) == "":
		*f = fence{}
	case f.n > 0:
	case n > 0 && (c == '~' || !strings.ContainsRune(rest, '`')):
		*f = fence{c, n}
	default:
		return false
	}
	return true
}

// fenceOf is the run of 3 or more ` or ~ opening line (indented 3 spaces at most) and what
// follows it; n is 0 when the line is no fence.
func fenceOf(line string) (c byte, n int, rest string) {
	s := strings.TrimLeft(line, " ")
	if len(line)-len(s) > 3 || s == "" || (s[0] != '`' && s[0] != '~') {
		return 0, 0, ""
	}
	n = len(s) - len(strings.TrimLeft(s, s[:1]))
	if n < 3 {
		return 0, 0, ""
	}
	return s[0], n, s[n:]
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
