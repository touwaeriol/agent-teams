package core

import (
	"context"
	"strings"
	"time"
)

// TurnPreviewRunes caps a turn's preview and its reply's first line.
const TurnPreviewRunes = 120

// TurnView is one user message in a conversation's turn index (GET /api/conversations/{cid}/turns):
// enough for the web's navigation rail and outline without loading every message.
type TurnView struct {
	ID           int64     `json:"id"`
	CreatedAt    time.Time `json:"created_at"`
	Preview      string    `json:"preview" doc:"The message's first 120 characters"`
	Attachments  int       `json:"attachments" doc:"How many files were attached"`
	Interrupt    bool      `json:"interrupt" doc:"Sent as an interrupt"`
	ReplyPreview string    `json:"reply_preview" doc:"First line of the employee's first reply after this message ('' if none yet)"`
}

type turnRow struct {
	ID          int64
	CreatedAt   time.Time
	Preview     string
	Attachments int
	Interrupt   bool
	Reply       string
}

// UserTurns lists every user message of a conversation, oldest first, with the first line of the
// leader's first reply before the next user message. Both lookups ride at_messages_conversation.
func UserTurns(ctx context.Context, q DB, conversationID string) ([]TurnView, error) {
	rows, err := rawAll[turnRow](ctx, q, `WITH u AS (
		SELECT id, created_at, content, meta, kind, LEAD(id) OVER (ORDER BY id) AS next
		FROM at_messages WHERE conversation_id = $1 AND role = 'user')
	SELECT u.id, u.created_at, left(u.content, $2) AS preview,
		CASE WHEN jsonb_typeof(u.meta->'attachments') = 'array' THEN jsonb_array_length(u.meta->'attachments') ELSE 0 END AS attachments,
		u.kind = 'interrupt' AS interrupt,
		COALESCE((SELECT left(r.content, 2000) FROM at_messages r
			WHERE r.conversation_id = $1 AND r.id > u.id AND (u.next IS NULL OR r.id < u.next) AND r.role = 'leader'
			ORDER BY r.id LIMIT 1), '') AS reply
	FROM u ORDER BY u.id`, conversationID, TurnPreviewRunes)
	if err != nil {
		return nil, err
	}
	out := make([]TurnView, len(rows))
	for i, r := range rows {
		out[i] = TurnView{ID: r.ID, CreatedAt: r.CreatedAt, Preview: r.Preview, Attachments: r.Attachments,
			Interrupt: r.Interrupt, ReplyPreview: firstLine(r.Reply, TurnPreviewRunes)}
	}
	return out, nil
}

// firstLine is the first non-empty line of a reply without its Markdown lead (heading, quote,
// list marker), cut to n runes.
func firstLine(s string, n int) string {
	for line := range strings.Lines(s) {
		line = strings.TrimLeft(strings.TrimSpace(line), "#> ")
		for _, mark := range []string{"- ", "* ", "+ "} {
			line = strings.TrimPrefix(line, mark)
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if r := []rune(line); len(r) > n {
			return string(r[:n])
		}
		return line
	}
	return ""
}
