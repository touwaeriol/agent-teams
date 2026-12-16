package core

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// RunEntryLimit caps the entries a run's conversation shows (the latest ones).
const RunEntryLimit = 500

// Run conversation entry kinds (protocol RunEntry.kind).
const (
	RunEntryMessage  = "message"
	RunEntryThinking = "thinking"
	RunEntryTool     = "tool"
	RunEntrySystem   = "system"
)

// RunEntry is one line of a sub-agent run's conversation: a message to or from it, its thinking,
// a tool call (output and outcome filled in once it ends) or a platform notice, pieced together
// (LegacyRunEntries: ID negative); archived entries stay protocol.RunEntry.
type RunEntry struct {
	ID         int64
	RunID      string
	Kind       string
	Role       string // lead | user | assistant | error | progress
	Author     string
	Content    string
	Tool       string
	Category   string
	ToolUseID  string
	Summary    string
	Input      string
	Output     string
	OK         *bool
	DurationMS *int
	CreatedAt  time.Time
}

// RunTranscriptTTL is how long a run's archived conversation is kept (protocol.md §4.13).
const RunTranscriptTTL = 30 * 24 * time.Hour

// LegacyRunEntries pieces a conversation together for a run without an archive (from before
// archives, no object store, expired or unreadable): its instruction, the messages to it, its
// activity and its result (outputTail, else the result's summary).
func LegacyRunEntries(ctx context.Context, q DB, r AgentRun, outputTail string) ([]RunEntry, error) {
	out := []RunEntry{{Kind: RunEntryMessage, Role: "lead", Author: "lead", Content: r.Instruction, CreatedAt: r.CreatedAt}}
	msgs, err := legacyRunMessages(ctx, q, r)
	if err != nil {
		return nil, err
	}
	var acts []RunTimelineItem
	if err := appendRunActivities(ctx, q, r, &acts); err != nil {
		return nil, err
	}
	out = append(out, msgs...)
	for _, a := range acts {
		e := RunEntry{Kind: RunEntryTool, Role: "assistant", Author: r.Handle, Summary: a.Text, CreatedAt: a.At}
		if a.Kind == "progress" {
			e = RunEntry{Kind: RunEntrySystem, Role: "progress", Author: r.Handle, Content: a.Text, CreatedAt: a.At}
		}
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b RunEntry) int { return a.CreatedAt.Compare(b.CreatedAt) })
	if reply := firstText(strings.TrimSpace(outputTail), strings.TrimSpace(resultSummary(r.Result))); reply != "" {
		out = append(out, RunEntry{Kind: RunEntryMessage, Role: "assistant", Author: r.Handle, Content: reply, CreatedAt: legacyReplyAt(r)})
	}
	if len(out) > RunEntryLimit {
		out = out[len(out)-RunEntryLimit:]
	}
	for i := range out {
		out[i].ID, out[i].RunID = -int64(i+1), r.ID
	}
	return out, nil
}

// legacyRunMessages: the messages sent to the run after its brief.
func legacyRunMessages(ctx context.Context, q DB, r AgentRun) ([]RunEntry, error) {
	rows, err := store.Query(ctx, q, `SELECT role, COALESCE(NULLIF(author, ''), role), content, COALESCE(meta->'event'->>'type', ''), created_at
		FROM at_messages WHERE conversation_id = $1 AND meta->>'to' = $2 ORDER BY id ASC LIMIT $3`, r.ThreadID, r.Handle, RunEntryLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunEntry
	briefSkipped := false
	for rows.Next() {
		var role, author, content, evType string
		var at time.Time
		if err := rows.Scan(&role, &author, &content, &evType, &at); err != nil {
			return nil, err
		}
		if evType == "brief" || (!briefSkipped && strings.HasPrefix(content, r.Instruction)) { // the brief: the instruction and the platform's note
			briefSkipped = true
			continue
		}
		if role != "user" {
			role = "lead"
		}
		out = append(out, RunEntry{Kind: RunEntryMessage, Role: role, Author: author, Content: content, CreatedAt: at})
	}
	return out, rows.Err()
}

// legacyReplyAt dates the result that closes a pieced-together conversation.
func legacyReplyAt(r AgentRun) time.Time {
	if r.FinishedAt != nil {
		return *r.FinishedAt
	}
	return r.UpdatedAt
}
