package core

import (
	"fmt"
	"strings"
	"testing"
)

// UserTurns lists the user's messages with their reply's first line: only the leader's first reply
// before the next user message counts, system notes and other conversations do not.
func TestUserTurns(t *testing.T) {
	w := newStaffWorld(t)
	th := w.thread("turns")
	other := w.thread("other")
	long := strings.Repeat("长", 130)
	w.exec(`INSERT INTO at_messages (conversation_id, role, author, kind, content, meta) VALUES
		($1, 'user', 'user', 'chat', 'first question', '{"attachments":[{"id":"a"},{"id":"b"}]}'),
		($1, 'system', 'system', 'note', 'a note', '{}'),
		($1, 'leader', 'lead', 'chat', E'\n## Plan\nsecond line', '{}'),
		($1, 'leader', 'lead', 'chat', 'later reply', '{}'),
		($1, 'user', 'user', 'interrupt', $2, '{}'),
		($1, 'user', 'user', 'chat', 'third', '{"attachments":"bad"}'),
		($1, 'leader', 'lead', 'chat', '- item one', '{}'),
		($3, 'user', 'user', 'chat', 'elsewhere', '{}')`, th.ID, long, other.ID)

	turns, err := UserTurns(w.ctx, w.s.Pool, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(turns))
	for i, x := range turns {
		got[i] = fmt.Sprintf("%d|%d|%v|%q", len([]rune(x.Preview)), x.Attachments, x.Interrupt, x.ReplyPreview)
	}
	want := []string{`14|2|false|"Plan"`, `120|0|true|""`, `5|0|false|"item one"`}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("turns %v, want %v", got, want)
	}
	if turns[0].Preview != "first question" || turns[0].ID >= turns[1].ID || turns[0].CreatedAt.IsZero() {
		t.Fatalf("first turn %+v", turns[0])
	}
	empty, err := UserTurns(w.ctx, w.s.Pool, "missing")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("no turns = %v, %v (want an empty list)", empty, err)
	}
}

func TestFirstLine(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "",
		"\n\n  ":                 "",
		"# Title\nbody":          "Title",
		"> quoted":               "quoted",
		"* star\n- dash":         "star",
		"**bold** words":         "**bold** words",
		strings.Repeat("字", 200): strings.Repeat("字", 120),
	} {
		if got := firstLine(in, 120); got != want {
			t.Errorf("firstLine(%q) = %q, want %q", in, got, want)
		}
	}
}
